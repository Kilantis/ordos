//go:build integration

package ordoscli

import (
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestProfilesKeepCredentialsAtTheirServer(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	config := profileConfig{Default: "demo", Profiles: map[string]connectionProfile{"demo": {Server: "https://demo.example", RefreshToken: "private-refresh"}}}
	if err := saveProfiles(config); err != nil {
		t.Fatal(err)
	}
	path, _ := profileFile()
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	c := &client{}
	if err := c.resolveProfile(); err != nil || c.server != "https://demo.example" || c.refreshToken != "private-refresh" {
		t.Fatal(c, err)
	}
	foreign := &client{profile: "demo", server: "https://elsewhere.example"}
	if err := foreign.resolveProfile(); err == nil {
		t.Fatal("profile credential sent to another server")
	}
	if err := foreign.resolveProfile(); err == nil {
		t.Fatal("retry bypassed profile origin validation")
	}
	direct := &client{server: "https://elsewhere.example"}
	if err := direct.resolveProfile(); err != nil || direct.refreshToken != "" {
		t.Fatal("default credential leaked", err)
	}
	mixed := &client{profile: "demo", token: "explicit"}
	if err := mixed.resolveProfile(); err == nil {
		t.Fatal("ambiguous credentials accepted")
	}
}

// A profile's saved CA applies only when neither --ca nor ORDOS_CA_FILE was
// given: an explicit value for one invocation must not be silently
// overridden by what a profile remembers.
func TestProfilesKeepTheirCA(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	config := profileConfig{Default: "demo", Profiles: map[string]connectionProfile{
		"demo": {Server: "https://demo.example", RefreshToken: "private-refresh", CA: "/etc/ordos/profile-ca.pem"},
	}}
	if err := saveProfiles(config); err != nil {
		t.Fatal(err)
	}
	fromProfile := &client{}
	if err := fromProfile.resolveProfile(); err != nil || fromProfile.ca != "/etc/ordos/profile-ca.pem" {
		t.Fatalf("ca = %q, err = %v, want the profile's saved CA", fromProfile.ca, err)
	}
	explicit := &client{ca: "/etc/ordos/explicit-ca.pem"}
	if err := explicit.resolveProfile(); err != nil || explicit.ca != "/etc/ordos/explicit-ca.pem" {
		t.Fatalf("ca = %q, err = %v, want the explicit CA to survive profile resolution", explicit.ca, err)
	}
}

// ensureTransport must actually verify against the given CA, not merely
// record that one was configured: a self-signed test server is rejected
// without it and trusted once its own certificate is offered as --ca.
func TestEnsureTransport_TrustsTheConfiguredCA(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	untrusted := &client{web: &http.Client{}}
	if err := untrusted.ensureTransport(); err != nil {
		t.Fatal(err)
	}
	if _, err := untrusted.web.Get(server.URL); err == nil {
		t.Fatal("a self-signed server was trusted without a configured CA")
	}

	caFile := filepath.Join(t.TempDir(), "ca.pem")
	encoded := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	if err := os.WriteFile(caFile, encoded, 0600); err != nil {
		t.Fatal(err)
	}
	trusted := &client{ca: caFile, web: &http.Client{}}
	if err := trusted.ensureTransport(); err != nil {
		t.Fatal(err)
	}
	response, err := trusted.web.Get(server.URL)
	if err != nil {
		t.Fatalf("the server's own certificate, offered as --ca, was not trusted: %v", err)
	}
	response.Body.Close()

	// Once loaded, the CA remains available for subsequent requests.
	if err := os.Remove(caFile); err != nil {
		t.Fatal(err)
	}
	if err := trusted.ensureTransport(); err != nil {
		t.Fatal(err)
	}
	response, err = trusted.web.Get(server.URL)
	if err != nil {
		t.Fatalf("transport was rebuilt after the CA file was removed: %v", err)
	}
	response.Body.Close()
}

func TestEnsureTransport_RejectsAnUnusableCAFile(t *testing.T) {
	c := &client{ca: filepath.Join(t.TempDir(), "missing.pem"), web: &http.Client{}}
	for range 2 {
		if err := c.ensureTransport(); err == nil {
			t.Fatal("a missing CA file was accepted")
		}
	}
	empty := filepath.Join(t.TempDir(), "empty.pem")
	if err := os.WriteFile(empty, []byte("not a certificate"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := (&client{ca: empty, web: &http.Client{}}).ensureTransport(); err == nil {
		t.Fatal("an unparsable CA file was accepted")
	}
}

func TestLocalLogoutAllowsReplacingAnExpiredSession(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := saveProfiles(profileConfig{Default: "demo", Profiles: map[string]connectionProfile{"demo": {Server: "https://unreachable.invalid", RefreshToken: "expired", Account: "alice"}}}); err != nil {
		t.Fatal(err)
	}
	// No HTTP client is supplied: local logout must not contact the server.
	if err := run(t.Context(), &client{}, []string{"logout", "--local"}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	config, err := readProfiles()
	if err != nil {
		t.Fatal(err)
	}
	if config.Profiles["demo"].RefreshToken != "" || config.Profiles["demo"].Server != "https://unreachable.invalid" {
		t.Fatal("local logout did not retain just the connection")
	}
	if err := run(t.Context(), &client{}, []string{"profile", "remove", "demo"}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
}

func TestLoginKeepsCAAfterLogout(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/auth/cli/device":
			fmt.Fprintf(w, `{"deviceCode":"device","userCode":"code","verificationURI":"https://%s/cli","interval":1,"expiresIn":30}`, r.Host)
		case "/api/v1/auth/cli/exchange":
			io.WriteString(w, `{"account":"alice","refreshToken":"new-token"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	if err := saveProfiles(profileConfig{Default: "local", Profiles: map[string]connectionProfile{
		"local": {Server: server.URL, CA: ca, Account: "alice", RefreshToken: "old-token"},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), &client{}, []string{"logout", "--local"}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	c := &client{web: &http.Client{}}
	if err := run(t.Context(), c, []string{"login", "-p", "local", "--no-browser"}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	config, err := readProfiles()
	if err != nil {
		t.Fatal(err)
	}
	saved := config.Profiles["local"]
	if saved.CA != ca || saved.RefreshToken != "new-token" {
		t.Fatalf("reconnected profile = %#v", saved)
	}
}

func TestIgnoreCertificateProfile(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/auth/cli/device":
			fmt.Fprintf(w, `{"deviceCode":"device","userCode":"code","verificationURI":"https://%s/cli","interval":1,"expiresIn":30}`, r.Host)
		case "/api/v1/auth/cli/exchange":
			io.WriteString(w, `{"account":"alice","refreshToken":"refresh-token"}`)
		case "/api/v1/auth/cli/refresh":
			fmt.Fprintf(w, `{"accessToken":"access-token","expires":%q}`, time.Now().Add(time.Hour).Format(time.RFC3339))
		case "/api/v1/auth/me":
			if r.Header.Get("Authorization") != "Bearer access-token" {
				t.Error("missing refreshed access token")
			}
			io.WriteString(w, `{"id":"alice"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	invoke := func(args ...string) error {
		return run(t.Context(), &client{web: &http.Client{}}, args, io.Discard, io.Discard)
	}
	if err := invoke("login", "-p", "local", "--server", server.URL, "--no-browser", "--ignore-certificate"); err != nil {
		t.Fatal(err)
	}
	if err := invoke("logout", "-p", "local", "--local"); err != nil {
		t.Fatal(err)
	}
	if err := invoke("login", "-p", "local", "--no-browser"); err != nil {
		t.Fatal(err)
	}
	if err := invoke("-p", "local", "whoami"); err != nil {
		t.Fatal(err)
	}
	if err := invoke("-p", "local", "--ignore-certificate=false", "whoami"); err == nil {
		t.Fatal("explicit false did not restore certificate verification")
	}
	// An invocation override must not change the saved setting.
	config, err := readProfiles()
	if err != nil {
		t.Fatal(err)
	}
	if !config.Profiles["local"].IgnoreCertificate {
		t.Fatal("profile lost its verification setting")
	}
	if err := invoke("profile", "add", "service", "--server", server.URL, "--credentials", "service.json", "--ignore-certificate"); err != nil {
		t.Fatal(err)
	}
	config, err = readProfiles()
	if err != nil {
		t.Fatal(err)
	}
	if !config.Profiles["service"].IgnoreCertificate {
		t.Fatal("profile add did not save ignore-certificate")
	}
	wantCredentials, err := filepath.Abs("service.json")
	if err != nil {
		t.Fatal(err)
	}
	if config.Profiles["service"].Credentials != wantCredentials {
		t.Fatal("profile add did not save the absolute service credential path")
	}
}

func TestConfigDirPrefersXDGThenDotConfig(t *testing.T) {
	explicit := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", explicit)
	dir, err := configDir()
	if runtime.GOOS != "windows" && (err != nil || dir != explicit) {
		t.Fatalf("configDir() = %q, %v, want %q", dir, err, explicit)
	}

	t.Setenv("XDG_CONFIG_HOME", "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir, err = configDir()
	if runtime.GOOS != "windows" {
		want := filepath.Join(home, ".config")
		if err != nil || dir != want {
			t.Fatalf("configDir() = %q, %v, want %q", dir, err, want)
		}
	}
}

func TestProfileCanBeAddedBeforeLogin(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/health":
			io.WriteString(w, `{}`)
		case "/api/v1/auth/cli/device":
			fmt.Fprintf(w, `{"deviceCode":"device","userCode":"code","verificationURI":"http://%s/cli","interval":1,"expiresIn":30}`, r.Host)
		case "/api/v1/auth/cli/exchange":
			io.WriteString(w, `{"account":"alice","refreshToken":"refresh-token"}`)
		case "/api/v1/auth/cli/refresh":
			fmt.Fprintf(w, `{"accessToken":"access-token","expires":%q}`, time.Now().Add(time.Hour).Format(time.RFC3339))
		case "/api/v1/auth/me":
			if r.Header.Get("Authorization") != "Bearer access-token" {
				w.WriteHeader(http.StatusForbidden)
				io.WriteString(w, `{"errorCode":"FORBIDDEN","message":"a credential is required"}`)
				return
			}
			io.WriteString(w, `{"id":"alice"}`)
		default:
			t.Errorf("unexpected request: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	invoke := func(args ...string) error {
		return run(t.Context(), &client{web: server.Client()}, args, io.Discard, io.Discard)
	}
	// Adding a profile is local; no HTTP client is needed.
	if err := run(t.Context(), &client{}, []string{"profile", "add", "local", "--server", server.URL}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	config, err := readProfiles()
	if err != nil {
		t.Fatal(err)
	}
	if config.Default != "local" || config.Profiles["local"].Credentials != "" {
		t.Fatal("new user profile has credentials or is not the default")
	}
	var listed strings.Builder
	if err := run(t.Context(), &client{}, []string{"profile", "list"}, &listed, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(listed.String(), "not logged in") {
		t.Fatalf("profile list omits login status: %s", listed.String())
	}
	if err := invoke("health"); err != nil {
		t.Fatal(err)
	}
	if err := invoke("whoami"); err == nil || !strings.Contains(showRefusal(err), "ordos login -p local") {
		t.Fatalf("missing login instruction: %v", err)
	}
	if err := invoke("login", "-p", "local", "--no-browser"); err != nil {
		t.Fatal(err)
	}
	if err := invoke("whoami"); err != nil {
		t.Fatal(err)
	}
	if err := invoke("profile", "add", "local", "--server", server.URL); err == nil {
		t.Fatal("adding an existing profile overwrote its session")
	}
	if err := invoke("whoami"); err != nil {
		t.Fatalf("existing session was changed: %v", err)
	}
}

func TestProfilesWriteThroughALink(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path, err := profileFile()
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "kept.json")
	if err := os.WriteFile(target, []byte(`{"profiles":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	config, err := readProfiles()
	if err != nil {
		t.Fatal(err)
	}
	config.Profiles["a"] = connectionProfile{Server: "https://a.example"}
	if err := saveProfiles(config); err != nil {
		t.Fatal(err)
	}
	if linked, err := os.Readlink(path); err != nil || linked != target {
		t.Fatalf("the link was replaced: %q, %v", linked, err)
	}
	if got, err := readProfiles(); err != nil || got.Profiles["a"].Server != "https://a.example" {
		t.Fatalf("profiles = %+v, %v", got.Profiles, err)
	}
}
