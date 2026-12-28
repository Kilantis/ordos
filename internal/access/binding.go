package access

import (
	"errors"
	"strings"
)

var ErrNoBinding = errors.New("IAM binding does not exist")

// ServicePrincipalPrefix begins a service-account principal, e.g. "sa:ci-bot".
const ServicePrincipalPrefix = "sa:"

// Binding is what a local or federated principal is assigned.
type Binding struct {
	ETag      string
	Principal string
	Kind      string
	Roles     []Assignment
}

// Binding kinds, derived from the principal's prefix for display grouping.
const (
	BindingUser       = "user"
	BindingService    = "service"
	BindingFederation = "federation"
)

// AccountPrincipal names a local account of the kind.
func AccountPrincipal(kind, id string) string {
	if kind == BindingService {
		return ServicePrincipalPrefix + id
	}
	return id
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
