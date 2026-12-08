package store

import "testing"

func TestPrefix_Validation(t *testing.T) {
	for _, prefix := range []string{"x; DROP TABLE logs;--", "a.b", "two words", "'quoted'", "a-b", "1a", "UPPER_", "é"} {
		if _, _, err := Schema(prefix); err == nil {
			t.Errorf("Schema accepted %q", prefix)
		}
		if _, err := New(nil, prefix); err == nil {
			t.Errorf("New accepted %q", prefix)
		}
	}
	for _, prefix := range []string{"", "ordos_", "_tenant2_"} {
		if _, _, err := Schema(prefix); err != nil {
			t.Errorf("Schema rejected %q: %v", prefix, err)
		}
	}
}
