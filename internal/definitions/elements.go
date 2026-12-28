package definitions

import (
	"fmt"
	"maps"
	"slices"

	"code.kilantis.com/ordos/internal/elements"
	"code.kilantis.com/ordos/internal/workflow"
)

// ElementDeclaration declares, for one element type, the counters its page
// shows as tiles, the sections of its tracking, each in display order, and
// the entries each element of the type receives.
type ElementDeclaration struct {
	Counters []CounterDeclaration `json:"counters,omitempty" doc:"Counters shown as tiles, in display order."`
	Sections []SectionDeclaration `json:"sections,omitempty" doc:"Sections of the tracking, in display order."`
	Entries  []EntryDeclaration   `json:"entries,omitempty" doc:"Entries each element of the type receives at a run, unless it already had them."`
}

// CounterDeclaration declares a counter jobs report with ordosw usage: in sum
// mode with --count, whose reports add up, or in last mode with --value,
// whose latest report is the value.
type CounterDeclaration struct {
	Key   string `json:"key" doc:"Report name: lowercase letters, digits and single hyphens."`
	Title string `json:"title"`
	Mode  string `json:"mode" enum:"sum,last"`
	Unit  string `json:"unit,omitempty" doc:"Shown after the value, such as %."`
}

// SectionDeclaration declares a section of an element type's tracking.
type SectionDeclaration struct {
	Key   string `json:"key" doc:"Section key entries name: lowercase letters, digits and single hyphens."`
	Title string `json:"title"`
}

// EntryDeclaration declares an entry each element of a type receives, from
// ordos, at its first run after the declaration is published. An
// element that already had an entry with the key, even since deleted, does
// not receive it again; once created, the entry changes like any other.
type EntryDeclaration struct {
	Key     string `json:"key" doc:"Entry key: lowercase letters, digits and single hyphens."`
	Title   string `json:"title"`
	Section string `json:"section,omitempty" doc:"A section the element type declares."`
	State   string `json:"state,omitempty" doc:"open, done, failed or cancelled; omit for plain information."`
	Who     string `json:"who,omitempty" doc:"Who must act on an open entry: person or ordos."`
	Link    string `json:"link,omitempty" doc:"An http or https address."`
	Detail  string `json:"detail,omitempty"`
}

// Write returns the fields of the entry an element receives.
func (d EntryDeclaration) Write() elements.EntryWrite {
	optionalValue := func(value string) *string {
		if value == "" {
			return nil
		}
		return &value
	}
	return elements.EntryWrite{
		Title:   &d.Title,
		Section: optionalValue(d.Section),
		State:   optionalValue(d.State),
		Who:     optionalValue(d.Who),
		Link:    optionalValue(d.Link),
		Detail:  optionalValue(d.Detail),
	}
}

// maxDeclaredEntries bounds the entries an element type declares.
const maxDeclaredEntries = 50

// DeclaresSection reports whether d declares the section key.
func (d ElementDeclaration) DeclaresSection(key string) bool {
	return slices.ContainsFunc(d.Sections, func(section SectionDeclaration) bool { return section.Key == key })
}

// Counter returns the counter key d declares.
func (d ElementDeclaration) Counter(key string) (CounterDeclaration, bool) {
	index := slices.IndexFunc(d.Counters, func(counter CounterDeclaration) bool { return counter.Key == key })
	if index < 0 {
		return CounterDeclaration{}, false
	}
	return d.Counters[index], true
}

// maxDeclarationTitle bounds a counter, section or unit title.
const maxDeclarationTitle = 100

// CheckElementDeclarations refuses invalid element declarations, and a
// counter key declared with different modes by two element types.
func CheckElementDeclarations(declared map[string]ElementDeclaration) error {
	var refusal Refusal
	modes := map[string]string{}
	owners := map[string]string{}
	for _, typ := range slices.Sorted(maps.Keys(declared)) {
		field := "elements." + typ
		if !elements.ValidKey(typ) {
			refusal.Faults = append(refusal.Faults, Fault{Field: field, Want: "an element type of lowercase letters, digits and single hyphens", Got: fmt.Sprintf("%q", typ)})
		}
		if typ == workflow.TrialElementType {
			refusal.Faults = append(refusal.Faults, Fault{Field: field, Want: "an element type that trials do not use", Got: fmt.Sprintf("%q", typ)})
		}
		declaration := declared[typ]
		seen := map[string]bool{}
		for at, counter := range declaration.Counters {
			fieldPath := fmt.Sprintf("%s.counters[%d]", field, at)
			checkDeclared(&refusal, fieldPath, counter.Key, counter.Title, seen)
			// Usage reports accept category names up to 64 bytes.
			if len(counter.Key) > 64 {
				refusal.Faults = append(refusal.Faults, Fault{Field: fieldPath + ".key", Want: "at most 64 bytes, as required by usage reports", Got: fmt.Sprintf("%d bytes", len(counter.Key))})
			}
			if counter.Mode != "sum" && counter.Mode != "last" {
				refusal.Faults = append(refusal.Faults, Fault{Field: fieldPath + ".mode", Want: "sum or last", Got: fmt.Sprintf("%q", counter.Mode)})
			} else if mode, known := modes[counter.Key]; known && mode != counter.Mode {
				refusal.Faults = append(refusal.Faults, Fault{Field: fieldPath + ".mode", Want: fmt.Sprintf("mode %s, as element type %s declares counter %s", mode, owners[counter.Key], counter.Key), Got: counter.Mode})
			} else if !known {
				modes[counter.Key], owners[counter.Key] = counter.Mode, typ
			}
			if err := elements.CheckText(fieldPath+".unit", counter.Unit, maxDeclarationTitle); err != nil {
				refusal.Faults = append(refusal.Faults, Fault{Field: fieldPath + ".unit", Want: "printable text of at most 100 characters", Got: fmt.Sprintf("%q", counter.Unit)})
			}
		}
		seen = map[string]bool{}
		for at, section := range declaration.Sections {
			checkDeclared(&refusal, fmt.Sprintf("%s.sections[%d]", field, at), section.Key, section.Title, seen)
		}
		checkDeclaredEntries(&refusal, field, declaration)
	}
	if len(refusal.Faults) > 0 {
		return &refusal
	}
	return nil
}

// checkDeclaredEntries refuses declared entries an element could not
// receive, and entries in sections the element type does not declare.
func checkDeclaredEntries(refusal *Refusal, field string, declaration ElementDeclaration) {
	if len(declaration.Entries) > maxDeclaredEntries {
		refusal.Faults = append(refusal.Faults, Fault{Field: field + ".entries", Want: fmt.Sprintf("at most %d entries", maxDeclaredEntries), Got: fmt.Sprintf("%d", len(declaration.Entries))})
	}
	seen := map[string]bool{}
	for at, entry := range declaration.Entries {
		fieldPath := fmt.Sprintf("%s.entries[%d]", field, at)
		if !elements.ValidKey(entry.Key) {
			refusal.Faults = append(refusal.Faults, Fault{Field: fieldPath + ".key", Want: "lowercase letters, digits and single hyphens", Got: fmt.Sprintf("%q", entry.Key)})
		} else if seen[entry.Key] {
			refusal.Faults = append(refusal.Faults, Fault{Field: fieldPath + ".key", Want: "a key declared once", Got: fmt.Sprintf("%q again", entry.Key)})
		}
		seen[entry.Key] = true
		if err := entry.Write().Check(true); err != nil {
			refusal.Faults = append(refusal.Faults, Fault{Field: fieldPath, Want: "an entry jobs could write", Got: err.Error()})
		}
		if entry.Section != "" && !declaration.DeclaresSection(entry.Section) {
			refusal.Faults = append(refusal.Faults, Fault{Field: fieldPath + ".section", Want: "a section the element type declares", Got: fmt.Sprintf("%q", entry.Section)})
		}
	}
}

func checkDeclared(refusal *Refusal, fieldPath, key, title string, seen map[string]bool) {
	if !elements.ValidKey(key) {
		refusal.Faults = append(refusal.Faults, Fault{Field: fieldPath + ".key", Want: "lowercase letters, digits and single hyphens", Got: fmt.Sprintf("%q", key)})
	} else if seen[key] {
		refusal.Faults = append(refusal.Faults, Fault{Field: fieldPath + ".key", Want: "a key declared once", Got: fmt.Sprintf("%q again", key)})
	}
	seen[key] = true
	if title == "" || elements.CheckText(fieldPath+".title", title, maxDeclarationTitle) != nil {
		refusal.Faults = append(refusal.Faults, Fault{Field: fieldPath + ".title", Want: "printable text of 1 to 100 characters", Got: fmt.Sprintf("%q", title)})
	}
}
