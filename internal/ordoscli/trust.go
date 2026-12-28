package ordoscli

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/term"
)

// Tests replace these to supply terminal input.
var isInteractive = func() bool { return term.IsTerminal(int(os.Stdin.Fd())) }
var promptInput io.Reader = os.Stdin

// importCA preserves an explicitly configured CA or disabled verification.
func (c *client) importCA(ctx context.Context, server string, out io.Writer, interactive bool) error {
	if c.ca != "" || c.ignoreCertificate {
		return nil
	}
	path, err := fetchAndSaveCA(ctx, server, out, interactive)
	if err != nil {
		return err
	}
	c.ca, c.transportResolved = path, false
	return nil
}

// Native verifiers can report trust failures without an UnknownAuthorityError.
// The fetched CA must still verify the certificate before we offer to import it.
func canFetchCA(err error) bool {
	var hostname x509.HostnameError
	var invalid x509.CertificateInvalidError
	if errors.As(err, &hostname) || errors.As(err, &invalid) {
		return false
	}
	var unknown x509.UnknownAuthorityError
	var verification *tls.CertificateVerificationError
	return errors.As(err, &unknown) || errors.As(err, &verification)
}

// fetchAndSaveCA verifies the server's chain with the downloaded root before
// importing it. The fingerprint still needs independent verification: an
// attacker could serve both a different root and a certificate signed by it.
func fetchAndSaveCA(ctx context.Context, server string, out io.Writer, interactive bool) (string, error) {
	if !strings.HasPrefix(server, "https://") {
		return "", fmt.Errorf("--fetch-ca requires an HTTPS server")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} // Verified below with the fetched root.
	defer transport.CloseIdleConnections()
	web := &http.Client{
		Timeout:       30 * time.Second,
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	address := strings.TrimSuffix(server, "/") + userAPI + "/ca"
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "", err
	}
	response, err := web.Do(request)
	if err != nil {
		return "", fmt.Errorf("fetching the certificate from %s: %w", server, err)
	}
	defer response.Body.Close()
	if response.StatusCode >= 300 && response.StatusCode < 400 {
		return "", fmt.Errorf("CA endpoint redirected; redirects are not followed; use --ca FILE from the server administrator")
	}
	if response.StatusCode == http.StatusNotFound {
		return "", fmt.Errorf("%s has no generated certificate to fetch; supply --ca FILE directly", server)
	}
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("fetching the certificate from %s: HTTP %d", server, response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if err != nil {
		return "", fmt.Errorf("fetching the certificate from %s: %w", server, err)
	}
	if len(body) > 1<<20 {
		return "", fmt.Errorf("CA response exceeds 1 MiB")
	}
	body = []byte(strings.TrimSpace(string(body)))
	block, rest := pem.Decode(body)
	if block == nil || block.Type != "CERTIFICATE" || !strings.HasPrefix(string(body), "-----BEGIN CERTIFICATE-----") || len(strings.TrimSpace(string(rest))) != 0 {
		return "", fmt.Errorf("%s must return exactly one PEM root CA certificate", server)
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", fmt.Errorf("%s returned an invalid certificate: %w", server, err)
	}
	if !cert.IsCA || cert.CheckSignatureFrom(cert) != nil {
		return "", fmt.Errorf("%s did not return a self-signed root CA", server)
	}
	roots, intermediates := x509.NewCertPool(), x509.NewCertPool()
	roots.AddCert(cert)
	for _, intermediate := range response.TLS.PeerCertificates[1:] {
		intermediates.AddCert(intermediate)
	}
	if _, err := response.TLS.PeerCertificates[0].Verify(x509.VerifyOptions{
		DNSName: request.URL.Hostname(), Roots: roots, Intermediates: intermediates,
	}); err != nil {
		return "", fmt.Errorf("downloaded CA does not verify %s: %w", server, err)
	}
	sum := sha256.Sum256(cert.Raw)
	if _, err := fmt.Fprintf(out, "CA for %s\n  Subject: %s\n  SHA-256: %s\nWarning: the CA was downloaded without verifying the server's identity.\nCompare this fingerprint with the server administrator before trusting it.\n", server, cert.Subject, fingerprintOf(sum)); err != nil {
		return "", err
	}
	if interactive {
		if _, err := fmt.Fprint(out, "Trust this CA for this profile? [y/N] "); err != nil {
			return "", err
		}
		if !confirm() {
			return "", fmt.Errorf("certificate not imported; pass --ca FILE once you have verified it")
		}
	}
	profiles, err := profileFile()
	if err != nil {
		return "", err
	}
	// Different imports cannot overwrite a CA referenced by an existing profile.
	path := filepath.Join(filepath.Dir(profiles), fmt.Sprintf("ca-%x.pem", sum))
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".ca-")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	if err := pem.Encode(file, &pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}); err != nil {
		file.Close()
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return "", err
	}
	return path, nil
}

// fingerprintOf formats SHA-256 as colon-separated hexadecimal bytes.
func fingerprintOf(sum [sha256.Size]byte) string {
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":")
}

// confirm reads one line from promptInput and reports whether it answers yes.
func confirm() bool {
	line, _ := bufio.NewReader(promptInput).ReadString('\n')
	line = strings.ToLower(strings.TrimSpace(line))
	return line == "y" || line == "yes"
}
