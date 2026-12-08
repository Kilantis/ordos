package api

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCutForMessage_PreservesUTF8AtTruncation(t *testing.T) {
	value := strings.Repeat("a", 63) + "éclair"
	got := cutForMessage(value)
	if !utf8.ValidString(got) || got != strings.Repeat("a", 63)+"…" {
		t.Fatalf("preview = %q", got)
	}
}
