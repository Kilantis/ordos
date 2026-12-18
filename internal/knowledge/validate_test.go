package knowledge

import (
	"errors"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/corpus"
)

func TestValidation(t *testing.T) {
	for _, scope := range []corpus.Scope{{Kind: "project"}, {Kind: "element", Type: "intent", ID: "42"}, {Kind: "element", Type: "a--", ID: "-b"}} {
		parsed, err := corpus.ParseScope(scope.String())
		if err != nil || parsed != scope {
			t.Fatalf("scope %v: got %v, %v", scope, parsed, err)
		}
	}
	for _, scope := range []corpus.Scope{{Kind: "project", ID: "42"}, {Kind: "element", Type: "intent", ID: "../42"}, {Kind: "run", ID: "abc123"}, {Kind: "workflow", ID: "build"}, {Kind: "other"}} {
		if !errors.Is(scope.Validate(), corpus.ErrInvalid) {
			t.Errorf("accepted scope: %+v", scope)
		}
	}
	for _, stored := range []string{"run/abc123", "workflow/build"} {
		if _, err := corpus.ParseScope(stored); !errors.Is(err, corpus.ErrInvalid) {
			t.Errorf("parsed former scope %q", stored)
		}
	}
	limits := corpus.DefaultLimits()
	p := Publication{Metadata: Metadata{Title: "éé", MediaType: "text/markdown", Language: "FR-fr", Source: Source{Name: "ordos-board", ID: "42"}}, Text: "texte"}
	got, err := ValidatePublication(p, limits)
	if err != nil || got.Language != "fr-FR" || p.Language != "FR-fr" {
		t.Fatalf("normalization: %+v, %v", got, err)
	}
	limits.TitleChars = 1
	if _, err := ValidatePublication(p, limits); !errors.Is(err, corpus.ErrInvalid) {
		t.Fatalf("title bound: %v", err)
	}
	p.Title = ""
	for _, body := range []string{"", string([]byte{0xff}), strings.Repeat("x", limits.ContentBytes+1)} {
		p.Text = body
		if _, err := ValidatePublication(p, limits); !errors.Is(err, corpus.ErrInvalid) {
			t.Errorf("accepted invalid body, %d bytes", len(body))
		}
	}
}

func TestValidationErrorIdentifiesField(t *testing.T) {
	err := corpus.TextLimit("title", "private knowledge entry title", 2)
	var field *corpus.ValidationError
	if !errors.Is(err, corpus.ErrInvalid) || !errors.As(err, &field) || field.Field != "title" {
		t.Fatalf("validation error: %v", err)
	}
	if strings.Contains(err.Error(), "private") {
		t.Fatalf("error retains submitted content: %v", err)
	}
}
