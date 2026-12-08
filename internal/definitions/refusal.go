package definitions

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Fault describes a declaration error with its location, expected value and
// actual value. Error formats it on one line for display beside the field.
type Fault struct {
	Field string
	Want  string
	Got   string
}

// Error formats the location and diagnostic. An empty Want preserves a parser
// diagnostic in Got, which already explains the expected structure.
func (f Fault) Error() string {
	message := f.Got
	if f.Want != "" {
		message = fmt.Sprintf("want %s, got %s", f.Want, f.Got)
	}
	if f.Field != "" {
		message = "field " + f.Field + ": " + message
	}
	return message
}

// Refusal collects validation errors for one definition.
type Refusal struct {
	Faults []Fault
}

// Error formats faults one per line in validation order.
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

// err returns nil when no faults were collected, avoiding a non-nil error
// interface containing an empty refusal.
func (r *Refusal) err() error {
	if len(r.Faults) == 0 {
		return nil
	}
	return r
}

// maxRefusalBytes limits each value echoed in a diagnostic. The 200-byte preview
// is an application policy for readable errors, not a declaration limit.
// Without it, a large step name could be repeated in both the field
// path and its value, amplifying invalid input in the response.
const maxRefusalBytes = 200

// shorten truncates diagnostic text at a UTF-8 rune boundary.
func shorten(text string) string {
	if len(text) <= maxRefusalBytes {
		return text
	}
	at := maxRefusalBytes
	for at > 0 && !utf8.RuneStart(text[at]) {
		at--
	}
	return text[:at]
}

// quote formats a diagnostic value, using "nothing" for empty input. Truncated
// previews include the omitted byte count so they cannot be mistaken for full values.
func quote(text string) string {
	if text == "" {
		return "nothing"
	}
	preview := shorten(text)
	if len(preview) == len(text) {
		return strconv.Quote(preview)
	}
	return fmt.Sprintf("%s and %d bytes more", strconv.Quote(preview), len(text)-len(preview))
}
