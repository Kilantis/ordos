package folder

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"code.kilantis.com/ordos/internal/definitions"
)

// readElements decodes the elements object of a project fragment, by
// element type, keeping the counters, sections and entries in the order the
// file declares them.
func readElements(raw json.RawMessage) (map[string]definitions.ElementDeclaration, error) {
	types, values, err := orderedFields(raw)
	if err != nil {
		return nil, errors.New("elements must be an object of element types")
	}
	declared := make(map[string]definitions.ElementDeclaration, len(types))
	for _, typ := range types {
		parts, fields, err := orderedFields(values[typ])
		if err != nil {
			return nil, fmt.Errorf("elements.%s must be an object", typ)
		}
		var declaration definitions.ElementDeclaration
		for _, part := range parts {
			if part != "counters" && part != "sections" && part != "entries" {
				return nil, fmt.Errorf("unknown field %q in elements.%s; declare counters, sections and entries", part, typ)
			}
			keys, entries, err := orderedFields(fields[part])
			if err != nil {
				return nil, fmt.Errorf("elements.%s.%s must be an object", typ, part)
			}
			for _, key := range keys {
				field := fmt.Sprintf("elements.%s.%s.%s", typ, part, key)
				switch part {
				case "counters":
					var counter struct {
						Title string `json:"title"`
						Mode  string `json:"mode"`
						Unit  string `json:"unit"`
					}
					if err := strictly(entries[key], &counter); err != nil {
						return nil, fmt.Errorf("%s: %w", field, err)
					}
					declaration.Counters = append(declaration.Counters, definitions.CounterDeclaration{Key: key, Title: counter.Title, Mode: counter.Mode, Unit: counter.Unit})
				case "sections":
					var section struct {
						Title string `json:"title"`
					}
					if err := strictly(entries[key], &section); err != nil {
						return nil, fmt.Errorf("%s: %w", field, err)
					}
					declaration.Sections = append(declaration.Sections, definitions.SectionDeclaration{Key: key, Title: section.Title})
				case "entries":
					entry := definitions.EntryDeclaration{Key: key}
					var fields struct {
						Title   *string `json:"title"`
						Section string  `json:"section"`
						State   string  `json:"state"`
						Who     string  `json:"who"`
						Link    string  `json:"link"`
						Detail  string  `json:"detail"`
					}
					if err := strictly(entries[key], &fields); err != nil {
						return nil, fmt.Errorf("%s: %w", field, err)
					}
					if fields.Title != nil {
						entry.Title = *fields.Title
					}
					entry.Section, entry.State, entry.Who, entry.Link, entry.Detail = fields.Section, fields.State, fields.Who, fields.Link, fields.Detail
					declaration.Entries = append(declaration.Entries, entry)
				}
			}
		}
		declared[typ] = declaration
	}
	return declared, nil
}

// orderedFields returns the keys of a JSON object in order, and their values.
func orderedFields(raw json.RawMessage) ([]string, map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil, nil, errors.New("not an object")
	}
	var keys []string
	values := map[string]json.RawMessage{}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, nil, err
		}
		key := token.(string)
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, nil, err
		}
		keys = append(keys, key)
		values[key] = value
	}
	return keys, values, nil
}

// strictly decodes raw into value, refusing unknown fields.
func strictly(raw json.RawMessage, value any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(value)
}
