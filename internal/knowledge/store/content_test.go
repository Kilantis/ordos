//go:build integration

package store_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/knowledge"
)

func TestContentPagesAndReadReferences(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "knowledge.db"))
	d := create(t, s, identity("notes"), publication("notes", "ab🌍éfin"))
	service := knowledge.NewService(s, knowledge.Access{
		Job: "attempt", RunID: "run", Read: corpus.Filter{{Scope: d.Scope}},
	}, nil)
	var body strings.Builder
	var offset int64
	for {
		page, err := service.ReadContent(t.Context(), d.ID, d.Revision, offset, 4)
		if err != nil {
			t.Fatal(err)
		}
		body.WriteString(page.Content)
		if page.NextOffset == nil {
			break
		}
		if *page.NextOffset <= offset {
			t.Fatal("page did not advance")
		}
		offset = *page.NextOffset
	}
	if body.String() != "ab🌍éfin" {
		t.Fatalf("content: %q", body.String())
	}
	refs, err := s.ReadReferences(t.Context(), "run", 10, "")
	if err != nil || len(refs.Items) != 1 || refs.Items[0].Revision != d.Revision || refs.Items[0].Key != d.Key {
		t.Fatalf("deduplicated references: %+v, %v", refs, err)
	}
	other, err := s.ReadReferences(t.Context(), "other", 10, "")
	if err != nil || len(other.Items) != 0 {
		t.Fatalf("other run references: %+v, %v", other, err)
	}
	if _, err = service.ReadContent(t.Context(), d.ID, d.Revision, 3, 4); !errors.Is(err, corpus.ErrInvalid) {
		t.Fatalf("UTF-8 continuation offset: %v", err)
	}
	if _, err = s.Replace(t.Context(), d.ID, d.Revision, publication("notes", "replacement"), "operator"); err != nil {
		t.Fatal(err)
	}
	if _, err = service.ReadContent(t.Context(), d.ID, d.Revision, offset, 4); !errors.Is(err, corpus.ErrConflict) {
		t.Fatalf("stale revision: %v", err)
	}
}

func TestRequestGuardAndLimits(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "knowledge.db"))
	d := create(t, s, identity("notes"), publication("notes", "original"))
	closed := errors.New("attempt closed")
	request, err := s.ForRequest(corpus.DefaultLimits(), func(ctx context.Context, tx *sql.Tx) error {
		// An independent write in this transaction must be rolled back too.
		_, err := tx.ExecContext(ctx, "UPDATE test_entries SET title='changed' WHERE id=?", d.ID)
		if err != nil {
			return err
		}
		return closed
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = request.Replace(t.Context(), d.ID, d.Revision, publication("notes", "new"), "job"); !errors.Is(err, closed) {
		t.Fatalf("closed attempt: %v", err)
	}
	got, err := s.Content(t.Context(), d.ID)
	if err != nil || got.Title != d.Title || got.Text != "original" || got.Revision != d.Revision {
		t.Fatalf("guard rollback: %+v, %v", got, err)
	}
	limits := corpus.DefaultLimits()
	limits.ContentBytes = 4
	request, err = s.ForRequest(limits, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SetLimits(corpus.DefaultLimits()); err != nil {
		t.Fatal(err)
	}
	if _, err = request.Replace(t.Context(), d.ID, d.Revision, publication("notes", "longer"), "job"); !errors.Is(err, corpus.ErrInvalid) {
		t.Fatalf("request must retain its limits: %v", err)
	}
}

func TestWriteOnlyKnowledgeService(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "knowledge.db"))
	id := identity("notes")
	service := knowledge.NewService(s, knowledge.Access{
		Actor: "job", Job: "attempt", RunID: "run", Languages: corpus.DefaultLanguages(),
		Write: corpus.Filter{{Scope: id.Scope}},
	}, nil)
	p := publication("notes", "private body")
	p.Title = "private title"
	written, err := service.Create(t.Context(), id, p)
	if err != nil {
		t.Fatal(err)
	}
	stat, err := service.Stat(t.Context(), written.ID)
	if err != nil || stat.Revision != written.Revision {
		t.Fatalf("write-only stat: %+v, %v", stat, err)
	}
	for _, value := range []any{stat, written} {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		for _, field := range []string{"title", "content", "source", "refs"} {
			if strings.Contains(string(data), `"`+field+`"`) {
				t.Fatalf("write-only response exposes %s: %s", field, data)
			}
		}
	}
	if _, err = service.Get(t.Context(), written.ID); !errors.Is(err, corpus.ErrForbidden) {
		t.Fatalf("write-only read: %v", err)
	}
	if _, err = service.ReadContent(t.Context(), written.ID, 0, 0, 16); !errors.Is(err, corpus.ErrForbidden) {
		t.Fatalf("write-only content: %v", err)
	}
	if _, err = service.Apply(t.Context(), written.ID, written.Revision, knowledge.Exclude); !errors.Is(err, corpus.ErrNotFound) {
		t.Fatalf("job exclusion: %v", err)
	}
}

func TestOperatorSearchFiltersAndJobScope(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "knowledge.db"))
	for _, item := range []struct{ key, source, language string }{
		{"english", "tracker", "en"}, {"french", "tracker", "fr"}, {"other", "repository", "fr"},
	} {
		p := publication("notes", "network constraints")
		p.Language = item.language
		p.Source = knowledge.Source{Name: item.source, ID: item.key}
		create(t, s, knowledge.Identity{Scope: corpus.Scope{Kind: corpus.RunScope, ID: "other-run"}, Key: item.key}, p)
	}
	operator := knowledge.NewService(s, knowledge.Access{Operator: &knowledge.OperatorRights{List: true, Read: true}}, nil)
	page, err := operator.List(t.Context(), knowledge.ListQuery{Sources: []string{"tracker"}, Languages: []string{"FR"}, Limit: 1})
	if err != nil || len(page.Items) != 1 || page.Items[0].Key != "french" {
		t.Fatalf("filtered operator list: %+v %v", page, err)
	}
	matches, err := operator.Search(t.Context(), knowledge.SearchQuery{Text: "network", Mode: knowledge.TextSearch, Sources: []string{"tracker"}, Languages: []string{"FR"}, Limit: 1})
	if err != nil || len(matches.Results) != 1 || matches.Results[0].Key != "french" || matches.Results[0].Score <= 0 {
		t.Fatalf("filtered operator search: %+v %v", matches, err)
	}
	job := knowledge.NewService(s, knowledge.Access{Read: corpus.Filter{{Scope: corpus.Scope{Kind: corpus.RunScope, ID: "own-run"}}}}, nil)
	matches, err = job.Search(t.Context(), knowledge.SearchQuery{Text: "network", Mode: knowledge.TextSearch, Limit: 1})
	if err != nil || len(matches.Results) != 0 {
		t.Fatalf("another run's knowledge entry: %+v %v", matches, err)
	}
}

func TestReadOnlyStatKeepsAdministrativeStateWithoutContent(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "knowledge.db"))
	d := create(t, s, identity("notes"), publication("notes", "hidden content"))
	reader := knowledge.NewService(s, knowledge.Access{Read: corpus.Filter{{Scope: d.Scope}}}, nil)
	for _, action := range []knowledge.Action{knowledge.Exclude, knowledge.Delete} {
		d = apply(t, s, d, action)
		stat, err := reader.Stat(t.Context(), d.ID)
		if err != nil || stat.State != d.State || stat.Revision != d.Revision {
			t.Fatalf("minimal stat after %s: %+v %v", action, stat, err)
		}
		if _, err = reader.Get(t.Context(), d.ID); !errors.Is(err, corpus.ErrNotFound) {
			t.Fatalf("metadata after %s: %v", action, err)
		}
		if _, err = reader.ReadContent(t.Context(), d.ID, 0, 0, 64); !errors.Is(err, corpus.ErrNotFound) {
			t.Fatalf("content after %s: %v", action, err)
		}
	}
}
