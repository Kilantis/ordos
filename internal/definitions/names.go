package definitions

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/corpus/entrykey"
	"code.kilantis.com/ordos/internal/workflow"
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

// MaxDescriptionChars bounds the description of a workflow, step or job, which
// stays short enough to read in a list.
const MaxDescriptionChars = 200

// requireDescription checks the description that a workflow and each of its
// steps and jobs must have.
func requireDescription(refusal *Refusal, field, description string) {
	if strings.TrimSpace(description) == "" {
		refusal.refuse(field, "a short description of what it does", "nothing")
		return
	}
	checkDescription(refusal, field, description)
}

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

// CheckIDs checks the identifiers of the workflows and trigger definitions.
func CheckIDs(defs Definitions) error {
	refusal := &Refusal{}
	for index, id := range slices.Sorted(maps.Keys(defs.Workflows)) {
		if !workflow.IsID(id) {
			refusal.Faults = append(refusal.Faults, idFault("workflows", index, id, workflow.IDSyntax))
		}
	}
	for index, id := range slices.Sorted(maps.Keys(defs.Endpoints)) {
		if !IsTriggerID(id) {
			refusal.Faults = append(refusal.Faults, idFault("triggers", index, id, "lowercase letters, digits and single hyphens, at most 200 bytes"))
		}
	}
	return refusal.err()
}

// IsTriggerID reports whether id may identify a trigger definition: a slug.
func IsTriggerID(id string) bool {
	return entrykey.Slug(id) && len(id) <= entrykey.MaxBytes
}

// idFault refuses id, the index-th identifier of collection in sorted order.
// It repeats an identifier of at most 64 printable ASCII characters and gives
// only its position otherwise, so that a diagnostic never echoes control
// sequences or a large value.
func idFault(collection string, index int, id, want string) Fault {
	fault := Fault{Field: fmt.Sprintf("%s[%d].id", collection, index), Want: want, Got: "an invalid identifier"}
	if id != "" && len(id) <= 64 && !strings.ContainsFunc(id, func(r rune) bool { return r < ' ' || r > '~' }) {
		fault.Field, fault.Got = collection+"."+id+".id", strconv.Quote(id)
	}
	return fault
}
