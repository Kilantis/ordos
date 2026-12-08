package hooks

import (
	"fmt"
	"strings"

	"github.com/gosimple/unidecode"
)

// Element identifies the work a run acts on, such as issue/482.
type Element struct {
	// Type is the work category before the first slash.
	Type string
	// ID identifies the work within its type.
	ID string
}

// String returns the <type>/<id> representation.
func (e Element) String() string { return e.Type + "/" + e.ID }

// Element types allow 20 characters for category names; IDs allow 40 to fit
// identifiers such as hexadecimal Git commit hashes. These are application
// limits. Rejecting longer values instead of truncating them prevents distinct
// identifiers from being silently merged.
const (
	maxElementType = 20
	maxElementID   = 40
)

// ElementOf splits text at the first slash and normalizes both parts as slugs.
// Additional slashes belong to the ID and are normalized to hyphens.
// It rejects missing separators, empty normalized parts, and oversized parts,
// so each returned part matches ^[a-z0-9]+(-[a-z0-9]+)*$ within its limit, as
// runs require of a new element.
func ElementOf(text string) (Element, error) {
	typeName, id, ok := strings.Cut(text, "/")
	if !ok {
		return Element{}, fmt.Errorf("want an element in <type>/<id> format, got %s", quote(text))
	}
	element := Element{Type: slug(typeName), ID: slug(id)}
	switch {
	case element.Type == "":
		return Element{}, fmt.Errorf("want letters or digits before the first /, got %s", quote(text))
	case element.ID == "":
		return Element{}, fmt.Errorf("want letters or digits after the first /, got %s", quote(text))
	case len(element.Type) > maxElementType:
		return Element{}, fmt.Errorf("want a type of at most %d characters, got %d in %s", maxElementType, len(element.Type), quote(element.Type))
	case len(element.ID) > maxElementID:
		return Element{}, fmt.Errorf("want an identifier of at most %d characters, got %d in %s", maxElementID, len(element.ID), quote(element.ID))
	}
	return element, nil
}

// slug transliterates text to lowercase ASCII letters and digits, replacing
// runs of other characters with a hyphen and removing edge hyphens. This makes
// the result usable as a path segment, lock name, and URL component.
//
// Use the transliteration table rather than stripping accents by hand: letters
// such as ø and ł need explicit mappings, as do non-Latin alphabets.
func slug(text string) string {
	slug := make([]rune, 0, len(text))
	for _, r := range strings.ToLower(unidecode.Unidecode(text)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			slug = append(slug, r)
		case len(slug) > 0 && slug[len(slug)-1] != '-':
			slug = append(slug, '-')
		}
	}
	return strings.TrimRight(string(slug), "-")
}

// isIdentifier accepts ASCII letters, digits, and hyphens, starting with a
// letter. Step and event declarations use this identifier format.
func isIdentifier(name string) bool {
	if name == "" {
		return false
	}
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9', r == '-':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}
