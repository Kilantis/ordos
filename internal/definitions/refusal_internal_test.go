package definitions

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestRefusalPreview_BoundsLongUnicodeValue(t *testing.T) {
	value := strings.Repeat("a", 199) + strings.Repeat("é", 300)
	got := quote(value)
	if !utf8.ValidString(got) || len(got) > 240 || !strings.Contains(got, "bytes more") || strings.Contains(got, "é") {
		t.Fatalf("invalid diagnostic preview: %q", got)
	}
}
