package corpus

import (
	"fmt"
	"math"
	"strings"
	"unicode/utf8"
)

// All character limits count Unicode code points; ContentBytes and SnippetBytes
// count UTF-8 bytes. Identity syntax is fixed, independent of these settings.
// SourceNameChars and SourceValueChars bound an entry's source fields;
// reference values share SourceValueChars, since both hold external addresses.
type Limits struct {
	ContentBytes     int
	TitleChars       int
	SourceNameChars  int
	SourceValueChars int
	References       int
	QueryChars       int
	SnippetBytes     int
	SearchResults    int
	PageItems        int
}

func DefaultLimits() Limits {
	return Limits{
		ContentBytes: 1 << 20, TitleChars: 512, SourceNameChars: 120,
		SourceValueChars: 2048, References: 64, QueryChars: 1024,
		SnippetBytes: 1024, SearchResults: 50, PageItems: 200,
	}
}

func (l Limits) Validate() error {
	for _, field := range []struct {
		name  string
		value int
	}{
		{"contentBytes", l.ContentBytes}, {"titleChars", l.TitleChars},
		{"sourceNameChars", l.SourceNameChars}, {"sourceValueChars", l.SourceValueChars},
		{"references", l.References}, {"queryChars", l.QueryChars},
		{"snippetBytes", l.SnippetBytes}, {"searchResults", l.SearchResults}, {"pageItems", l.PageItems},
	} {
		if field.value < 1 {
			return &ValidationError{Field: field.name, Problem: "must be positive"}
		}
	}
	// List and journal pagination fetch one extra row.
	if l.PageItems == math.MaxInt {
		return &ValidationError{Field: "pageItems", Problem: "must leave room for the pagination row"}
	}
	return nil
}

func (s Scope) String() string {
	switch s.Kind {
	case ProjectScope:
		return "project"
	case ElementScope:
		return "element/" + s.Type + "/" + s.ID
	case RunScope:
		return "run/" + s.ID
	case WorkflowScope:
		return "workflow/" + s.ID
	default:
		return string(s.Kind)
	}
}

func ParseScope(value string) (Scope, error) {
	p := strings.Split(value, "/")
	var s Scope
	switch {
	case len(p) == 1 && p[0] == "project":
		s.Kind = ProjectScope
	case len(p) == 2 && p[0] == "run":
		s = Scope{Kind: RunScope, ID: p[1]}
	case len(p) == 2 && p[0] == "workflow":
		s = Scope{Kind: WorkflowScope, ID: p[1]}
	case len(p) == 3 && p[0] == "element":
		s = Scope{Kind: ElementScope, Type: p[1], ID: p[2]}
	default:
		return s, &ValidationError{Field: "scope", Problem: "invalid scope"}
	}
	return s, s.Validate()
}

func (s Scope) Validate() error {
	switch s.Kind {
	case ProjectScope:
		if s.Type == "" && s.ID == "" {
			return nil
		}
	case ElementScope:
		if slug(s.Type, 20) && slug(s.ID, 40) {
			return nil
		}
	case RunScope:
		if s.Type == "" && part(s.ID, 120) {
			return nil
		}
	case WorkflowScope:
		if s.Type == "" && workflowID(s.ID) {
			return nil
		}
	}
	return &ValidationError{Field: "scope", Problem: "invalid scope"}
}

func part(value string, limit int) bool {
	if value == "" || len(value) > limit {
		return false
	}
	for _, c := range value {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// slug reports lowercase letters and digits separated by single hyphens, at
// most limit bytes: the rule runs apply to an element's type and ID.
func slug(value string, limit int) bool {
	return part(value, limit) && !strings.HasPrefix(value, "-") && !strings.HasSuffix(value, "-") && !strings.Contains(value, "--")
}

// workflowID accepts the identifiers workflows are published with: new ones
// are lowercase slugs, older ones may also use capitals, dots and underscores.
func workflowID(value string) bool {
	if value == "" || len(value) > 120 {
		return false
	}
	for _, c := range value {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}

// ValidKey reports whether a key is a usable address within a scope.
func ValidKey(key string) bool {
	return slug(key, 120)
}

func (f Filter) Validate() error {
	for _, s := range f {
		if s.AllScopes {
			if s.Scope != (Scope{}) {
				return &ValidationError{Field: "filter.scope", Problem: "all scopes cannot include an exact scope"}
			}
		} else if err := s.Scope.Validate(); err != nil {
			return &ValidationError{Field: "filter.scope", Problem: "invalid scope"}
		}
		for _, key := range s.Keys {
			if !ValidKey(key) {
				return &ValidationError{Field: "filter.keys", Problem: "must contain valid keys"}
			}
		}
	}
	return nil
}

func TextLimit(field, value string, limit int) error {
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > limit {
		return &ValidationError{Field: field, Problem: fmt.Sprintf("must be UTF-8 text of at most %d characters", limit)}
	}
	return nil
}

func ValidateActor(actor string) error {
	if strings.TrimSpace(actor) == "" {
		return &ValidationError{Field: "actor", Problem: "is required"}
	}
	return TextLimit("actor", actor, 200)
}

// Reference points at material outside the stored text.
type Reference struct {
	Type string `json:"type,omitempty"`
	ID   string `json:"id,omitempty"`
	URL  string `json:"url,omitempty"`
}

// ValidateText checks the parts of a publication that every stored text
// shares: its body, title, media type, language tag and references. It
// returns the normalized language tag.
func ValidateText(title, mediaType, language, text string, refs []Reference, l Limits) (string, error) {
	if text == "" || len(text) > l.ContentBytes || !utf8.ValidString(text) {
		return "", &ValidationError{Field: "content", Problem: fmt.Sprintf("must contain 1 to %d UTF-8 bytes", l.ContentBytes)}
	}
	if err := TextLimit("title", title, l.TitleChars); err != nil {
		return "", err
	}
	if mediaType != "text/plain" && mediaType != "text/markdown" {
		return "", &ValidationError{Field: "mediaType", Problem: "must be text/plain or text/markdown"}
	}
	tag, err := ParseLanguage(language)
	if err != nil {
		return "", err
	}
	if len(refs) > l.References {
		return "", &ValidationError{Field: "refs", Problem: fmt.Sprintf("must contain at most %d references", l.References)}
	}
	for _, ref := range refs {
		if ref == (Reference{}) {
			return "", &ValidationError{Field: "refs", Problem: "must not contain an empty reference"}
		}
		for _, value := range []string{ref.Type, ref.ID, ref.URL} {
			if err := TextLimit("reference", value, l.SourceValueChars); err != nil {
				return "", err
			}
		}
	}
	return tag, nil
}
