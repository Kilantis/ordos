package ordoscli

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestShowFlag_Spaces(t *testing.T) {
	// Continuation hints quote values containing spaces.
	cases := []struct{ value, want string }{
		{value: "build", want: "--workflow build"},
		{value: "a build", want: `--workflow 'a build'`},
		{value: "$(command)", want: `--workflow '$(command)'`},
		{value: "a'b", want: `--workflow 'a'"'"'b'`},
		{value: "`command`", want: "--workflow '`command`'"},
	}
	for _, c := range cases {
		if got := showFlag("workflow", c.value); got != c.want {
			t.Errorf("want %s, got %s", c.want, got)
		}
	}
}

func TestCut_PreservesUTF8(t *testing.T) {
	text := strings.Repeat("a", 63) + "éx"
	got := cut(text)
	if !utf8.ValidString(got) || got != strings.Repeat("a", 63)+"…" {
		t.Errorf("cut = %q, want complete UTF-8 followed by ellipsis", got)
	}
}

func TestWriteFieldsEscapesControlCharacters(t *testing.T) {
	var out bytes.Buffer
	if err := writeFields(&out, []field{{"id", "x\x1b[2J\rother\tfield"}}); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(out.String(), "\x1b\r") || !strings.Contains(out.String(), `\x1b[2J\rother\tfield`) {
		t.Fatal(out.String())
	}
}

func TestContinuationQuotesCursor(t *testing.T) {
	var out bytes.Buffer
	if err := writeNext(&out, "", "a;b"); err != nil || !strings.Contains(out.String(), "--cursor 'a;b'") {
		t.Fatalf("%q %v", out.String(), err)
	}
}
