package ordoscli

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"testing"
)

func TestCanFetchCA(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		want bool
	}{
		{"unknown authority", x509.UnknownAuthorityError{Cert: &x509.Certificate{}}, true},
		{"native trust failure", &tls.CertificateVerificationError{Err: errors.New("native verification failed")}, true},
		{"wrong hostname", &tls.CertificateVerificationError{Err: x509.HostnameError{Certificate: &x509.Certificate{}, Host: "other.example"}}, false},
		{"expired", &tls.CertificateVerificationError{Err: x509.CertificateInvalidError{Cert: &x509.Certificate{}, Reason: x509.Expired}}, false},
		{"connection failure", errors.New("connection refused"), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := canFetchCA(fmt.Errorf("calling login: %w", test.err)); got != test.want {
				t.Fatalf("canFetchCA = %t, want %t", got, test.want)
			}
		})
	}
}
