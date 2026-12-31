//go:build integration

package tlscerts

import (
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/settings"
)

func leafOf(t *testing.T, m Materials) *x509.Certificate {
	t.Helper()
	if len(m.Config.Certificates) != 1 {
		t.Fatalf("certificates = %d, want 1", len(m.Config.Certificates))
	}
	cert, err := x509.ParseCertificate(m.Config.Certificates[0].Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

// A fresh directory generates a root that signs a leaf for the requested
// host, with the private key written unreadable by other accounts.
func TestLoad_GeneratesRootAndLeaf(t *testing.T) {
	dir := t.TempDir()
	m, err := Load(settings.TLS{Enabled: true}, dir, []string{"ordos.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.CA) == 0 {
		t.Fatal("no root CA returned for a generated certificate")
	}
	leaf := leafOf(t, m)
	if want := []string{"ordos.example.com"}; len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != want[0] {
		t.Fatalf("leaf SAN = %v, want %v", leaf.DNSNames, want)
	}
	ca, err := parseCertificate(m.CA)
	if err != nil {
		t.Fatal(err)
	}
	if err := leaf.CheckSignatureFrom(ca); err != nil {
		t.Fatalf("leaf is not signed by the returned root: %v", err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, "tls", "server.key"))
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0600 {
			t.Errorf("server.key permissions = %v, want 0600", perm)
		}
	}
}

// Restarting keeps the root and an unexpired server certificate.
func TestLoad_ReusesAnUnchangedCertificate(t *testing.T) {
	dir := t.TempDir()
	first, err := Load(settings.TLS{Enabled: true}, dir, []string{"ordos.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := Load(settings.TLS{Enabled: true}, dir, []string{"ordos.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if leafOf(t, first).SerialNumber.Cmp(leafOf(t, second).SerialNumber) != 0 {
		t.Error("an unchanged host issued a new leaf certificate")
	}
	if string(first.CA) != string(second.CA) {
		t.Error("an unchanged host issued a new root CA")
	}
}

// A changed api-url host reissues the leaf without disturbing the root, so
// distributed trust in the root survives the change.
func TestLoad_ReissuesTheLeafWhenTheHostChanges(t *testing.T) {
	dir := t.TempDir()
	first, err := Load(settings.TLS{Enabled: true}, dir, []string{"ordos.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := Load(settings.TLS{Enabled: true}, dir, []string{"other.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if string(first.CA) != string(second.CA) {
		t.Error("changing the host rotated the root CA")
	}
	leaf := leafOf(t, second)
	if len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != "other.example.com" {
		t.Fatalf("reissued leaf SAN = %v, want other.example.com", leaf.DNSNames)
	}
}

// api-url can identify this server by IP address; the leaf must carry it as
// an IP SAN, not a DNS name, or clients would reject the certificate.
func TestLoad_AcceptsAnIPHost(t *testing.T) {
	dir := t.TempDir()
	m, err := Load(settings.TLS{Enabled: true}, dir, []string{"203.0.113.9"})
	if err != nil {
		t.Fatal(err)
	}
	leaf := leafOf(t, m)
	if len(leaf.IPAddresses) != 1 || leaf.IPAddresses[0].String() != "203.0.113.9" {
		t.Fatalf("leaf IP SAN = %v, want 203.0.113.9", leaf.IPAddresses)
	}
	if len(leaf.DNSNames) != 0 {
		t.Errorf("leaf also carries DNS names %v for an IP host", leaf.DNSNames)
	}
}

// A worker-facing host distinct from api-url's is covered by the same leaf,
// as both a DNS name and an IP SAN depending on how each identifies the
// server, so clients reaching either address trust the same certificate.
func TestLoad_CoversAdditionalWorkerHost(t *testing.T) {
	dir := t.TempDir()
	m, err := Load(settings.TLS{Enabled: true}, dir, []string{"ordos.example.com", "172.17.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	leaf := leafOf(t, m)
	if len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != "ordos.example.com" {
		t.Fatalf("leaf DNS SAN = %v, want ordos.example.com", leaf.DNSNames)
	}
	if len(leaf.IPAddresses) != 1 || leaf.IPAddresses[0].String() != "172.17.0.1" {
		t.Fatalf("leaf IP SAN = %v, want 172.17.0.1", leaf.IPAddresses)
	}
	if leaf.Subject.CommonName != "ordos.example.com" {
		t.Errorf("subject = %q, want the first host", leaf.Subject.CommonName)
	}
	// Reusing the exact same set of hosts keeps the same leaf.
	again, err := Load(settings.TLS{Enabled: true}, dir, []string{"ordos.example.com", "172.17.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	if leafOf(t, again).SerialNumber.Cmp(leaf.SerialNumber) != 0 {
		t.Error("an unchanged host set issued a new leaf certificate")
	}
	// Asking for fewer hosts than the leaf already covers reuses it as is:
	// coverage is checked, not equality, so a removed worker-api-url does not
	// by itself force reissuing a certificate that still works.
	narrowed, err := Load(settings.TLS{Enabled: true}, dir, []string{"ordos.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if leafOf(t, narrowed).SerialNumber.Cmp(leaf.SerialNumber) != 0 {
		t.Error("requesting a subset of an already-covered host set issued a new leaf certificate")
	}
}

// A leaf nearing expiry is replaced at the next launch, even though the root
// that signed it remains valid and unchanged.
func TestLoad_RenewsALeafNearingExpiry(t *testing.T) {
	dir := t.TempDir()
	first, err := Load(settings.TLS{Enabled: true}, dir, []string{"ordos.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	ca, caKey, _, err := loadOrCreateCA(filepath.Join(dir, "tls"))
	if err != nil {
		t.Fatal(err)
	}
	certPEM, keyPEM, err := createLeaf([]string{"ordos.example.com"}, time.Now().Add(renewBefore/2), ca, caKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tls", "server.pem"), certPEM, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tls", "server.key"), keyPEM, 0600); err != nil {
		t.Fatal(err)
	}

	renewed, err := Load(settings.TLS{Enabled: true}, dir, []string{"ordos.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	leaf := leafOf(t, renewed)
	if !leaf.NotAfter.After(time.Now().Add(renewBefore)) {
		t.Fatalf("renewed leaf NotAfter = %v, want well beyond the renewal window", leaf.NotAfter)
	}
	if string(first.CA) != string(renewed.CA) {
		t.Error("renewing a nearly expired leaf rotated the root CA")
	}
}

// Deleting only the root forces its rotation; a leaf issued under the
// retired root must not be reused, since clients trusting the new root
// would not accept it.
func TestLoad_ReissuesTheLeafWhenTheRootIsRotated(t *testing.T) {
	dir := t.TempDir()
	first, err := Load(settings.TLS{Enabled: true}, dir, []string{"ordos.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "tls", "ca.pem")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "tls", "ca.key")); err != nil {
		t.Fatal(err)
	}

	rotated, err := Load(settings.TLS{Enabled: true}, dir, []string{"ordos.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if string(first.CA) == string(rotated.CA) {
		t.Fatal("removing the root files did not rotate the CA")
	}
	leaf := leafOf(t, rotated)
	ca, err := parseCertificate(rotated.CA)
	if err != nil {
		t.Fatal(err)
	}
	if err := leaf.CheckSignatureFrom(ca); err != nil {
		t.Errorf("leaf after root rotation is not signed by the new root: %v", err)
	}
}

// A present but corrupted file must stop the server rather than silently mint
// a new root: that would rotate trust without anyone deciding to.
func TestLoad_RefusesACorruptedRoot(t *testing.T) {
	dir := t.TempDir()
	if _, err := Load(settings.TLS{Enabled: true}, dir, []string{"ordos.example.com"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tls", "ca.pem"), []byte("not a certificate"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(settings.TLS{Enabled: true}, dir, []string{"ordos.example.com"}); err == nil {
		t.Fatal("a corrupted root was silently replaced")
	}
}

// An operator-supplied certificate is used as given, and carries no root for
// distribution: trusting it is the operator's own responsibility. Nothing is
// written to the data directory in this mode.
func TestLoad_UsesAConfiguredCertificate(t *testing.T) {
	dir := t.TempDir()
	source := t.TempDir()
	ca, caKey, _, _, err := createCA()
	if err != nil {
		t.Fatal(err)
	}
	certPEM, keyPEM, err := createLeaf([]string{"configured.example.com"}, time.Now().Add(leafValidity), ca, caKey)
	if err != nil {
		t.Fatal(err)
	}
	certFile := filepath.Join(source, "server.pem")
	keyFile := filepath.Join(source, "server.key")
	if err := os.WriteFile(certFile, certPEM, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, keyPEM, 0600); err != nil {
		t.Fatal(err)
	}

	m, err := Load(settings.TLS{Enabled: true, CertificateFile: certFile, KeyFile: keyFile}, dir, []string{"ignored.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if m.CA != nil {
		t.Error("a configured certificate returned a root to distribute")
	}
	leaf := leafOf(t, m)
	if len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != "configured.example.com" {
		t.Fatalf("loaded certificate SAN = %v, want configured.example.com", leaf.DNSNames)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Errorf("a configured certificate wrote into the data directory: %v %v", entries, err)
	}
}

// A key that does not match the configured certificate must surface as an
// error, not a certificate silently unusable by TLS clients.
func TestLoad_RejectsAMismatchedConfiguredPair(t *testing.T) {
	dir := t.TempDir()
	source := t.TempDir()
	ca, caKey, _, _, err := createCA()
	if err != nil {
		t.Fatal(err)
	}
	certPEM, _, err := createLeaf([]string{"configured.example.com"}, time.Now().Add(leafValidity), ca, caKey)
	if err != nil {
		t.Fatal(err)
	}
	_, otherKeyPEM, err := createLeaf([]string{"other.example.com"}, time.Now().Add(leafValidity), ca, caKey)
	if err != nil {
		t.Fatal(err)
	}
	certFile := filepath.Join(source, "server.pem")
	keyFile := filepath.Join(source, "server.key")
	if err := os.WriteFile(certFile, certPEM, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, otherKeyPEM, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(settings.TLS{Enabled: true, CertificateFile: certFile, KeyFile: keyFile}, dir, []string{"ignored"}); err == nil {
		t.Fatal("a mismatched certificate and key were accepted")
	}
}

func TestLoad_RecoversAnInterruptedLeafWrite(t *testing.T) {
	for _, state := range []string{"mismatched key", "truncated certificate", "missing key"} {
		t.Run(state, func(t *testing.T) {
			dir := t.TempDir()
			first, err := Load(settings.TLS{Enabled: true}, dir, []string{"ordos.example.com"})
			if err != nil {
				t.Fatal(err)
			}
			certPath := filepath.Join(dir, "tls", "server.pem")
			keyPath := filepath.Join(dir, "tls", "server.key")
			switch state {
			case "mismatched key":
				ca, key, _, err := loadOrCreateCA(filepath.Join(dir, "tls"))
				if err != nil {
					t.Fatal(err)
				}
				certPEM, _, err := createLeaf([]string{"ordos.example.com"}, time.Now().Add(leafValidity), ca, key)
				if err != nil {
					t.Fatal(err)
				}
				// The process stopped after replacing the certificate, before its key.
				err = os.WriteFile(certPath, certPEM, 0644)
				if err != nil {
					t.Fatal(err)
				}
			case "truncated certificate":
				err = os.WriteFile(certPath, []byte("-----BEGIN CERTIFICATE-----"), 0644)
			case "missing key":
				err = os.Remove(keyPath)
			}
			if err != nil {
				t.Fatal(err)
			}
			recovered, err := Load(settings.TLS{Enabled: true}, dir, []string{"ordos.example.com"})
			if err != nil {
				t.Fatal(err)
			}
			if string(first.CA) != string(recovered.CA) {
				t.Fatal("recovering the server certificate replaced the trusted root")
			}
			roots := x509.NewCertPool()
			roots.AppendCertsFromPEM(first.CA)
			if _, err := leafOf(t, recovered).Verify(x509.VerifyOptions{Roots: roots, DNSName: "ordos.example.com"}); err != nil {
				t.Fatalf("recovered certificate is not trusted: %v", err)
			}
			if _, err := tls.LoadX509KeyPair(certPath, keyPath); err != nil {
				t.Fatalf("recovered pair on disk is unusable: %v", err)
			}
		})
	}
}

// Refuse unusable trust material even when an existing leaf needs no renewal.
// Replacing the root automatically would invalidate copies trusted by clients.
func TestLoad_RefusesInvalidGeneratedRootWithoutReplacingFiles(t *testing.T) {
	for _, state := range []string{"expired", "not yet valid", "mismatched key", "not a CA"} {
		t.Run(state, func(t *testing.T) {
			dir := t.TempDir()
			if _, err := Load(settings.TLS{Enabled: true}, dir, []string{"ordos.example.com"}); err != nil {
				t.Fatal(err)
			}
			rootDir := filepath.Join(dir, "tls")
			cert, key, _, err := loadOrCreateCA(rootDir)
			if err != nil {
				t.Fatal(err)
			}
			switch state {
			case "expired":
				cert.NotAfter = time.Now().Add(-time.Hour)
			case "not yet valid":
				cert.NotBefore = time.Now().Add(time.Hour)
			case "not a CA":
				cert.IsCA = false
			case "mismatched key":
				_, _, _, otherKey, err := createCA()
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(rootDir, "ca.key"), otherKey, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if state != "mismatched key" {
				der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(rootDir, "ca.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0644); err != nil {
					t.Fatal(err)
				}
			}
			original := map[string][]byte{}
			for _, name := range []string{"ca.pem", "ca.key", "server.pem", "server.key"} {
				data, err := os.ReadFile(filepath.Join(rootDir, name))
				if err != nil {
					t.Fatal(err)
				}
				original[name] = data
			}
			if _, err := Load(settings.TLS{Enabled: true}, dir, []string{"ordos.example.com"}); err == nil || !strings.Contains(err.Error(), "root CA") {
				t.Fatalf("invalid root accepted or error lacks context: %v", err)
			}
			for name, before := range original {
				after, err := os.ReadFile(filepath.Join(rootDir, name))
				if err != nil || !bytes.Equal(before, after) {
					t.Errorf("invalid root changed %s: %v", name, err)
				}
			}
		})
	}
}

func TestLeafValidityDoesNotExceedRoot(t *testing.T) {
	ca, key, _, _, err := createCA()
	if err != nil {
		t.Fatal(err)
	}
	ca.NotAfter = time.Now().Add(time.Hour).Truncate(time.Second)
	certPEM, _, err := createLeaf([]string{"ordos.example"}, time.Now().Add(leafValidity), ca, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := parseCertificate(certPEM)
	if err != nil {
		t.Fatal(err)
	}
	if cert.NotAfter.After(ca.NotAfter) {
		t.Fatal("leaf outlives its root")
	}
}

func TestLoadRenewsLeafThatIsNotYetValid(t *testing.T) {
	dir := t.TempDir()
	original, err := Load(settings.TLS{Enabled: true}, dir, []string{"ordos.example"})
	if err != nil {
		t.Fatal(err)
	}
	rootDir := filepath.Join(dir, "tls")
	ca, caKey, _, err := loadOrCreateCA(rootDir)
	if err != nil {
		t.Fatal(err)
	}
	leaf := leafOf(t, original)
	leaf.NotBefore = time.Now().Add(time.Hour)
	der, err := x509.CreateCertificate(rand.Reader, leaf, ca, leaf.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootDir, "server.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0644); err != nil {
		t.Fatal(err)
	}
	renewed, err := Load(settings.TLS{Enabled: true}, dir, []string{"ordos.example"})
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(original.CA)
	if _, err := leafOf(t, renewed).Verify(x509.VerifyOptions{Roots: roots, DNSName: "ordos.example"}); err != nil {
		t.Fatalf("reused an unusable leaf: %v", err)
	}
}

func TestRenewalProtectsTheNewKey(t *testing.T) {
	dir := t.TempDir()
	config := settings.TLS{Enabled: true}
	if _, err := Load(config, dir, []string{"old.example.com"}); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(dir, dirName, "server.key")
	if err := os.Chmod(key, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(config, dir, []string{"new.example.com"}); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(key); err != nil || info.Mode().Perm() != 0600 {
		t.Errorf("renewed key permissions: %v, %v", info, err)
	}
}
