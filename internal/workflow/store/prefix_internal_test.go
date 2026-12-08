package store

import (
	"testing"

	"code.kilantis.com/ordos/internal/workflow"
)

func TestPrefix_RejectsUnsafeOrAmbiguousIdentifiers(t *testing.T) {
	for _, prefix := range []string{"x; DROP TABLE runs;--", "two words", "a.b", "a-b", "'quoted'", "1first_", "Upper_", "é_"} {
		if _, _, err := Schema(prefix); err == nil {
			t.Errorf("Schema accepted prefix %q", prefix)
		}
		if _, err := New[string](nil, prefix, workflow.QueuePolicy{}); err == nil {
			t.Errorf("New accepted prefix %q", prefix)
		}
	}
	for _, prefix := range []string{"", "ordos_", "_tenant2_"} {
		if _, _, err := Schema(prefix); err != nil {
			t.Errorf("Schema rejected prefix %q: %v", prefix, err)
		}
	}
}
