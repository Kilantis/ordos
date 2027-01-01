package ordoscli

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

type connectionProfile struct {
	Server string `json:"server"`
	// CA is a CA file this profile trusts in addition to the system store, an
	// absolute path resolved at profile add or login. Empty keeps the system
	// store as the sole source of trust.
	CA                string `json:"ca,omitempty"`
	IgnoreCertificate bool   `json:"ignoreCertificate,omitempty"`
	Credentials       string `json:"credentials,omitempty"`
	Account           string `json:"account,omitempty"`
	RefreshToken      string `json:"refreshToken,omitempty"`
}
type profileConfig struct {
	Default  string                       `json:"default,omitempty"`
	Profiles map[string]connectionProfile `json:"profiles"`
}

var profileName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

// configDir uses XDG_CONFIG_HOME or ~/.config on Unix, and AppData on Windows.
func configDir() (string, error) {
	if dir := os.Getenv("XDG_CONFIG_HOME"); runtime.GOOS != "windows" && dir != "" {
		return dir, nil
	}
	if runtime.GOOS != "windows" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, ".config"), nil
	}
	return os.UserConfigDir()
}

func profileFile() (string, error) {
	dir, err := configDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "ordos", "profiles.json"), nil
}
func readProfiles() (profileConfig, error) {
	config := profileConfig{Profiles: map[string]connectionProfile{}}
	path, err := profileFile()
	if err != nil {
		return config, err
	}
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return config, nil
	}
	if err != nil {
		return config, err
	}
	defer file.Close()
	decoder := json.NewDecoder(io.LimitReader(file, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil {
		return config, fmt.Errorf("invalid profiles file")
	}
	if decoder.Decode(new(any)) != io.EOF {
		return config, fmt.Errorf("invalid profiles file")
	}
	if config.Profiles == nil {
		config.Profiles = map[string]connectionProfile{}
	}
	return config, nil
}
func saveProfiles(config profileConfig) error {
	path, err := profileFile()
	if err != nil {
		return err
	}
	// Write through a linked file: renaming would replace the link.
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".profiles-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err := json.NewEncoder(file).Encode(config); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
func serverOrigin(text string) (string, error) {
	parsed, err := url.Parse(text)
	if err != nil || parsed.Hostname() == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil || (parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return "", fmt.Errorf("server must be an HTTP(S) origin without credentials or a path")
	}
	parsed.Host = strings.ToLower(parsed.Host)
	if (parsed.Scheme == "https" && parsed.Port() == "443") || (parsed.Scheme == "http" && parsed.Port() == "80") {
		parsed.Host = parsed.Hostname()
		if strings.Contains(parsed.Host, ":") {
			parsed.Host = "[" + parsed.Host + "]"
		}
	}
	return parsed.Scheme + "://" + parsed.Host, nil
}
func (c *client) resolveProfile() error {
	if c.profileResolved || c.jobToken != nil {
		return nil
	}
	if c.profile == "" && (c.server != "" || c.credentials != "" || c.token != "") {
		c.profileResolved = true
		return nil
	}
	config, err := readProfiles()
	if err != nil {
		return err
	}
	name := c.profile
	if name == "" {
		name = config.Default
	}
	if name == "" {
		c.profileResolved = true
		return nil
	}
	profile, ok := config.Profiles[name]
	if !ok {
		return fmt.Errorf("profile %q does not exist", name)
	}
	origin, err := serverOrigin(profile.Server)
	if err != nil {
		return err
	}
	if c.server != "" {
		requested, err := serverOrigin(c.server)
		if err != nil {
			return err
		}
		if requested != origin {
			return fmt.Errorf("--server differs from profile %q; use another profile or explicit credentials", name)
		}
	}
	if c.credentials != "" || c.token != "" {
		return fmt.Errorf("choose either a profile or explicit credentials")
	}
	c.profile = name
	c.server = origin
	c.credentials = profile.Credentials
	c.refreshToken = profile.RefreshToken
	if c.ca == "" {
		c.ca = profile.CA
	}
	if !c.ignoreCertificateSet {
		c.ignoreCertificate = profile.IgnoreCertificate
	}
	c.profileResolved = true
	return nil
}

// ensureTransport applies certificate settings once per client.
func (c *client) ensureTransport() error {
	if c.transportResolved {
		return nil
	}
	if c.ignoreCertificate {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
		c.web.Transport = transport
		c.transportResolved = true
		return nil
	}
	if c.ca == "" {
		return nil
	}
	pem, err := os.ReadFile(c.ca)
	if err != nil {
		return fmt.Errorf("reading --ca file: %w", err)
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(pem) {
		return fmt.Errorf("--ca file %s contains no usable certificate", c.ca)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{RootCAs: pool}
	c.web.Transport = transport
	c.transportResolved = true
	return nil
}
func profilesList(_ context.Context, c *client, out io.Writer, p *parser) error {
	if _, err := p.read(0); err != nil {
		return err
	}
	config, err := readProfiles()
	if err != nil {
		return err
	}
	names := make([]string, 0, len(config.Profiles))
	for name := range config.Profiles {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		item := config.Profiles[name]
		selected := ""
		if name == config.Default {
			selected = " (default)"
		}
		mode := "user (not logged in)"
		if item.RefreshToken != "" {
			mode = "user"
		}
		if item.Credentials != "" {
			mode = "service account"
		}
		if _, err := fmt.Fprintf(out, "%s%s  %s  %s\n", name, selected, item.Server, mode); err != nil {
			return err
		}
	}
	return nil
}
func profilesUse(_ context.Context, c *client, out io.Writer, p *parser) error {
	names, err := p.read(1)
	if err != nil {
		return err
	}
	config, err := readProfiles()
	if err != nil {
		return err
	}
	if _, ok := config.Profiles[names[0]]; !ok {
		return fmt.Errorf("unknown profile")
	}
	config.Default = names[0]
	return saveProfiles(config)
}

// absCAPath resolves an optional --ca path, leaving an unset one empty rather
// than resolving "" to the current directory.
func absCAPath(ca string) (string, error) {
	if ca == "" {
		return "", nil
	}
	return filepath.Abs(ca)
}

func profilesAdd(ctx context.Context, c *client, out io.Writer, p *parser) error {
	fetchCA := p.flags.Bool("fetch-ca", false, "download and trust the server CA without prompting")
	names, err := p.read(1)
	if err != nil {
		return err
	}
	if !profileName.MatchString(names[0]) {
		return fmt.Errorf("invalid profile name")
	}
	origin, err := serverOrigin(c.server)
	if err != nil {
		return err
	}
	config, err := readProfiles()
	if err != nil {
		return err
	}
	if _, found := config.Profiles[names[0]]; found {
		return fmt.Errorf("profile %q already exists; use ordos profile use %s to select it", names[0], names[0])
	}
	if *fetchCA {
		if err := c.importCA(ctx, origin, out, false); err != nil {
			return err
		}
	}
	credentials := ""
	if c.credentials != "" {
		credentials, err = filepath.Abs(c.credentials)
		if err != nil {
			return err
		}
	}
	ca, err := absCAPath(c.ca)
	if err != nil {
		return err
	}
	config.Profiles[names[0]] = connectionProfile{Server: origin, Credentials: credentials, CA: ca, IgnoreCertificate: c.ignoreCertificate}
	if config.Default == "" {
		config.Default = names[0]
	}
	return saveProfiles(config)
}
func profilesRemove(_ context.Context, c *client, out io.Writer, p *parser) error {
	names, err := p.read(1)
	if err != nil {
		return err
	}
	config, err := readProfiles()
	if err != nil {
		return err
	}
	item, ok := config.Profiles[names[0]]
	if !ok {
		return fmt.Errorf("unknown profile")
	}
	if item.RefreshToken != "" {
		return fmt.Errorf("log out of this user profile before removing it")
	}
	delete(config.Profiles, names[0])
	if config.Default == names[0] {
		config.Default = ""
	}
	return saveProfiles(config)
}
