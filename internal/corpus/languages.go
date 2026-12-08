package corpus

import (
	"slices"

	"golang.org/x/text/language"
)

type Languages struct {
	Exchange      string   `json:"exchange"`
	Documentation string   `json:"documentation"`
	Additional    []string `json:"additional"`
}

func DefaultLanguages() Languages {
	return Languages{Exchange: "en", Documentation: "en", Additional: []string{}}
}

func (l Languages) Clone() Languages { l.Additional = slices.Clone(l.Additional); return l }

func (l Languages) Normalize() (Languages, error) {
	l = l.Clone()
	if l.Additional == nil {
		l.Additional = []string{}
	}
	if len(l.Additional) > 64 {
		return Languages{}, &ValidationError{Field: "languages.additional", Problem: "must contain at most 64 languages"}
	}
	normalize := func(field, value string) (string, error) {
		if value == "" || len(value) > 64 {
			return "", &ValidationError{Field: field, Problem: "must be a language tag of at most 64 bytes"}
		}
		tag, err := language.Parse(value)
		if err != nil {
			return "", &ValidationError{Field: field, Problem: "must be a valid language tag"}
		}
		return tag.String(), nil
	}
	var err error
	if l.Exchange, err = normalize("languages.exchange", l.Exchange); err != nil {
		return Languages{}, err
	}
	if l.Documentation, err = normalize("languages.documentation", l.Documentation); err != nil {
		return Languages{}, err
	}
	seen := []string{l.Documentation}
	for i, tag := range l.Additional {
		if l.Additional[i], err = normalize("languages.additional", tag); err != nil {
			return Languages{}, err
		}
		if slices.Contains(seen, l.Additional[i]) {
			return Languages{}, &ValidationError{Field: "languages.additional", Problem: "must not duplicate documentary languages"}
		}
		seen = append(seen, l.Additional[i])
	}
	return l, nil
}

// ParseLanguage normalizes one language tag for storage.
func ParseLanguage(value string) (string, error) {
	if value == "" || len(value) > 64 {
		return "", &ValidationError{Field: "language", Problem: "must be a valid language tag"}
	}
	tag, err := language.Parse(value)
	if err != nil {
		return "", &ValidationError{Field: "language", Problem: "must be a valid language tag"}
	}
	return tag.String(), nil
}

// NormalizeLanguageFilters applies the same exact-tag matching to both search engines.
func NormalizeLanguageFilters(values []string) ([]string, error) {
	if len(values) > 256 {
		return nil, &ValidationError{Field: "languages", Problem: "must contain at most 256 values"}
	}
	result := make([]string, len(values))
	for i, value := range values {
		if value == "" || len(value) > 64 {
			return nil, &ValidationError{Field: "languages", Problem: "must contain language tags of at most 64 bytes"}
		}
		tag, err := language.Parse(value)
		if err != nil {
			return nil, &ValidationError{Field: "languages", Problem: "must contain valid language tags"}
		}
		result[i] = tag.String()
	}
	return result, nil
}
