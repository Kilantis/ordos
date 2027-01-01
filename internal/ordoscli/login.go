package ordoscli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
)

func loginUser(ctx context.Context, c *client, out io.Writer, p *parser) error {
	noBrowser := p.flags.Bool("no-browser", false, "print the verification URL without opening a browser")
	fetchCA := p.flags.Bool("fetch-ca", false, "download and trust the server CA without prompting")
	if _, err := p.read(0); err != nil {
		return err
	}
	if c.credentials != "" || c.token != "" {
		return fmt.Errorf("login is for a user; omit service credentials and ORDOS_TOKEN")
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
		name = "default"
	}
	if !profileName.MatchString(name) {
		return fmt.Errorf("invalid profile name")
	}
	old, exists := config.Profiles[name]
	if exists && old.RefreshToken != "" {
		return fmt.Errorf("profile is already logged in; use logout first")
	}
	if exists && old.Credentials != "" {
		return fmt.Errorf("profile uses a service account; choose another name")
	}
	server := c.server
	if server == "" {
		server = old.Server
	}
	origin, err := serverOrigin(server)
	if err != nil {
		return err
	}
	if exists && old.Server != origin {
		return fmt.Errorf("profile belongs to another server")
	}
	if c.ca == "" {
		c.ca = old.CA
	}
	if !c.ignoreCertificateSet {
		c.ignoreCertificate = old.IgnoreCertificate
	}
	if *fetchCA {
		if err := c.importCA(ctx, origin, out, false); err != nil {
			return err
		}
	}
	anonymous := &client{server: origin, web: c.web, ca: c.ca, ignoreCertificate: c.ignoreCertificate, profileResolved: true}
	var device access.DeviceAuthorization
	err = anonymous.call(ctx, "POST", []string{"auth", "cli", "device"}, nil, nil, &device)
	if err != nil && !*fetchCA && c.ca == "" && !c.ignoreCertificate && canFetchCA(err) {
		if !isInteractive() {
			return fmt.Errorf("server CA is not trusted; use --ca FILE or --fetch-ca: %w", err)
		}
		if err := anonymous.importCA(ctx, origin, out, true); err != nil {
			return err
		}
		c.ca = anonymous.ca
		err = anonymous.call(ctx, "POST", []string{"auth", "cli", "device"}, nil, nil, &device)
	}
	if err != nil {
		return err
	}
	verification, err := url.Parse(device.VerificationURI)
	if err != nil {
		return fmt.Errorf("invalid verification URL")
	}
	targetOrigin, err := serverOrigin(verification.Scheme + "://" + verification.Host)
	if err != nil || targetOrigin != origin || verification.User != nil {
		return fmt.Errorf("verification URL belongs to another server")
	}
	query := verification.Query()
	query.Set("code", device.UserCode)
	verification.RawQuery = query.Encode()
	fmt.Fprintf(out, "Open %s\nConfirm code %s for this terminal.\n", verification.String(), device.UserCode)
	if !*noBrowser {
		openBrowser(verification.String())
	}
	if device.Interval < 1 || device.Interval > 30 || device.ExpiresIn < 1 || device.ExpiresIn > 600 {
		return fmt.Errorf("invalid authorization timeout")
	}
	waitCtx, cancel := context.WithTimeout(ctx, time.Duration(device.ExpiresIn)*time.Second)
	defer cancel()
	ticker := time.NewTicker(time.Duration(device.Interval) * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-waitCtx.Done():
			return fmt.Errorf("login expired or was cancelled; run login again")
		case <-ticker.C:
		}
		var login access.CLILogin
		if err := anonymous.call(waitCtx, "POST", []string{"auth", "cli", "exchange"}, nil, map[string]string{"deviceCode": device.DeviceCode}, &login); err != nil {
			var refusal *api.Failure
			if errors.As(err, &refusal) && refusal.ErrorCode == api.RateLimited {
				continue
			}
			return err
		}
		if login.Pending {
			continue
		}
		if login.RefreshToken == "" || login.Account == "" {
			return fmt.Errorf("server returned incomplete credentials")
		}
		// Reload so profiles changed while the browser was open are retained.
		config, err = readProfiles()
		if err != nil {
			return err
		}
		if current, ok := config.Profiles[name]; ok && current != old {
			return fmt.Errorf("profile changed during login; retry")
		}
		ca, err := absCAPath(c.ca)
		if err != nil {
			return err
		}
		config.Profiles[name] = connectionProfile{Server: origin, Account: login.Account, RefreshToken: login.RefreshToken, CA: ca, IgnoreCertificate: c.ignoreCertificate}
		if config.Default == "" {
			config.Default = name
		}
		if err := saveProfiles(config); err != nil {
			return err
		}
		_, err = fmt.Fprintf(out, "Logged in as %s on %s (profile %s).\n", login.Account, origin, name)
		return err
	}
}
func openBrowser(address string) {
	var command *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		command = exec.Command("open", address)
	case "windows":
		command = exec.Command("rundll32", "url.dll,FileProtocolHandler", address)
	default:
		command = exec.Command("xdg-open", address)
	}
	if command.Start() == nil {
		go func() { _ = command.Wait() }()
	}
}
func whoAmI(ctx context.Context, c *client, out io.Writer, p *parser) error {
	if _, err := p.read(0); err != nil {
		return err
	}
	var caller api.Principal
	if err := c.call(ctx, http.MethodGet, []string{"auth", "me"}, nil, nil, &caller); err != nil {
		return err
	}
	_, err := fmt.Fprintf(out, "%s  %s  %v\n", caller.ID, c.server, caller.Roles)
	return err
}
func logoutUser(ctx context.Context, c *client, out io.Writer, p *parser) error {
	local := p.flags.Bool("local", false, "forget local credentials without contacting the server")
	if _, err := p.read(0); err != nil {
		return err
	}
	if err := c.resolveProfile(); err != nil {
		return err
	}
	if c.profile == "" || c.refreshToken == "" {
		return fmt.Errorf("select a logged-in user profile")
	}
	if !*local {
		var caller api.Principal
		if err := c.call(ctx, "GET", []string{"auth", "me"}, nil, nil, &caller); err != nil {
			return err
		}
		if err := c.call(ctx, "DELETE", []string{"auth", "sessions", caller.Session}, nil, nil, nil); err != nil {
			return err
		}
	}
	config, err := readProfiles()
	if err != nil {
		return err
	}
	item := config.Profiles[c.profile]
	item.RefreshToken = ""
	item.Account = ""
	config.Profiles[c.profile] = item
	return saveProfiles(config)
}
