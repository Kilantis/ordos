package disk

import (
	"errors"
	"io/fs"
	"testing"
)

// Sanitized index errors must retain cause matching without exposing their
// original message. Backend failure tests separately check path redaction.
func TestHiddenRefusal_PreservesCauseMatching(t *testing.T) {
	err := hiddenRefusal{message: "cannot read key index", cause: fs.ErrNotExist}
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("errors.Is(%q, fs.ErrNotExist) = false", err)
	}
	if errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("errors.Is(%q, errors.ErrUnsupported) = true", err)
	}
}
