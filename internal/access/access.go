// Package access authorizes operators by role and jobs by signed token.
// It performs no I/O; callers translate its errors into API responses.
//
// Operator access is denied unless a role grants the requested permission.
// Permissions identify individual actions, roles group those actions, and an
// assignment gives a principal a role, everywhere or under a condition.
// Refusal reports the missing permission for the API to display.
//
// A job token identifies an execution. Job routes use the captured workflow
// grants. The standard API checks the roles assigned to the workflow and job.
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
	// Want is the permission the route declared and the caller does not hold on
	// what its request reaches.
	Want Permission
	// Roles lists the caller's roles in their original order.
	Roles []Assignment
	// Limits lists the conditions under which the caller holds the permission.
	Limits []Condition
}

// Error describes the missing permission, and where the caller holds it or
// which roles it has.
func (r *Refusal) Error() string {
	if len(r.Limits) > 0 {
		return fmt.Sprintf("permission %s is limited to %s", r.Want, join(r.Limits, "; or to "))
	}
	if len(r.Roles) == 0 {
		return fmt.Sprintf("permission %s required; caller roles: no role", r.Want)
	}
	return fmt.Sprintf("permission %s required; caller roles: %s", r.Want, join(r.Roles, ", "))
}

func join[T fmt.Stringer](values []T, separator string) string {
	texts := make([]string, 0, len(values))
	for _, value := range values {
		texts = append(texts, value.String())
	}
	return strings.Join(texts, separator)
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
