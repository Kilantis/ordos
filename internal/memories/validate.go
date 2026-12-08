package memories

import (
	"code.kilantis.com/ordos/internal/corpus"
)

func (i Identity) Validate() error {
	if err := i.Scope.Validate(); err != nil {
		return err
	}
	if !corpus.ValidKey(i.Key) {
		return &corpus.ValidationError{Field: "key", Problem: "must be a valid memory key"}
	}
	return nil
}

// ValidatePublication returns normalized metadata without changing its input.
func ValidatePublication(p Publication, l corpus.Limits) (Publication, error) {
	language, err := corpus.ValidateText(p.Title, p.MediaType, p.Language, p.Text, p.Refs, l)
	if err != nil {
		return p, err
	}
	p.Language = language
	return p, nil
}
