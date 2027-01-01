package documents

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Merger joins what several documents declare of one object. Objects merge
// field by field, lists are concatenated, and any other value is declared
// once.
type Merger struct {
	// places maps a field path, joined by NUL, to the document that added it.
	places map[string]string
}

// Merge adds a field declared at place to object.
func (m *Merger) Merge(object map[string]any, field string, value any, place string) error {
	if m.places == nil {
		m.places = map[string]string{}
	}
	return m.merge(object, []string{field}, value, place)
}

func (m *Merger) merge(parent map[string]any, field []string, value any, place string) error {
	key := field[len(field)-1]
	existing, found := parent[key]
	if !found {
		parent[key] = value
		m.places[strings.Join(field, "\x00")] = place
		return nil
	}
	switch current := existing.(type) {
	case map[string]any:
		if incoming, isObject := value.(map[string]any); isObject {
			for _, name := range slices.Sorted(maps.Keys(incoming)) {
				if err := m.merge(current, append(slices.Clip(field), name), incoming[name], place); err != nil {
					return err
				}
			}
			return nil
		}
	case []any:
		if incoming, isList := value.([]any); isList {
			parent[key] = append(slices.Clip(current), incoming...)
			return nil
		}
	}
	return fmt.Errorf("%s: %s is also declared in %s", place, fieldPath(field), m.origin(field))
}

// origin returns the document that added the value at a path or its nearest
// ancestor.
func (m *Merger) origin(field []string) string {
	for length := len(field); length > 0; length-- {
		if place, found := m.places[strings.Join(field[:length], "\x00")]; found {
			return place
		}
	}
	return "another document"
}

var plainField = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)

// fieldPath displays a path as dotted fields, quoting names that are not plain.
func fieldPath(field []string) string {
	var shown strings.Builder
	for index, name := range field {
		switch {
		case !plainField.MatchString(name):
			shown.WriteString("[" + strconv.Quote(name) + "]")
		case index > 0:
			shown.WriteString("." + name)
		default:
			shown.WriteString(name)
		}
	}
	return shown.String()
}
