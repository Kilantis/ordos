package settings

import (
	"fmt"
	"strconv"
	"strings"
)

// Fault identifies an invalid field, its expected form, and the received form.
type Fault struct {
	File  string
	Field string
	Want  string
	Got   string
}

// Error formats a single validation fault.
func (f Fault) Error() string {
	message := fmt.Sprintf("want %s, got %s", f.Want, f.Got)
	if f.Field != "" {
		message = "field " + f.Field + ": " + message
	}
	if f.File != "" {
		message = f.File + ": " + message
	}
	return message
}

// Refusal contains all detected validation faults, with at least one entry.
// Reporting them together avoids a restart-and-repair cycle for each mistake.
type Refusal struct {
	Faults []Fault
}

// Error formats one fault per line, with configuration faults before secret faults.
func (r *Refusal) Error() string {
	messages := make([]string, 0, len(r.Faults))
	for _, fault := range r.Faults {
		messages = append(messages, fault.Error())
	}
	return strings.Join(messages, "\n")
}

// configReader collects validation faults for one file.
type configReader struct {
	file   string
	faults []Fault
}

// refuse records a field fault with its source file.
func (r *configReader) refuse(field, want, got string) {
	r.faults = append(r.faults, Fault{File: r.file, Field: field, Want: want, Got: got})
}

// whole records a document-level fault without attributing it to a missing field.
func (r *configReader) whole(want, got string) {
	r.faults = append(r.faults, Fault{File: r.file, Want: want, Got: got})
}

// at joins parent and child field names into a diagnostic path.
func at(under, name string) string {
	if under == "" {
		return name
	}
	return under + "." + name
}

// quote formats nonsecret values, describing empty strings as "nothing".
func quote(text string) string {
	if text == "" {
		return "nothing"
	}
	return strconv.Quote(text)
}

// oneOf formats accepted names for selection and unknown-field errors.
func oneOf(names []string) string {
	switch len(names) {
	case 0:
		return "nothing"
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}
