//go:build integration

package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"

	"code.kilantis.com/ordos/internal/blobstore/storetest"
	"code.kilantis.com/ordos/internal/settings"
)

// serveBucket starts a test bucket and returns the config.yaml and secrets.yaml
// sections that select it.
func serveBucket(t *testing.T) (config, secrets string) {
	t.Helper()
	s := storetest.Start(t).Settings()
	return fmt.Sprintf("store:\n  s3: {endpoint: %q, bucket: %q, region: %q}\n", s.Endpoint, s.Bucket, s.Region),
		fmt.Sprintf("store:\n  s3: {access-key: %q, secret-key: %q}\n", s.AccessKey, s.SecretKey)
}

// openFixture adds a test bucket and an unused cluster to config, writes the
// configuration files under a fresh directory and opens a server from them,
// closed at test end.
func openFixture(t *testing.T, config string) *server {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	store, credentials := serveBucket(t)
	for name, content := range map[string]string{
		"config.yaml":     config + store + unusedDriver,
		"kubeconfig.yaml": unusedKubeconfig,
		"secrets.yaml":    validSecrets + credentials,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	read, err := settings.ReadFile(filepath.Join(dir, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := prepareFiles(read); err != nil {
		t.Fatal(err)
	}
	s, err := open(t.Context(), dir, read, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.close() })
	return s
}

// Without worker-api-url, workers use api-url and its certificate hostname.
func TestWorkerAPIURL_DefaultsToAPIURL(t *testing.T) {
	s := openFixture(t, `listen: 127.0.0.1:0
api-url: https://ordos.example.com
project-id: ordos
database:
  sqlite:
    path: data/ordos.db
`)
	if s.launcher.server != "https://ordos.example.com" {
		t.Fatalf("launcher.server = %q, want api-url", s.launcher.server)
	}
	leaf := leafCertificate(t, s)
	if len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != "ordos.example.com" || len(leaf.IPAddresses) != 0 {
		t.Fatalf("certificate SANs = %v %v, want only ordos.example.com", leaf.DNSNames, leaf.IPAddresses)
	}
}

// With worker-api-url, workers use the second address; TLS covers both hosts.
func TestWorkerAPIURL_UsedByJobContainersAndCoveredByTheCertificate(t *testing.T) {
	s := openFixture(t, `listen: 127.0.0.1:0
api-url: https://ordos.example.com
worker-api-url: https://172.17.0.1:8080
project-id: ordos
database:
  sqlite:
    path: data/ordos.db
`)
	if s.launcher.server != "https://172.17.0.1:8080" {
		t.Fatalf("launcher.server = %q, want worker-api-url", s.launcher.server)
	}
	leaf := leafCertificate(t, s)
	if len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != "ordos.example.com" {
		t.Fatalf("certificate DNS SANs = %v, want ordos.example.com", leaf.DNSNames)
	}
	if len(leaf.IPAddresses) != 1 || leaf.IPAddresses[0].String() != "172.17.0.1" {
		t.Fatalf("certificate IP SANs = %v, want 172.17.0.1", leaf.IPAddresses)
	}

	// Keep the configured DNS name and IP in the requests so TLS verifies
	// both SANs, while dialing a local test listener instead of a real bridge.
	web := httptest.NewUnstartedServer(s.api)
	web.TLS = s.tls.Config.Clone()
	web.StartTLS()
	t.Cleanup(web.Close)
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(s.tls.CA) {
		t.Fatal("cannot load generated CA")
	}
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: roots},
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, web.Listener.Addr().String())
		},
	}
	t.Cleanup(transport.CloseIdleConnections)
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	token, err := s.launcher.signer.Issue(access.Job{
		Execution: "missing", Run: "run", Element: "task/example", Step: "build", Name: "test",
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, origin := range []string{s.settings.APIURL, s.launcher.server} {
		t.Run(origin, func(t *testing.T) {
			for _, credential := range []string{"", token} {
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
					origin+"/api/v1/jobRuns/missing/manifest", nil)
				if err != nil {
					t.Fatal(err)
				}
				if credential != "" {
					req.Header.Set("Authorization", "Bearer "+credential)
				}
				response, err := client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				body, err := io.ReadAll(response.Body)
				response.Body.Close()
				if err != nil {
					t.Fatal(err)
				}
				want := http.StatusForbidden
				if credential != "" {
					// A nonexistent job gives 404 only after authentication succeeds.
					want = http.StatusNotFound
				}
				if response.StatusCode != want {
					t.Fatalf("authenticated=%t: HTTP %d, want %d: %s",
						credential != "", response.StatusCode, want, body)
				}
			}
		})
	}

}

func leafCertificate(t *testing.T, s *server) *x509.Certificate {
	t.Helper()
	if s.tls.Config == nil || len(s.tls.Config.Certificates) != 1 {
		t.Fatal("server has no generated TLS certificate")
	}
	cert, err := x509.ParseCertificate(s.tls.Config.Certificates[0].Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	return cert
}
