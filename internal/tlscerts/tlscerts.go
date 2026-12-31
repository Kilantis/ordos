// Package tlscerts loads HTTPS certificates or generates a persistent root CA
// and server certificate. Generated server certificates renew at startup.
package tlscerts

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"slices"
	"time"

	"code.kilantis.com/ordos/internal/settings"
)

// Keep the root stable across routine server certificate renewals.
const rootValidity = 10 * 365 * 24 * time.Hour

// Renewal runs only at startup; a continuously running server can expire.
const leafValidity = 365 * 24 * time.Hour

// Renew on startup when fewer than 30 days remain.
const renewBefore = 30 * 24 * time.Hour

// clockSkew backdates NotBefore so a server clock slightly ahead of a
// client's does not make a freshly issued certificate appear not-yet-valid.
const clockSkew = 5 * time.Minute

// dirName is the subdirectory of the supplied directory holding generated
// material: ca.pem and ca.key for the root, server.pem and server.key for
// the leaf. Keys are written 0600; certificates 0644.
const dirName = "tls"

// Materials is a server's HTTPS identity, ready to serve.
type Materials struct {
	// Config carries the loaded certificate for http.Server.TLSConfig.
	Config *tls.Config
	// CA is the generated root's PEM encoding, for distribution to operators
	// and job containers. It is nil for an operator-supplied certificate,
	// whose trust is the operator's own responsibility to distribute.
	CA []byte
	// CAPath is the generated public CA file on the server. Empty
	// whenever CA is nil.
	CAPath string
}

// Load prepares TLS materials under dataDirectory/tls for the given hosts.
// Call only when config.Enabled is true.
func Load(config settings.TLS, dataDirectory string, hostnames []string) (Materials, error) {
	if config.CertificateFile != "" {
		cert, err := tls.LoadX509KeyPair(config.CertificateFile, config.KeyFile)
		if err != nil {
			return Materials{}, fmt.Errorf("loading the configured certificate: %w", err)
		}
		return Materials{Config: &tls.Config{Certificates: []tls.Certificate{cert}}}, nil
	}
	return generate(filepath.Join(dataDirectory, dirName), hostnames)
}

func generate(dir string, hostnames []string) (Materials, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return Materials{}, fmt.Errorf("preparing %s: %w", dir, err)
	}
	caCert, caKey, caPEM, err := loadOrCreateCA(dir)
	if err != nil {
		return Materials{}, err
	}
	leaf, err := loadOrRenewLeaf(dir, hostnames, caCert, caKey)
	if err != nil {
		return Materials{}, err
	}
	return Materials{
		Config: &tls.Config{Certificates: []tls.Certificate{leaf}},
		CA:     caPEM, CAPath: filepath.Join(dir, "ca.pem"),
	}, nil
}

// Reuse the root unless both files are absent. Corruption must not silently
// replace a root already trusted by clients.
func loadOrCreateCA(dir string) (*x509.Certificate, *ecdsa.PrivateKey, []byte, error) {
	certPath, keyPath := filepath.Join(dir, "ca.pem"), filepath.Join(dir, "ca.key")
	certPEM, cert, key, err := readKeyPair(certPath, keyPath)
	switch {
	case err == nil:
		// A parseable pair can still be unusable. Check it before reusing a
		// leaf, and preserve the trusted root files when validation fails.
		if !key.PublicKey.Equal(cert.PublicKey) {
			return nil, nil, nil, errors.New("generated root CA certificate and private key do not match")
		}
		if err := cert.CheckSignatureFrom(cert); err != nil {
			return nil, nil, nil, fmt.Errorf("validating the generated root CA: %w", err)
		}
		now := time.Now()
		if now.Before(cert.NotBefore) || !now.Before(cert.NotAfter) {
			return nil, nil, nil, fmt.Errorf("generated root CA is outside its validity period (%s to %s)", cert.NotBefore.UTC().Format(time.RFC3339), cert.NotAfter.UTC().Format(time.RFC3339))
		}
		return cert, key, certPEM, nil
	case !errors.Is(err, errAbsent):
		return nil, nil, nil, fmt.Errorf("reading the generated root CA: %w", err)
	}
	cert, key, certPEM, keyPEM, err := createCA()
	if err != nil {
		return nil, nil, nil, err
	}
	if err := writeFile(certPath, certPEM, 0644); err != nil {
		return nil, nil, nil, err
	}
	if err := writeFile(keyPath, keyPEM, 0600); err != nil {
		return nil, nil, nil, err
	}
	return cert, key, certPEM, nil
}

// Regenerate an incomplete or invalid server pair after an interrupted write.
// Filesystem errors other than missing files still fail startup.
func loadOrRenewLeaf(dir string, hostnames []string, caCert *x509.Certificate, caKey *ecdsa.PrivateKey) (tls.Certificate, error) {
	certPath, keyPath := filepath.Join(dir, "server.pem"), filepath.Join(dir, "server.key")
	leaf, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err == nil {
		cert, err := x509.ParseCertificate(leaf.Certificate[0])
		if err == nil && coversHosts(cert, hostnames) && cert.CheckSignatureFrom(caCert) == nil &&
			!time.Now().Before(cert.NotBefore) && time.Now().Add(renewBefore).Before(cert.NotAfter) {
			return leaf, nil
		}
	} else {
		var pathErr *os.PathError
		if errors.As(err, &pathErr) && !errors.Is(err, os.ErrNotExist) {
			return tls.Certificate{}, fmt.Errorf("reading the generated server certificate: %w", err)
		}
	}
	certPEM, keyPEM, err := createLeaf(hostnames, time.Now().Add(leafValidity), caCert, caKey)
	if err != nil {
		return tls.Certificate{}, err
	}
	if err := writeFile(certPath, certPEM, 0644); err != nil {
		return tls.Certificate{}, err
	}
	if err := writeFile(keyPath, keyPEM, 0600); err != nil {
		return tls.Certificate{}, err
	}
	return tls.X509KeyPair(certPEM, keyPEM)
}

// coversHosts checks that the certificate includes every DNS name or IP.
func coversHosts(cert *x509.Certificate, hostnames []string) bool {
	for _, hostname := range hostnames {
		if ip := net.ParseIP(hostname); ip != nil {
			if !slices.ContainsFunc(cert.IPAddresses, ip.Equal) {
				return false
			}
		} else if !slices.Contains(cert.DNSNames, hostname) {
			return false
		}
	}
	return true
}

// errAbsent means neither file of a pair exists yet, the only condition that
// generates a fresh one instead of reporting an error.
var errAbsent = errors.New("no certificate on disk")

// readKeyPair loads and parses a certificate and key written by this package.
// Returns errAbsent only when both files are missing.
func readKeyPair(certPath, keyPath string) ([]byte, *x509.Certificate, *ecdsa.PrivateKey, error) {
	certPEM, certErr := os.ReadFile(certPath)
	keyPEM, keyErr := os.ReadFile(keyPath)
	switch {
	case errors.Is(certErr, os.ErrNotExist) && errors.Is(keyErr, os.ErrNotExist):
		return nil, nil, nil, errAbsent
	case certErr != nil:
		return nil, nil, nil, certErr
	case keyErr != nil:
		return nil, nil, nil, keyErr
	}
	cert, err := parseCertificate(certPEM)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%s: %w", certPath, err)
	}
	key, err := parseKey(keyPEM)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%s: %w", keyPath, err)
	}
	// The root is distributed to clients: leave out anything else in its file.
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}), cert, key, nil
}

func parseCertificate(certPEM []byte) (*x509.Certificate, error) {
	block, _ := pem.Decode(certPEM)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errors.New("not a PEM certificate")
	}
	return x509.ParseCertificate(block.Bytes)
}

func parseKey(keyPEM []byte) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode(keyPEM)
	if block == nil || block.Type != "PRIVATE KEY" {
		return nil, errors.New("not a PEM private key")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("key type %T, want an ECDSA key", parsed)
	}
	return key, nil
}

// createCA generates a self-signed root, returning both its parsed form and
// its PEM-encoded certificate and key.
func createCA() (*x509.Certificate, *ecdsa.PrivateKey, []byte, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("generating the root key: %w", err)
	}
	serial, err := randomSerial()
	if err != nil {
		return nil, nil, nil, nil, err
	}
	subjectKeyID, err := keyID(&key.PublicKey)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "ordos generated root CA", Organization: []string{"ordos"}},
		NotBefore:             time.Now().Add(-clockSkew),
		NotAfter:              time.Now().Add(rootValidity),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		SubjectKeyId:          subjectKeyID,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("creating the root certificate: %w", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	return cert, key,
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), nil
}

// createLeaf issues a server certificate covering every host in hostnames,
// signed by the root. The first entry names the certificate's subject.
func createLeaf(hostnames []string, notAfter time.Time, caCert *x509.Certificate, caKey *ecdsa.PrivateKey) ([]byte, []byte, error) {
	if notAfter.After(caCert.NotAfter) {
		notAfter = caCert.NotAfter
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("generating the server key: %w", err)
	}
	serial, err := randomSerial()
	if err != nil {
		return nil, nil, err
	}
	subjectKeyID, err := keyID(&key.PublicKey)
	if err != nil {
		return nil, nil, err
	}
	template := &x509.Certificate{
		SerialNumber:   serial,
		Subject:        pkix.Name{CommonName: hostnames[0]},
		NotBefore:      time.Now().Add(-clockSkew),
		NotAfter:       notAfter,
		KeyUsage:       x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:    []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		SubjectKeyId:   subjectKeyID,
		AuthorityKeyId: caCert.SubjectKeyId,
	}
	for _, hostname := range hostnames {
		if ip := net.ParseIP(hostname); ip != nil {
			template.IPAddresses = append(template.IPAddresses, ip)
		} else {
			template.DNSNames = append(template.DNSNames, hostname)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, template, caCert, &key.PublicKey, caKey)
	if err != nil {
		return nil, nil, fmt.Errorf("creating the server certificate: %w", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), nil
}

// randomSerial generates a random 159-bit certificate serial number.
func randomSerial() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 159)
	serial, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return nil, fmt.Errorf("generating a certificate serial number: %w", err)
	}
	return serial, nil
}

// keyID identifies a public key in certificate chain extensions.
func keyID(key *ecdsa.PublicKey) ([]byte, error) {
	encoded, err := x509.MarshalPKIXPublicKey(key)
	if err != nil {
		return nil, err
	}
	sum := sha1.Sum(encoded)
	return sum[:], nil
}

// writeFile publishes a complete file by rename, with its own permissions.
func writeFile(path string, data []byte, mode os.FileMode) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".tls-*")
	if err != nil {
		return fmt.Errorf("preparing %s: %w", path, err)
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(data); err == nil {
		err = file.Chmod(mode)
	}
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return os.Rename(file.Name(), path)
}
