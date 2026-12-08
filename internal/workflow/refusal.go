package workflow

import (
	"fmt"
	"strings"
)

// Fault describes an invalid field, its expected value, and its actual value.
type Fault struct {
	Field string
	Want  string
	Got   string
}

// Error formats the fault as a single line suitable for display beside a field.
func (f Fault) Error() string {
	if f.Field == "" {
		return fmt.Sprintf("want %s, got %s", f.Want, f.Got)
	}
	return fmt.Sprintf("field %s: want %s, got %s", f.Field, f.Want, f.Got)
}

// Refusal collects validation faults so callers can correct a definition in
// one pass, before any part of it is stored or executed.
type Refusal struct {
	Faults []Fault
}

// Error formats one fault per line in validation order.
func (r *Refusal) Error() string {
	messages := make([]string, 0, len(r.Faults))
	for _, fault := range r.Faults {
		messages = append(messages, fault.Error())
	}
	return strings.Join(messages, "\n")
}

// refuse adds a fault to the refusal.
func (r *Refusal) refuse(field, want, got string) {
	r.Faults = append(r.Faults, Fault{Field: field, Want: want, Got: got})
}

// err returns nil when validation succeeded, avoiding a non-nil error interface
// containing an empty refusal.
func (r *Refusal) err() error {
	if len(r.Faults) == 0 {
		return nil
	}
	return r
}

// Element components are used in concurrency keys, URL paths, and folder names.
// Bound them at input validation so every consumer receives the same limits.
// These byte limits are application policy.
const (
	maxElementTypeBytes = 20
	maxElementIDBytes   = 40
)

// isElementPart accepts slugs within maxBytes: lowercase letters and digits,
// with single hyphens between them (^[a-z0-9]+(-[a-z0-9]+)*$). Unlike workflow
// identifiers, external element identifiers may start with digits: issue/482.
func isElementPart(part string, maxBytes int) bool {
	if part == "" || len(part) > maxBytes {
		return false
	}
	previous := '-'
	for _, char := range part {
		switch {
		case char >= 'a' && char <= 'z', char >= '0' && char <= '9':
		case char == '-' && previous != '-':
		default:
			return false
		}
		previous = char
	}
	return previous != '-'
}

// isIdentifier applies the identifier syntax documented in docs/formats.md:
// letters, digits, and hyphens, starting with a letter. Identifiers contain
// neither separator used to compose concurrency keys and fit in URL paths.
func isIdentifier(name string) bool {
	if name == "" {
		return false
	}
	for index, char := range name {
		switch {
		case char >= 'a' && char <= 'z', char >= 'A' && char <= 'Z':
		case char >= '0' && char <= '9', char == '-':
			if index == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}
