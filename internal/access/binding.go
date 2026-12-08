package access

import (
	"encoding/base64"
	"errors"
	"strings"
)

var ErrNoBinding = errors.New("IAM binding does not exist")

// ServicePrincipalPrefix begins a service-account principal, e.g. "sa:ci-bot".
const ServicePrincipalPrefix = "sa:"

// Binding is a local or federated principal’s role assignment.
type Binding struct {
	ETag      string `json:"-"`
	Principal string `json:"principal"`
	Kind      string `json:"kind"`
	Roles     []Role `json:"roles"`
}

// Binding kinds, derived from the principal's prefix for display grouping.
const (
	BindingUser       = "user"
	BindingService    = "service"
	BindingFederation = "federation"
)

// bindingEncoding is unpadded base64url, matching the token encoding
// convention used elsewhere for opaque identifiers.
var bindingEncoding = base64.RawURLEncoding

// BindingID returns the opaque binding identifier for a principal.
func BindingID(principal string) string {
	return bindingEncoding.EncodeToString([]byte(principal))
}

// KindOfPrincipal derives a binding's display kind from its principal prefix.
func KindOfPrincipal(principal string) string {
	switch {
	case strings.HasPrefix(principal, FederationPrincipalPrefix):
		return BindingFederation
	case strings.HasPrefix(principal, ServicePrincipalPrefix):
		return BindingService
	default:
		return BindingUser
	}
}
