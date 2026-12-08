package knowledge

import (
	"code.kilantis.com/ordos/internal/corpus"
)

func (i Identity) Validate() error {
	if err := i.Scope.Validate(); err != nil {
		return err
	}
	if !corpus.ValidKey(i.Key) {
		return &corpus.ValidationError{Field: "key", Problem: "must be a valid knowledge entry key"}
	}
	return nil
}

// ValidatePublication returns normalized metadata without changing its input.
// A knowledge entry always names the material it copies: its source name and ID are
// required here, not only when it is first published.
func ValidatePublication(p Publication, l corpus.Limits) (Publication, error) {
	language, err := corpus.ValidateText(p.Title, p.MediaType, p.Language, p.Text, p.Refs, l)
	if err != nil {
		return p, err
	}
	p.Language = language
	if p.Source.Name == "" || p.Source.ID == "" {
		return p, &corpus.ValidationError{Field: "source", Problem: "name and id are required for a knowledge entry"}
	}
	if err := corpus.TextLimit("source.name", p.Source.Name, l.SourceNameChars); err != nil {
		return p, err
	}
	for _, f := range []struct{ name, value string }{
		{"source.id", p.Source.ID}, {"source.url", p.Source.URL}, {"source.version", p.Source.Version},
	} {
		if err := corpus.TextLimit(f.name, f.value, l.SourceValueChars); err != nil {
			return p, err
		}
	}
	return p, nil
}
