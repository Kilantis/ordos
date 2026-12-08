package hooks

import (
	"fmt"
	"strconv"
	"strings"
)

// Fault describes a validation error with its field, expected value, and input.
type Fault struct {
	Field string
	Want  string
	Got   string
}

// Error formats a field error on one line.
func (f Fault) Error() string {
	if f.Field == "" {
		return fmt.Sprintf("want %s, got %s", f.Want, f.Got)
	}
	return fmt.Sprintf("field %s: want %s, got %s", f.Field, f.Want, f.Got)
}

// Refusal collects all declaration errors so callers can correct them together.
// A declaration with any errors must not be partially applied.
type Refusal struct {
	Faults []Fault
}

// Error formats faults in declaration order, one per line.
func (r *Refusal) Error() string {
	messages := make([]string, 0, len(r.Faults))
	for _, fault := range r.Faults {
		messages = append(messages, fault.Error())
	}
	return strings.Join(messages, "\n")
}

// refuse adds a validation error.
func (r *Refusal) refuse(field, want, got string) {
	r.Faults = append(r.Faults, Fault{Field: field, Want: want, Got: got})
}

// err returns nil when there are no faults, avoiding a non-nil error interface
// containing an empty refusal.
func (r *Refusal) err() error {
	if len(r.Faults) == 0 {
		return nil
	}
	return r
}

// quote quotes nonempty input and describes empty input as "nothing".
func quote(text string) string {
	if text == "" {
		return "nothing"
	}
	return strconv.Quote(text)
}
