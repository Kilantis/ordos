//go:build integration

package ordoscli

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/settings"
	"code.kilantis.com/ordos/internal/tlscerts"
)

func withPrompt(t *testing.T, interactive bool, answer string) {
	t.Helper()
	previousInteractive, previousInput := isInteractive, promptInput
	isInteractive = func() bool { return interactive }
	promptInput = strings.NewReader(answer)
	t.Cleanup(func() { isInteractive, promptInput = previousInteractive, previousInput })
}

func testCAMaterials(t *testing.T, host string) tlscerts.Materials {
	t.Helper()
	materials, err := tlscerts.Load(settings.TLS{Enabled: true}, t.TempDir(), []string{host})
	if err != nil {
		t.Fatal(err)
	}
	return materials
}

func startCAServer(t *testing.T, materials tlscerts.Materials, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	server := httptest.NewUnstartedServer(handler)
	server.TLS = materials.Config
	server.StartTLS()
	t.Cleanup(server.Close)
	return server
}

func TestFetchCA_ProfileAdd(t *testing.T) {
	for _, mode := range []string{"offline", "fetch", "explicit-ca", "ignore-certificate"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			withPrompt(t, true, "no\n") // Profile creation must never ask a question.
			materials := testCAMaterials(t, "127.0.0.1")
			var requests atomic.Int32
			server := startCAServer(t, materials, func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.URL.Path != "/api/v1/ca" {
					t.Errorf("unexpected request: %s", r.URL.Path)
				}
				w.Write(materials.CA)
			})
			address := server.URL
			if mode == "offline" {
				server.Close()
			}
			args := []string{"profile", "add", "demo", "--server", address, "--credentials", writeTempFile(t, `{}`)}
			switch mode {
			case "fetch":
				args = append(args, "--fetch-ca")
			case "explicit-ca":
				args = append(args, "--fetch-ca", "--ca", materials.CAPath)
			case "ignore-certificate":
				args = append(args, "--fetch-ca", "--ignore-certificate")
			}
			out := &strings.Builder{}
			if err := run(t.Context(), &client{web: &http.Client{}}, args, out, io.Discard); err != nil {
				t.Fatal(err)
			}
			profiles, err := readProfiles()
			if err != nil {
				t.Fatal(err)
			}
			saved := profiles.Profiles["demo"]
			if saved.Server != address {
				t.Fatalf("profile = %+v", saved)
			}
			wantRequests := int32(0)
			if mode == "fetch" {
				wantRequests = 1
				checkSavedCA(t, saved.CA, materials.CA)
				if !strings.Contains(out.String(), "Warning:") || strings.Contains(out.String(), "[y/N]") {
					t.Fatalf("output: %s", out)
				}
			}
			if requests.Load() != wantRequests {
				t.Fatalf("requests = %d, want %d", requests.Load(), wantRequests)
			}
		})
	}
}

func TestFetchCA_Login(t *testing.T) {
	for _, mode := range []string{"fetch", "accept", "native-error", "decline", "noninteractive", "trusted", "explicit-ca"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			withPrompt(t, mode != "noninteractive", map[string]string{"accept": "yes\n", "native-error": "yes\n", "decline": "no\n"}[mode])
			materials := testCAMaterials(t, "127.0.0.1")
			var caRequests, deviceRequests atomic.Int32
			server := startCAServer(t, materials, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/ca":
					caRequests.Add(1)
					w.Write(materials.CA)
				case "/api/v1/auth/cli/device":
					deviceRequests.Add(1)
					io.WriteString(w, `{"deviceCode":"device","userCode":"code","verificationURI":"https://`+r.Host+`/cli","interval":1,"expiresIn":30}`)
				case "/api/v1/auth/cli/exchange":
					io.WriteString(w, `{"account":"alice","refreshToken":"new-token"}`)
				default:
					t.Errorf("unexpected request: %s", r.URL.Path)
					http.NotFound(w, r)
				}
			})
			args := []string{"login", "-p", "demo", "--server", server.URL, "--no-browser"}
			web := &http.Client{}
			switch mode {
			case "fetch":
				args = append(args, "--fetch-ca")
			case "explicit-ca":
				args = append(args, "--ca", materials.CAPath)
			case "trusted":
				web = server.Client()
			case "native-error":
				// macOS can return an untyped trust error inside the TLS error.
				transport := http.DefaultTransport.(*http.Transport).Clone()
				transport.TLSClientConfig = &tls.Config{
					InsecureSkipVerify: true,
					VerifyConnection: func(state tls.ConnectionState) error {
						return &tls.CertificateVerificationError{
							UnverifiedCertificates: state.PeerCertificates,
							Err:                    errors.New("x509: “127.0.0.1” certificate is not trusted"),
						}
					},
				}
				t.Cleanup(transport.CloseIdleConnections)
				web.Transport = transport
			}
			out := &strings.Builder{}
			err := run(t.Context(), &client{web: web}, args, out, io.Discard)
			profiles, readErr := readProfiles()
			if readErr != nil {
				t.Fatal(readErr)
			}
			if mode == "decline" || mode == "noninteractive" {
				if err == nil || len(profiles.Profiles) != 0 || deviceRequests.Load() != 0 {
					t.Fatalf("declined login: %v, profiles: %+v", err, profiles)
				}
				if mode == "noninteractive" && (caRequests.Load() != 0 || !strings.Contains(err.Error(), "--fetch-ca")) {
					t.Fatalf("noninteractive login: %v, CA requests: %d", err, caRequests.Load())
				}
				if mode == "decline" {
					path, _ := profileFile()
					files, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "ca-*.pem"))
					if len(files) != 0 {
						t.Fatalf("declining wrote files: %v", files)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("login: %v; output: %s", err, out)
			}
			if profiles.Profiles["demo"].RefreshToken != "new-token" || deviceRequests.Load() != 1 {
				t.Fatalf("login not saved or repeated: %+v, requests %d", profiles, deviceRequests.Load())
			}
			if mode == "fetch" || mode == "accept" || mode == "native-error" {
				if caRequests.Load() != 1 {
					t.Fatalf("CA requests = %d", caRequests.Load())
				}
				checkSavedCA(t, profiles.Profiles["demo"].CA, materials.CA)
				if !strings.Contains(out.String(), "Warning:") || !strings.Contains(out.String(), "SHA-256:") {
					t.Fatalf("missing warning: %s", out)
				}
				if strings.Contains(out.String(), "[y/N]") != (mode == "accept" || mode == "native-error") {
					t.Fatalf("unexpected prompt: %s", out)
				}
			} else if caRequests.Load() != 0 {
				t.Fatal("trusted connection fetched a CA")
			}
		})
	}
}

func TestFetchCA_RejectsInvalidResponses(t *testing.T) {
	materials := testCAMaterials(t, "127.0.0.1")
	other := testCAMaterials(t, "127.0.0.1")
	leaf := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: materials.Config.Certificates[0].Certificate[0]})
	for _, tc := range []struct {
		name    string
		body    []byte
		status  int
		message string
	}{
		{"missing", nil, 404, "no generated certificate"},
		{"server-error", nil, 500, "HTTP 500"},
		{"invalid", []byte("not PEM"), 200, "exactly one"},
		{"multiple", append(append([]byte{}, materials.CA...), other.CA...), 200, "exactly one"},
		{"trailing", append(append([]byte{}, materials.CA...), []byte("garbage")...), 200, "exactly one"},
		{"oversized", []byte(strings.Repeat("x", (1<<20)+1)), 200, "exceeds"},
		{"leaf", leaf, 200, "root CA"},
		{"unrelated-root", other.CA, 200, "does not verify"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			server := startCAServer(t, materials, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status); w.Write(tc.body) })
			_, err := fetchAndSaveCA(t.Context(), server.URL, io.Discard, false)
			if err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("error = %v, want %s", err, tc.message)
			}
			path, _ := profileFile()
			files, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "ca-*.pem"))
			if len(files) != 0 {
				t.Fatalf("failed import wrote files: %v", files)
			}
		})
	}
}

func TestFetchCA_RejectsRedirectsAndHTTP(t *testing.T) {
	materials := testCAMaterials(t, "127.0.0.1")
	for _, https := range []bool{false, true} {
		t.Run(map[bool]string{false: "HTTP", true: "HTTPS"}[https], func(t *testing.T) {
			var requests atomic.Int32
			target := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1); w.Write(materials.CA) }))
			if https {
				target.StartTLS()
			} else {
				target.Start()
			}
			defer target.Close()
			source := startCAServer(t, materials, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, http.StatusFound) })
			if _, err := fetchAndSaveCA(t.Context(), source.URL, io.Discard, false); err == nil || !strings.Contains(err.Error(), "redirect") {
				t.Fatalf("redirect: %v", err)
			}
			if !https {
				if _, err := fetchAndSaveCA(t.Context(), target.URL, io.Discard, false); err == nil || !strings.Contains(err.Error(), "HTTPS") {
					t.Fatalf("HTTP: %v", err)
				}
			}
			if requests.Load() != 0 {
				t.Fatal("contacted redirect target or HTTP endpoint")
			}
		})
	}
}

func TestFetchCA_ValidatesIntermediateWithoutTrustingIt(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	materials := testCAMaterials(t, "127.0.0.1")
	rootBlock, _ := pem.Decode(materials.CA)
	root, err := x509.ParseCertificate(rootBlock.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM, err := os.ReadFile(filepath.Join(filepath.Dir(materials.CAPath), "ca.key"))
	if err != nil {
		t.Fatal(err)
	}
	keyBlock, _ := pem.Decode(keyPEM)
	rootKey, err := x509.ParsePKCS8PrivateKey(keyBlock.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	intermediateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	intermediateTemplate := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "Intermediate"}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	intermediateDER, err := x509.CreateCertificate(rand.Reader, intermediateTemplate, root, &intermediateKey.PublicKey, rootKey)
	if err != nil {
		t.Fatal(err)
	}
	intermediate, err := x509.ParseCertificate(intermediateDER)
	if err != nil {
		t.Fatal(err)
	}
	for _, expired := range []bool{false, true} {
		t.Run(map[bool]string{false: "valid", true: "expired"}[expired], func(t *testing.T) {
			leafTemplate := &x509.Certificate{SerialNumber: big.NewInt(3), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, KeyUsage: x509.KeyUsageDigitalSignature, NotBefore: time.Now().Add(-2 * time.Hour), NotAfter: time.Now().Add(time.Hour)}
			if expired {
				leafTemplate.NotAfter = time.Now().Add(-time.Hour)
			}
			leafDER, err := x509.CreateCertificate(rand.Reader, leafTemplate, intermediate, &intermediateKey.PublicKey, intermediateKey)
			if err != nil {
				t.Fatal(err)
			}
			chain := materials
			chain.Config = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{leafDER, intermediateDER}, PrivateKey: intermediateKey}}}
			server := startCAServer(t, chain, func(w http.ResponseWriter, r *http.Request) { w.Write(materials.CA) })
			path, err := fetchAndSaveCA(t.Context(), server.URL, io.Discard, false)
			if expired {
				if err == nil || !strings.Contains(err.Error(), "expired") {
					t.Fatalf("expired chain: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			checkSavedCA(t, path, materials.CA)
			c := &client{ca: path, web: &http.Client{}}
			if err := c.ensureTransport(); err != nil {
				t.Fatal(err)
			}
			response, err := c.web.Get(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			response.Body.Close()
		})
	}
}

func TestLogin_DoesNotOfferImportForHostnameError(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	withPrompt(t, true, "yes\n")
	materials := testCAMaterials(t, "other.example")
	server := startCAServer(t, materials, func(w http.ResponseWriter, r *http.Request) { t.Errorf("unexpected request: %s", r.URL.Path) })
	out := &strings.Builder{}
	err := run(t.Context(), &client{web: &http.Client{}}, []string{"login", "--server", server.URL, "--no-browser"}, out, io.Discard)
	if err == nil || strings.Contains(out.String(), "[y/N]") {
		t.Fatalf("hostname failure: %v, output: %s", err, out)
	}
}

func checkSavedCA(t *testing.T, path string, want []byte) {
	t.Helper()
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(saved) != string(want) {
		t.Fatal("saved trust contains different or additional certificates")
	}
}

func writeTempFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "input")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

type failingTrustOutput struct {
	remaining int
	err       error
}

func (w *failingTrustOutput) Write(p []byte) (int, error) {
	if w.remaining == 0 {
		return 0, w.err
	}
	w.remaining--
	return len(p), nil
}

func TestFetchCA_DoesNotSaveTrustWhenFingerprintOrPromptCannotBeShown(t *testing.T) {
	for _, successfulWrites := range []int{0, 1} {
		t.Run(map[int]string{0: "fingerprint", 1: "prompt"}[successfulWrites], func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			withPrompt(t, true, "yes\n")
			materials := testCAMaterials(t, "127.0.0.1")
			server := startCAServer(t, materials, func(w http.ResponseWriter, _ *http.Request) { w.Write(materials.CA) })
			writeErr := errors.New("terminal output unavailable")
			_, err := fetchAndSaveCA(t.Context(), server.URL, &failingTrustOutput{remaining: successfulWrites, err: writeErr}, true)
			if !errors.Is(err, writeErr) {
				t.Fatalf("output failure was ignored: %v", err)
			}
			path, _ := profileFile()
			files, err := filepath.Glob(filepath.Join(filepath.Dir(path), "ca-*.pem"))
			if err != nil || len(files) != 0 {
				t.Fatalf("failed display saved trust: %v, %v", files, err)
			}
		})
	}
}
