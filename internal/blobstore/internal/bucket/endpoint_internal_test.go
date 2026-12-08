package bucket

import (
	"strings"
	"testing"
)

func TestAddressDiagnosticsNeverRepeatURLCredentials(t *testing.T) {
	for _, endpoint := range []string{
		"https://name:private-secret@example.test/path",
		"https://name:private-secret@example.test:invalid/path",
		"https://name:private-secret@/path",
		"https://example.test/path?token=private-secret",
		"https://example.test/path#private-secret",
	} {
		_, _, err := addressOf(endpoint)
		if err == nil || strings.Contains(err.Error(), "private-secret") || !strings.Contains(err.Error(), "field endpoint") {
			t.Fatalf("endpoint diagnostic: %v", err)
		}
	}
}

// Other backend tests use HTTP, so check HTTPS selection independently. This
// verifies endpoint parsing, not TLS negotiation or certificate trust.
func TestAddressOf_SelectsTLSFromScheme(t *testing.T) {
	for _, test := range []struct {
		endpoint, address string
		secure, valid     bool
	}{
		{"https://s3.eu-west-3.amazonaws.com", "s3.eu-west-3.amazonaws.com", true, true},
		{"http://127.0.0.1:9000", "127.0.0.1:9000", false, true},
		{"https://127.0.0.1:9000", "127.0.0.1:9000", true, true},
		{"ftp://s3.eu-west-3.amazonaws.com", "", false, false},
		{"s3.eu-west-3.amazonaws.com", "", false, false},
		{"https://", "", false, false},
		// A host without a scheme must not silently select unencrypted transport.
		{"//s3.eu-west-3.amazonaws.com", "", false, false},
	} {
		t.Run(test.endpoint, func(t *testing.T) {
			address, secure, err := addressOf(test.endpoint)
			if (err == nil) != test.valid {
				t.Fatalf("endpoint %q: error = %v, want valid = %v", test.endpoint, err, test.valid)
			}
			if !test.valid {
				return
			}
			if address != test.address {
				t.Errorf("endpoint %q: address = %q, want %q", test.endpoint, address, test.address)
			}
			if secure != test.secure {
				t.Errorf("endpoint %q: TLS = %v, want %v", test.endpoint, secure, test.secure)
			}
		})
	}
}
