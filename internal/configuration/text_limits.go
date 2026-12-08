package configuration

import (
	"fmt"
	"math"
	"slices"

	"code.kilantis.com/ordos/internal/corpus"
)

type TextLimits struct {
	ContentKiB        int `json:"contentKiB" minimum:"1"`
	TitleChars        int `json:"titleChars" minimum:"1"`
	References        int `json:"references" minimum:"1"`
	SourceNameChars   int `json:"sourceNameChars" minimum:"1"`
	SourceValueChars  int `json:"sourceValueChars" minimum:"1"`
	RequestKiB        int `json:"requestKiB" minimum:"1"`
	SearchResults     int `json:"searchResults" minimum:"1"`
	SearchResponseKiB int `json:"searchResponseKiB" minimum:"1"`
	SnippetBytes      int `json:"snippetBytes" minimum:"1"`
	ContentPageKiB    int `json:"contentPageKiB" minimum:"1" doc:"Maximum UTF-8 content bytes per page, in KiB, before JSON escaping."`
	ListItems         int `json:"listItems" minimum:"1"`
	QueryChars        int `json:"queryChars" minimum:"1"`
}

func DefaultTextLimits() TextLimits {
	l := corpus.DefaultLimits()
	return TextLimits{
		ContentKiB:        l.ContentBytes / 1024,
		TitleChars:        l.TitleChars,
		References:        l.References,
		SourceNameChars:   l.SourceNameChars,
		SourceValueChars:  l.SourceValueChars,
		QueryChars:        l.QueryChars,
		SearchResults:     l.SearchResults,
		SnippetBytes:      l.SnippetBytes,
		ListItems:         l.PageItems,
		RequestKiB:        8192,
		SearchResponseKiB: 128,
		ContentPageKiB:    64,
	}
}

// Check validates the limits of the setting named field.
func (l TextLimits) Check(field string) error {
	for _, limit := range []struct {
		name  string
		value int
	}{
		{"contentKiB", l.ContentKiB}, {"titleChars", l.TitleChars}, {"references", l.References}, {"sourceNameChars", l.SourceNameChars}, {"sourceValueChars", l.SourceValueChars}, {"requestKiB", l.RequestKiB}, {"searchResults", l.SearchResults}, {"searchResponseKiB", l.SearchResponseKiB}, {"snippetBytes", l.SnippetBytes}, {"contentPageKiB", l.ContentPageKiB}, {"listItems", l.ListItems}, {"queryChars", l.QueryChars},
	} {
		if limit.value < 1 || limit.value > math.MaxInt/1024 {
			return fmt.Errorf("%w: %s.%s must be between 1 and %d", ErrInvalid, field, limit.name, math.MaxInt/1024)
		}
	}
	if err := l.StorageLimits().Validate(); err != nil {
		return fmt.Errorf("%w: %s: %v", ErrInvalid, field, err)
	}
	return nil
}

func (l TextLimits) StorageLimits() corpus.Limits {
	return corpus.Limits{
		ContentBytes:     l.ContentKiB * 1024,
		TitleChars:       l.TitleChars,
		References:       l.References,
		SourceNameChars:  l.SourceNameChars,
		SourceValueChars: l.SourceValueChars,
		QueryChars:       l.QueryChars,
		SnippetBytes:     l.SnippetBytes,
		SearchResults:    l.SearchResults,
		PageItems:        l.ListItems,
	}
}

type TextLimitsPatch struct {
	ContentKiB        *int `json:"contentKiB,omitempty" minimum:"1"`
	TitleChars        *int `json:"titleChars,omitempty" minimum:"1"`
	References        *int `json:"references,omitempty" minimum:"1"`
	SourceNameChars   *int `json:"sourceNameChars,omitempty" minimum:"1"`
	SourceValueChars  *int `json:"sourceValueChars,omitempty" minimum:"1"`
	RequestKiB        *int `json:"requestKiB,omitempty" minimum:"1"`
	SearchResults     *int `json:"searchResults,omitempty" minimum:"1"`
	SearchResponseKiB *int `json:"searchResponseKiB,omitempty" minimum:"1"`
	SnippetBytes      *int `json:"snippetBytes,omitempty" minimum:"1"`
	ContentPageKiB    *int `json:"contentPageKiB,omitempty" minimum:"1"`
	ListItems         *int `json:"listItems,omitempty" minimum:"1"`
	QueryChars        *int `json:"queryChars,omitempty" minimum:"1"`
}

func (p TextLimitsPatch) apply(l TextLimits) TextLimits {
	if p.ContentKiB != nil {
		l.ContentKiB = *p.ContentKiB
	}
	if p.TitleChars != nil {
		l.TitleChars = *p.TitleChars
	}
	if p.References != nil {
		l.References = *p.References
	}
	if p.SourceNameChars != nil {
		l.SourceNameChars = *p.SourceNameChars
	}
	if p.SourceValueChars != nil {
		l.SourceValueChars = *p.SourceValueChars
	}
	if p.RequestKiB != nil {
		l.RequestKiB = *p.RequestKiB
	}
	if p.SearchResults != nil {
		l.SearchResults = *p.SearchResults
	}
	if p.SearchResponseKiB != nil {
		l.SearchResponseKiB = *p.SearchResponseKiB
	}
	if p.SnippetBytes != nil {
		l.SnippetBytes = *p.SnippetBytes
	}
	if p.ContentPageKiB != nil {
		l.ContentPageKiB = *p.ContentPageKiB
	}
	if p.ListItems != nil {
		l.ListItems = *p.ListItems
	}
	if p.QueryChars != nil {
		l.QueryChars = *p.QueryChars
	}
	return l
}

type LanguagesPatch struct {
	Exchange      *string   `json:"exchange,omitempty"`
	Documentation *string   `json:"documentation,omitempty"`
	Additional    *[]string `json:"additional,omitempty"`
}

func (p LanguagesPatch) apply(l corpus.Languages) corpus.Languages {
	l = l.Clone()
	if p.Exchange != nil {
		l.Exchange = *p.Exchange
	}
	if p.Documentation != nil {
		l.Documentation = *p.Documentation
	}
	if p.Additional != nil {
		l.Additional = slices.Clone(*p.Additional)
	}
	return l
}
