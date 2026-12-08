package store

import (
	"errors"
	"testing"

	"code.kilantis.com/ordos/internal/corpus"
)

func TestSearchTerms(t *testing.T) {
	got, err := searchTerms(`title:plan OR "delete"* -draft`, 100)
	if err != nil || got != `"title" AND "plan" AND "OR" AND "delete" AND "draft"` {
		t.Fatalf("query: %s, %v", got, err)
	}
	if _, err := searchTerms("---\u0301", 10); !errors.Is(err, corpus.ErrInvalid) {
		t.Fatalf("empty query: %v", err)
	}
	if _, err := searchTerms(string([]byte{0xff}), 10); !errors.Is(err, corpus.ErrInvalid) {
		t.Fatalf("invalid UTF-8: %v", err)
	}
}

func TestFilterSQLBudget(t *testing.T) {
	valid := corpus.Selector{Scope: corpus.Scope{Kind: "project"}}
	tooMany := make(corpus.Filter, 257)
	for i := range tooMany {
		tooMany[i] = valid
	}
	if _, _, err := selected(tooMany); !errors.Is(err, corpus.ErrInvalid) {
		t.Fatalf("selector bound: %v", err)
	}
	valid.Keys = make([]string, 4097)
	for i := range valid.Keys {
		valid.Keys[i] = "key"
	}
	if _, _, err := selected(corpus.Filter{valid, valid}); !errors.Is(err, corpus.ErrInvalid) {
		t.Fatalf("total key bound: %v", err)
	}
}
