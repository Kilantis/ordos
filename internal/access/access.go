// Package access authorizes operators by role and jobs by signed token.
// It performs no I/O; callers translate its errors into API responses.
//
// Operator access is denied unless a role grants the requested permission.
// Permissions identify individual actions, while roles group those actions.
// Permissions apply to all resources: there is no per-workflow or per-run
// hierarchy. Refusal reports the missing permission for the API to display.
//
// Job tokens identify an execution and grant no operator permissions.
// Job routes resolve resource access from the captured workflow definition.
package access

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Refusal identifies a missing permission and the caller's roles. The API uses
// these fields to render an actionable response.
type Refusal struct {
	// Want is the permission the route declared and the caller does not hold.
	Want Permission
	// Roles lists the caller's roles in their original order.
	Roles []Role
}

// Error describes the missing permission and the caller's roles.
func (r *Refusal) Error() string {
	roleNames := "no role"
	if len(r.Roles) > 0 {
		names := make([]string, 0, len(r.Roles))
		for _, role := range r.Roles {
			names = append(names, string(role))
		}
		roleNames = strings.Join(names, ", ")
	}
	return fmt.Sprintf("permission %s required; caller roles: %s", r.Want, roleNames)
}

// Callers can use errors.Is to distinguish these authorization failures.
var (
	// ErrForeignOrigin rejects session mutations from another origin to prevent
	// a foreign page from submitting requests with the browser's credentials.
	ErrForeignOrigin = errors.New("session mutations require the configured interface origin")

	// ErrExpired indicates that a token has reached its expiration time.
	ErrExpired = errors.New("token expired")
)

// maxDiagnosticBytes limits untrusted values repeated in errors and logs. The 64-byte
// preview retains an identifiable prefix without echoing arbitrarily large
// origins or tokens; the exact length is a diagnostic policy.
const maxDiagnosticBytes = 64

// cutForRefusal truncates untrusted text for an error message.
func cutForRefusal(value string) string {
	if len(value) <= maxDiagnosticBytes {
		return value
	}
	end := maxDiagnosticBytes
	for end > 0 && !utf8.RuneStart(value[end]) {
		end--
	}
	return value[:end] + "…"
}
