package corpus

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/corpus/entrykey"
)

const (
	// maxSummaryChars leaves most of a passage's tokens to its text: every
	// passage is embedded with the summary.
	maxSummaryChars     = 300
	maxSourceNameChars  = 120
	maxSourceValueChars = 2048
	maxReferences       = 64
	maxQueryChars       = 1024
)

// CheckKey requires a path of slugs, such as conventions/naming.
func CheckKey(key string) error {
	if !entrykey.Valid(key) {
		return &ValidationError{Field: "key", Problem: fmt.Sprintf("must be a path of at most %d bytes whose parts are lowercase letters and digits with single hyphens between them", entrykey.MaxBytes)}
	}
	return nil
}

// CheckPrefix requires the beginning of a key. An empty prefix selects every key.
func CheckPrefix(prefix string) error {
	if !entrykey.Prefix(prefix) {
		return &ValidationError{Field: "prefix", Problem: "must be the beginning of a key"}
	}
	return nil
}

// CheckElement requires an element named type/id by the rule runs follow, or
// nothing for the global layer.
func CheckElement(element string) error {
	if element == "" {
		return nil
	}
	kind, id, found := strings.Cut(element, "/")
	if !found || !entrykey.Slug(kind) || len(kind) > 20 || !entrykey.Slug(id) || len(id) > 40 {
		return &ValidationError{Field: "element", Problem: "must name an element as type/id"}
	}
	return nil
}

func textLimit(field, value string, limit int) error {
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > limit {
		return &ValidationError{Field: field, Problem: fmt.Sprintf("must be UTF-8 text of at most %d characters", limit)}
	}
	return nil
}

func CheckQuery(query string) error {
	if query == "" {
		return &ValidationError{Field: "query", Problem: "must not be empty"}
	}
	return textLimit("query", query, maxQueryChars)
}

// CheckDocument returns the document as it is stored, with its defaults.
// language applies when the document names none.
func CheckDocument(collection Collection, document Document, maxBytes int, language string) (Document, error) {
	if document.Text == "" || len(document.Text) > maxBytes || !utf8.ValidString(document.Text) {
		return document, &ValidationError{Field: "content", Problem: fmt.Sprintf("must contain 1 to %d UTF-8 bytes", maxBytes)}
	}
	if strings.TrimSpace(document.Summary) == "" || strings.ContainsAny(document.Summary, "\r\n") {
		return document, &ValidationError{Field: "summary", Problem: "must describe the entry in one line"}
	}
	if err := textLimit("summary", document.Summary, maxSummaryChars); err != nil {
		return document, err
	}
	switch document.MediaType {
	case "":
		document.MediaType = "text/markdown"
	case "text/markdown", "text/plain":
	default:
		return document, &ValidationError{Field: "mediaType", Problem: "must be text/markdown or text/plain"}
	}
	if document.Language == "" {
		document.Language = language
	}
	var err error
	if document.Language, err = ParseLanguage(document.Language); err != nil {
		return document, err
	}
	if err := checkSource(collection, document.Source); err != nil {
		return document, err
	}
	if len(document.Refs) > maxReferences {
		return document, &ValidationError{Field: "refs", Problem: fmt.Sprintf("must contain at most %d references", maxReferences)}
	}
	for _, ref := range document.Refs {
		if ref == (Reference{}) {
			return document, &ValidationError{Field: "refs", Problem: "must not contain an empty reference"}
		}
		for _, value := range []string{ref.Type, ref.ID, ref.URL} {
			if err := textLimit("refs", value, maxSourceValueChars); err != nil {
				return document, err
			}
		}
	}
	return document, nil
}

func checkSource(collection Collection, source *Source) error {
	if collection == Memory {
		if source != nil {
			return &ValidationError{Field: "source", Problem: "belongs to knowledge; a memory has none"}
		}
		return nil
	}
	if source == nil || source.Name == "" || source.ID == "" {
		return &ValidationError{Field: "source", Problem: "must have a name and an id"}
	}
	if err := textLimit("source.name", source.Name, maxSourceNameChars); err != nil {
		return err
	}
	for _, field := range []struct{ name, value string }{{"source.id", source.ID}, {"source.url", source.URL}, {"source.version", source.Version}} {
		if err := textLimit(field.name, field.value, maxSourceValueChars); err != nil {
			return err
		}
	}
	return nil
}
