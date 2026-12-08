package definitions

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxNameLength bounds a workflow or trigger display name, in characters, so
// that lists and headings can show it whole.
const MaxNameLength = 100

// checkName accepts an empty name, meaning none, or UTF-8 text of at most
// MaxNameLength characters without control characters or leading or trailing
// spaces.
func checkName(refusal *Refusal, field, name string) {
	switch {
	case name == "":
	case !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl):
		refusal.refuse(field, "text without control characters", quote(name))
	case utf8.RuneCountInString(name) > MaxNameLength:
		refusal.refuse(field, fmt.Sprintf("at most %d characters", MaxNameLength), fmt.Sprintf("%d characters", utf8.RuneCountInString(name)))
	case strings.TrimSpace(name) != name:
		refusal.refuse(field, "a name without leading or trailing spaces", quote(name))
	}
}

// MaxDescriptionChars bounds a workflow description, which stays short
// enough to read in a list of workflows.
const MaxDescriptionChars = 200

func checkDescription(refusal *Refusal, field, description string) {
	switch {
	case !utf8.ValidString(description) || strings.ContainsRune(description, 0):
		refusal.refuse(field, "UTF-8 text without NUL", fmt.Sprintf("%d bytes", len(description)))
	case utf8.RuneCountInString(description) > MaxDescriptionChars:
		refusal.refuse(field, fmt.Sprintf("at most %d characters", MaxDescriptionChars), fmt.Sprintf("%d characters", utf8.RuneCountInString(description)))
	}
}

// CheckEndpointName checks the display name of the trigger definition id with
// the rules of a workflow name, and the description of each of its triggers
// with the rules of a workflow description.
func CheckEndpointName(id string, declaration EndpointDeclaration) error {
	var refusal Refusal
	field := "triggers." + shorten(id)
	checkName(&refusal, field+".name", declaration.Name)
	for _, name := range slices.Sorted(maps.Keys(declaration.Triggers)) {
		checkDescription(&refusal, field+".triggers."+shorten(name)+".description", declaration.Triggers[name].Description)
	}
	return refusal.err()
}

// IsNewID reports whether id may identify a workflow or trigger definition
// that the published definitions do not contain yet: a lowercase ASCII letter
// followed by lowercase letters, digits and hyphens. Published identifiers
// keep the syntax they were published with.
func IsNewID(id string) bool {
	if id == "" || id[0] < 'a' || id[0] > 'z' {
		return false
	}
	for i := 1; i < len(id); i++ {
		c := id[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

// NewIDFault refuses id, the index-th identifier of collection in sorted
// order, as the identifier of a new definition. collection is "workflows" or
// "triggers". The fault repeats an identifier of at most 64 printable ASCII
// characters and gives only its position otherwise, so that a diagnostic
// never echoes control sequences or a large value.
func NewIDFault(collection string, index int, id string) Fault {
	fault := Fault{Field: fmt.Sprintf("%s[%d].id", collection, index), Want: "a new identifier of lowercase letters, digits and hyphens beginning with a letter", Got: "an invalid identifier"}
	if id != "" && len(id) <= 64 && !strings.ContainsFunc(id, func(r rune) bool { return r < ' ' || r > '~' }) {
		fault.Field, fault.Got = collection+"."+id+".id", strconv.Quote(id)
	}
	return fault
}
