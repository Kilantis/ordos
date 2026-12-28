package index

import (
	"errors"
	"math"
	"testing"

	"code.kilantis.com/ordos/internal/corpus"
)

func TestSearchTerms(t *testing.T) {
	got, err := searchTerms(`title:plan OR "delete"* -draft`)
	if err != nil || got != `"title" AND "plan" AND "OR" AND "delete" AND "draft"` {
		t.Fatalf("query: %s, %v", got, err)
	}
	if _, err := searchTerms("---\u0301"); !errors.Is(err, corpus.ErrInvalid) {
		t.Fatalf("query without a word: %v", err)
	}
}

func TestFusionFavorsAgreement(t *testing.T) {
	got := fuse([][]Match{{{Entry: "a"}, {Entry: "b"}}, {{Entry: "b"}, {Entry: "c"}}})
	if len(got) != 3 || got[0].Entry != "b" || got[1].Entry != "a" || got[2].Entry != "c" {
		t.Fatalf("shared match must outrank single-source matches: %+v", got)
	}
	if math.Abs(got[1].Score-1.0/61) > 1e-12 || math.Abs(got[2].Score-1.0/62) > 1e-12 {
		t.Fatalf("single-source match received an invented rank: %+v", got)
	}
}

func TestExcerptEndsOnACharacter(t *testing.T) {
	got := excerpt(4, "Section", []byte("né")[:2])
	if got.Text != "n" || got.Start != 4 || got.End != 5 {
		t.Fatalf("truncated excerpt: %+v", got)
	}
}

func TestFilterSQLBudget(t *testing.T) {
	valid := corpus.Selector{Scope: corpus.Scope{Kind: "project"}}
	tooMany := make(corpus.Filter, 257)
	for i := range tooMany {
		tooMany[i] = valid
	}
	if _, _, err := Selection(tooMany); !errors.Is(err, corpus.ErrInvalid) {
		t.Fatalf("selector bound: %v", err)
	}
	valid.Keys = make([]string, 4097)
	for i := range valid.Keys {
		valid.Keys[i] = "key"
	}
	if _, _, err := Selection(corpus.Filter{valid, valid}); !errors.Is(err, corpus.ErrInvalid) {
		t.Fatalf("total key bound: %v", err)
	}
}
