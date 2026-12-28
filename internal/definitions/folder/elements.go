package folder

import (
	"bytes"
	"encoding/json"
	"fmt"

	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/documents"
)

// ReadElement reads the declaration of an element type as a project document
// writes it: the counters, sections and entries are objects by key, whose
// order is the one shown.
func ReadElement(typ string, raw json.RawMessage) (definitions.ElementDeclaration, error) {
	var declaration definitions.ElementDeclaration
	parts, err := documents.ReadObject(raw)
	if err != nil {
		return declaration, fmt.Errorf("elements.%s must be an object", typ)
	}
	for _, part := range parts.Keys() {
		if part != "counters" && part != "sections" && part != "entries" {
			return declaration, fmt.Errorf("unknown field %q in elements.%s; declare counters, sections and entries", part, typ)
		}
		entries, err := documents.ReadObject(parts.Raw(part))
		if err != nil {
			return declaration, fmt.Errorf("elements.%s.%s must be an object", typ, part)
		}
		for _, key := range entries.Keys() {
			switch part {
			case "counters":
				counter := definitions.CounterDeclaration{}
				err = readEntry(entries.Raw(key), &counter)
				counter.Key = key
				declaration.Counters = append(declaration.Counters, counter)
			case "sections":
				section := definitions.SectionDeclaration{}
				err = readEntry(entries.Raw(key), &section)
				section.Key = key
				declaration.Sections = append(declaration.Sections, section)
			case "entries":
				entry := definitions.EntryDeclaration{}
				err = readEntry(entries.Raw(key), &entry)
				entry.Key = key
				declaration.Entries = append(declaration.Entries, entry)
			}
			if err != nil {
				return declaration, fmt.Errorf("elements.%s.%s.%s: %w", typ, part, key, err)
			}
		}
	}
	return declaration, nil
}

// readEntry decodes a counter, a section or an entry, whose key is that of the
// object holding it.
func readEntry(raw json.RawMessage, value any) error {
	fields, err := documents.ReadObject(raw)
	if err != nil {
		return err
	}
	if fields.Raw("key") != nil {
		return fmt.Errorf("unknown field %q", "key")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(value)
}

// Element writes a declaration as ReadElement reads it.
func Element(declaration definitions.ElementDeclaration) (json.RawMessage, error) {
	var parts documents.Object
	for _, part := range []struct {
		name   string
		values any
	}{{"counters", declaration.Counters}, {"sections", declaration.Sections}, {"entries", declaration.Entries}} {
		encoded, err := encode(part.values)
		if err != nil {
			return nil, err
		}
		var listed []json.RawMessage
		if err := json.Unmarshal(encoded, &listed); err != nil {
			return nil, err
		}
		var entries documents.Object
		for _, one := range listed {
			fields, err := documents.ReadObject(one)
			if err != nil {
				return nil, err
			}
			var key string
			if err := json.Unmarshal(fields.Raw("key"), &key); err != nil {
				return nil, err
			}
			fields.Remove("key")
			entries.Set(key, fields)
		}
		if len(listed) > 0 {
			parts.Set(part.name, entries)
		}
	}
	return encode(parts)
}
