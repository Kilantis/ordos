package access

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Federation management errors.
var (
	ErrNoFederation      = errors.New("federation does not exist")
	ErrFederationExists  = errors.New("federation already exists")
	ErrInvalidFederation = errors.New("invalid federation")
	ErrGrantExists       = errors.New("IAM binding already exists")
	ErrAttributeOrphaned = errors.New("attribute mapping change would orphan an existing grant")
	ErrUnknownAttribute  = errors.New("attribute is not declared in the federation's mapping")
)

// maxFederationAttributes bounds how many attributes one federation maps.
const maxFederationAttributes = 50

// Attribute names one value an IAM binding can require, and the template
// that renders it from a verified token's claims.
type Attribute struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Subject renders the identity of a federated caller: the value that tells
// two callers of the same federation apart.
type Subject struct {
	Value string `json:"value"`
}

// Federation is a trusted external token issuer.
type Federation struct {
	ID string `json:"id"`
	// Name is an optional display label. Empty renders as ID in the UI/CLI;
	// it never participates in routing, matching or storage keys.
	Name         string      `json:"name,omitempty"`
	Issuer       string      `json:"issuer"`
	DiscoveryURL string      `json:"discoveryURL,omitempty"`
	Audiences    []string    `json:"audiences"`
	CABundle     string      `json:"caBundle,omitempty"`
	Attributes   []Attribute `json:"attributes"`
	Subject      Subject     `json:"subject"`
	Enabled      bool        `json:"enabled"`
	Created      time.Time   `json:"created"`
	Updated      time.Time   `json:"updated"`
}

// FederationGrant is the federated half of an IAM binding: one attribute
// that must render to one value, and the roles that earns.
type FederationGrant struct {
	ID           string    `json:"id"`
	FederationID string    `json:"federationID"`
	Attribute    string    `json:"attribute"`
	Value        string    `json:"value"`
	Roles        []Role    `json:"roles"`
	Created      time.Time `json:"created"`
	CreatedBy    string    `json:"createdBy"`
}

// Principal renders the grant's binding principal.
func (g FederationGrant) Principal() string {
	return EncodeFederationPrincipal(g.FederationID, g.Attribute, g.Value)
}

// CheckIssuer requires an absolute HTTPS issuer URL without query or fragment.
func CheckIssuer(issuer string) error {
	parsed, err := url.Parse(issuer)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.Fragment != "" || parsed.User != nil || parsed.RawQuery != "" {
		return fmt.Errorf("%w: issuer must be an absolute https URL", ErrInvalidFederation)
	}
	return nil
}

// CheckDiscoveryURL allows an empty value (derived from the issuer) or an
// absolute HTTPS URL.
func CheckDiscoveryURL(discoveryURL string) error {
	if discoveryURL == "" {
		return nil
	}
	parsed, err := url.Parse(discoveryURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.Fragment != "" || parsed.User != nil {
		return fmt.Errorf("%w: discovery URL must be an absolute https URL", ErrInvalidFederation)
	}
	return nil
}

// CheckAudiences requires at least one non-empty audience.
func CheckAudiences(audiences []string) error {
	if len(audiences) == 0 {
		return fmt.Errorf("%w: at least one audience is required", ErrInvalidFederation)
	}
	for _, a := range audiences {
		if strings.TrimSpace(a) == "" {
			return fmt.Errorf("%w: audience must not be empty", ErrInvalidFederation)
		}
	}
	return nil
}

// CheckAttributes validates the identity template and every named attribute.
func CheckAttributes(attributes []Attribute, subject Subject) error {
	if len(attributes) > maxFederationAttributes {
		return fmt.Errorf("%w: at most %d attributes", ErrInvalidFederation, maxFederationAttributes)
	}
	seen := map[string]struct{}{}
	for _, a := range attributes {
		if err := CheckSlug("attribute name", a.Name); err != nil {
			return fmt.Errorf("%w: %s", ErrInvalidFederation, err)
		}
		if a.Name == SubjectAttribute {
			return fmt.Errorf("%w: attribute name %q is reserved for the caller's identity", ErrInvalidFederation, a.Name)
		}
		if _, dup := seen[a.Name]; dup {
			return fmt.Errorf("%w: duplicate attribute name %q", ErrInvalidFederation, a.Name)
		}
		seen[a.Name] = struct{}{}
		if err := CheckTemplate("attribute "+a.Name, a.Value); err != nil {
			return err
		}
	}
	return CheckTemplate("subject", subject.Value)
}

// ResolveJSONPointer returns the value at an RFC 6901 pointer, if present.
func ResolveJSONPointer(root any, pointer string) (any, bool) {
	if pointer == "" {
		return root, true
	}
	if pointer[0] != '/' {
		return nil, false
	}
	current := root
	for _, token := range strings.Split(pointer[1:], "/") {
		token = strings.ReplaceAll(strings.ReplaceAll(token, "~1", "/"), "~0", "~")
		switch value := current.(type) {
		case map[string]any:
			next, ok := value[token]
			if !ok {
				return nil, false
			}
			current = next
		case []any:
			index, err := strconv.Atoi(token)
			if err != nil || index < 0 || index >= len(value) || strconv.Itoa(index) != token {
				return nil, false
			}
			current = value[index]
		default:
			return nil, false
		}
	}
	return current, true
}

// ScalarString accepts scalar claim values and preserves numeric identifiers exactly.
func ScalarString(value any) (string, bool) {
	switch v := value.(type) {
	case string:
		return v, true
	case bool:
		if v {
			return "true", true
		}
		return "false", true
	case json.Number:
		return v.String(), true
	}
	return "", false
}

// ResolveAttributes renders every declared attribute against a verified
// claim set. Any unresolvable attribute fails the whole verification.
func ResolveAttributes(attributes []Attribute, claims map[string]any) (map[string]string, error) {
	resolved := make(map[string]string, len(attributes))
	for _, a := range attributes {
		value, err := RenderTemplate("attribute "+a.Name, a.Value, claims)
		if err != nil {
			return nil, err
		}
		resolved[a.Name] = value
	}
	return resolved, nil
}
