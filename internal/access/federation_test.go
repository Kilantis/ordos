package access_test

import (
	"errors"
	"testing"

	"code.kilantis.com/ordos/internal/access"
)

func TestFederationPrincipal_KeepsTheValueLiteral(t *testing.T) {
	const value = "org/name:refs/heads/main@host%2F"
	principal := access.EncodeFederationPrincipal("github-actions", "target", value)
	if principal != "fed:github-actions:target:"+value {
		t.Fatalf("EncodeFederationPrincipal = %q", principal)
	}
	federationID, attribute, decoded, err := access.ParseFederationPrincipal(principal)
	if err != nil {
		t.Fatalf("ParseFederationPrincipal(%q): %v", principal, err)
	}
	if federationID != "github-actions" || attribute != "target" || decoded != value {
		t.Fatalf("round trip = %q, %q, %q", federationID, attribute, decoded)
	}
}

func TestFederationPrincipal_Refusals(t *testing.T) {
	cases := []struct {
		name      string
		principal string
	}{
		{"no prefix", "github-actions:target:value"},
		{"no attribute", "fed:github-actions"},
		{"no value", "fed:github-actions:target"},
		{"empty value", "fed:github-actions:target:"},
		{"uppercase federation", "fed:GitHub:target:value"},
		{"dotted federation", "fed:github.actions:target:value"},
		{"attribute with an @", "fed:github-actions:tar@get:value"},
		{"control character in the value", "fed:github-actions:target:a\nb"},
	}
	for _, c := range cases {
		if _, _, _, err := access.ParseFederationPrincipal(c.principal); !errors.Is(err, access.ErrInvalidPrincipal) {
			t.Errorf("%s: ParseFederationPrincipal(%q) = %v, want an invalid principal", c.name, c.principal, err)
		}
	}
}

// A caller's own principal is also the principal that targets it exactly:
// binding fed:<federation>:subject:<identity> grants that one identity.
func TestCallerPrincipal_IsBindableAsAnExactIdentity(t *testing.T) {
	caller := access.CallerPrincipal("github-actions", "org/name:refs/heads/main")
	if caller != "fed:github-actions:subject:org/name:refs/heads/main" {
		t.Fatalf("CallerPrincipal = %q", caller)
	}
	federationID, attribute, value, err := access.ParseFederationPrincipal(caller)
	if err != nil {
		t.Fatalf("ParseFederationPrincipal(%q): %v", caller, err)
	}
	if federationID != "github-actions" || attribute != access.SubjectAttribute || value != "org/name:refs/heads/main" {
		t.Fatalf("round trip = %q, %q, %q", federationID, attribute, value)
	}
}

func TestCheckAttributes(t *testing.T) {
	subject := access.Subject{Value: "{{sub}}"}
	cases := []struct {
		name       string
		attributes []access.Attribute
		subject    access.Subject
		valid      bool
	}{
		{"named attribute and identity", []access.Attribute{{Name: "target", Value: "{{repository}}:{{ref}}"}}, subject, true},
		{"reserved name", []access.Attribute{{Name: "subject", Value: "{{sub}}"}}, subject, false},
		{"uppercase name", []access.Attribute{{Name: "Target", Value: "{{sub}}"}}, subject, false},
		{"duplicate name", []access.Attribute{{Name: "target", Value: "{{sub}}"}, {Name: "target", Value: "{{aud}}"}}, subject, false},
		{"constant attribute", []access.Attribute{{Name: "target", Value: "everyone"}}, subject, false},
		{"constant identity", nil, access.Subject{Value: "everyone"}, false},
		{"unterminated placeholder", nil, access.Subject{Value: "{{sub"}, false},
	}
	for _, c := range cases {
		err := access.CheckAttributes(c.attributes, c.subject)
		if c.valid != (err == nil) {
			t.Errorf("%s: CheckAttributes = %v, want valid=%v", c.name, err, c.valid)
		}
	}
}
