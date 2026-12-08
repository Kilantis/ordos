package hooks_test

import (
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/hooks"
	"code.kilantis.com/ordos/internal/workflow"
)

func TestElementOf_NormalizationAndValidation(t *testing.T) {
	// Normalize both parts and reject empty or oversized results without truncation.
	for _, tt := range []struct {
		name string
		text string
		want hooks.Element
	}{
		{"type and ID", "issue/482", hooks.Element{Type: "issue", ID: "482"}},
		{"path ID", "merge/group/project/9", hooks.Element{Type: "merge", ID: "group-project-9"}},
		{"uppercase", "Issue/AB-12", hooks.Element{Type: "issue", ID: "ab-12"}},
		{"accented letter", "problème/1", hooks.Element{Type: "probleme", ID: "1"}},
		{"barred letter", "issue/øre", hooks.Element{Type: "issue", ID: "ore"}},
		{"Greek letter", "issue/Ω", hooks.Element{Type: "issue", ID: "o"}},
	} {
		got, err := hooks.ElementOf(tt.text)
		if err != nil {
			t.Errorf("%s: ElementOf(%q): %v", tt.name, tt.text, err)
			continue
		}
		if got != tt.want {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}
	for _, tt := range []struct {
		name string
		text string
	}{
		{"no separator", "482"},
		{"empty type", "/482"},
		{"empty ID", "issue/"},
		{"empty normalized type", "///482"},
		{"type too long", "aaaaaaaaaaaaaaaaaaaaa/1"},
		{"ID too long", "issue/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
	} {
		if got, err := hooks.ElementOf(tt.text); err == nil {
			t.Errorf("%s: got %v, want an error", tt.name, got)
		}
	}
}

// Every element ElementOf returns passes the check runs apply to a new element,
// including parts that reach their length limit once edge separators are removed.
func FuzzElementOf_ResultPassesRunCheck(f *testing.F) {
	for _, seed := range []string{
		"issue/482",
		"-Issue-/-482-",
		"issue/a--b",
		"issue//482",
		"merge/group/project/9",
		"Problème Ølé/Ω ß",
		"aaaaaaaaaaaaaaaaaaaa---/1",
		"issue/" + strings.Repeat("9", 40) + "!!!",
		"a_b/c.d",
		"type/" + strings.Repeat("x-", 25),
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		element, err := hooks.ElementOf(text)
		if err != nil {
			return
		}
		if err := (workflow.Element{Type: element.Type, ID: element.ID}).Check(); err != nil {
			t.Errorf("ElementOf(%q) = %v, refused by runs: %v", text, element, err)
		}
	})
}
