package access

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ErrInvalidPrincipal marks a malformed IAM binding principal.
var ErrInvalidPrincipal = errors.New("invalid principal")

// FederationPrincipalPrefix begins every federation-derived principal:
// fed:<federation>:<attribute>:<value>. It is reserved: no local user or
// service-account principal can carry it.
const FederationPrincipalPrefix = "fed:"

// SubjectAttribute is the attribute a federation's identity template
// renders, and the slot of a verified caller's own principal,
// fed:<federation>:subject:<identity>. It is reserved only against being
// declared as a mapped attribute, so no mapping can shadow an identity; a
// binding may require it, which targets one exact caller.
const SubjectAttribute = "subject"

// A federation ID and an attribute name are slugs; a criterion value is
// arbitrary text, since it is compared against a rendered claim.
const (
	maxSlug           = 64
	maxCriterionValue = 512
)

// CheckSlug restricts a federation ID or an attribute name to lowercase
// ASCII letters, digits and hyphens. Neither can hold a colon, a dot or an
// '@', so a principal is read by cutting its first three colons and keeping
// whatever follows as the value.
func CheckSlug(kind, value string) error {
	if value == "" || len(value) > maxSlug {
		return fmt.Errorf("%w: %s must contain 1 to %d characters", ErrInvalidPrincipal, kind, maxSlug)
	}
	for _, r := range value {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' {
			continue
		}
		return fmt.Errorf("%w: %s must contain only lowercase letters, digits and hyphens", ErrInvalidPrincipal, kind)
	}
	return nil
}

// CheckFederationID validates a federation identifier.
func CheckFederationID(id string) error { return CheckSlug("federation ID", id) }

// CheckCriterionValue validates the value half of a federated principal. It
// is matched literally against a rendered attribute, so it may contain a
// slash, a colon, an '@' or a percent sign.
func CheckCriterionValue(value string) error {
	switch {
	case value == "" || len(value) > maxCriterionValue:
		return fmt.Errorf("%w: value must contain 1 to %d bytes", ErrInvalidPrincipal, maxCriterionValue)
	case !utf8.ValidString(value) || strings.ContainsFunc(value, unicode.IsControl):
		return fmt.Errorf("%w: value must be text without control characters", ErrInvalidPrincipal)
	}
	return nil
}

// EncodeFederationPrincipal builds fed:<federation>:<attribute>:<value>.
func EncodeFederationPrincipal(federationID, attribute, value string) string {
	return FederationPrincipalPrefix + federationID + ":" + attribute + ":" + value
}

// ParseFederationPrincipal splits a federated principal into the federation,
// the attribute it constrains and the value that attribute must render to.
// Only the first three colons delimit; the rest is the literal value. The
// attribute may be "subject", which targets one exact caller identity.
func ParseFederationPrincipal(principal string) (federationID, attribute, value string, err error) {
	parts := strings.SplitN(principal, ":", 4)
	if len(parts) != 4 || parts[0]+":" != FederationPrincipalPrefix {
		return "", "", "", fmt.Errorf("%w: a federated principal is fed:<federation>:<attribute>:<value>", ErrInvalidPrincipal)
	}
	federationID, attribute, value = parts[1], parts[2], parts[3]
	if err := CheckFederationID(federationID); err != nil {
		return "", "", "", err
	}
	if err := CheckSlug("attribute name", attribute); err != nil {
		return "", "", "", err
	}
	if err := CheckCriterionValue(value); err != nil {
		return "", "", "", err
	}
	return federationID, attribute, value, nil
}

// CallerPrincipal names a verified federated caller by its rendered identity.
func CallerPrincipal(federationID, subject string) string {
	return EncodeFederationPrincipal(federationID, SubjectAttribute, subject)
}

// UnionRoles deduplicates roles across every matched grant, preserving the
// order roles are first seen.
func UnionRoles(grants [][]Role) []Role {
	seen := map[Role]struct{}{}
	var out []Role
	for _, roles := range grants {
		for _, role := range roles {
			if _, ok := seen[role]; ok {
				continue
			}
			seen[role] = struct{}{}
			out = append(out, role)
		}
	}
	return out
}
