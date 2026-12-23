package settings

import (
	"strings"
	"testing"
)

func TestOIDCSettings(t *testing.T) {
	config := httpsBase(t) + `
oidc:
  issuer: https://login.example.com/realms/test
  client-id: ordos
  users:
    subject: alice
`
	secrets := wholeSecrets + "oidc-client-secret: private-value\n"
	got, err := read([]byte(config), []byte(secrets))
	if err != nil || got.OIDC.Users["subject"] != "alice" || got.OIDC.Secret != "private-value" {
		t.Fatalf("OIDC settings: %v", err)
	}
	for _, bad := range []string{"http://login.example.com", "https://user@issuer.example", "https://id.example?query", "https://id.example#fragment"} {
		if _, err := read([]byte(strings.Replace(config, got.OIDC.Issuer, bad, 1)), []byte(secrets)); err == nil {
			t.Errorf("accepted issuer %s", bad)
		}
	}
	if _, err := read([]byte(config), []byte(wholeSecrets)); err == nil {
		t.Error("accepted missing secret")
	}
	if _, err := read([]byte(config+"    subject: bob\n"), []byte(secrets)); err == nil {
		t.Error("accepted duplicate mapping")
	}
}
