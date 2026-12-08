package objects_test

import (
	"errors"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/objects"
)

func TestObjectKeysAreNotFilesystemPaths(t *testing.T) {
	for _, key := range []string{"toto", "toto/titi", "../plan.md", "/absolute", "Résumé final.md", `a\b`, "a//b", strings.Repeat("x", 1024)} {
		if got, err := objects.Key(key); err != nil || got != key {
			t.Errorf("Key(%q) = %q, %v", key, got, err)
		}
	}
	for _, key := range []string{"", "a\x00b", "a\nb", "\xff", strings.Repeat("x", 1025)} {
		if _, err := objects.Key(key); !errors.Is(err, objects.ErrInvalid) {
			t.Errorf("Key(%q): %v", key, err)
		}
	}
}
