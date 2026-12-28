//go:build integration

package store_test

import (
	"errors"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/knowledge"
	"code.kilantis.com/ordos/internal/knowledge/store"
)

func open(t *testing.T, path string) *store.Store {
	t.Helper()
	database, err := db.Open(t.Context(), db.Settings{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Error(err)
		}
	})
	name, schema, err := store.Schema("test_")
	if err != nil {
		t.Fatal(err)
	}
	if err = database.Migrate(t.Context(), name, schema); err != nil {
		t.Fatal(err)
	}
	s, err := store.New(database, "test_", corpus.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func identity(key string) knowledge.Identity {
	return knowledge.Identity{Scope: corpus.Scope{Kind: "project"}, Key: key}
}

// publication names the source it copies: a knowledge entry's source name and ID
// are required and unique within a scope, so each key gets its own.
func publication(key, text string) knowledge.Publication {
	return knowledge.Publication{Metadata: knowledge.Metadata{
		Title: "Design", MediaType: "text/markdown", Language: "en",
		Source: knowledge.Source{Name: "ordos-board", ID: key},
	}, Text: text}
}

func create(t *testing.T, s *store.Store, id knowledge.Identity, p knowledge.Publication) knowledge.Entry {
	t.Helper()
	d, err := s.Create(t.Context(), id, p, "job")
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func apply(t *testing.T, s *store.Store, d knowledge.Entry, a knowledge.Action) knowledge.Entry {
	t.Helper()
	r, err := s.Apply(t.Context(), d.ID, d.Revision, a, "operator")
	if err != nil {
		t.Fatal(err)
	}
	if !r.Changed || r.Entry.Revision != d.Revision+1 {
		t.Fatalf("state mutation: %+v", r)
	}
	return r.Entry
}

func search(t *testing.T, s *store.Store, id knowledge.Identity, word string) []knowledge.Match {
	t.Helper()
	r, err := s.Search(t.Context(), knowledge.SearchQuery{
		Filter: corpus.Filter{{Scope: id.Scope}}, Text: word, Limit: 10,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return r.Results
}

func TestLifecycleAndPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "knowledge.db")
	id := identity("plan")
	p := publication("plan", "originalword private text")
	p.Source = knowledge.Source{Name: "ordos-board", ID: "discussion-1", Version: "v1", URL: "https://example.test/1"}
	p.Refs = []corpus.Reference{{Type: "intent", ID: "42"}}
	var final knowledge.Entry
	t.Run("write and close", func(t *testing.T) {
		s := open(t, path)
		create(t, s, identity("kept"), publication("kept", "keptword"))
		hidden := create(t, s, identity("hidden"), publication("hidden", "hiddenword"))
		apply(t, s, hidden, knowledge.Exclude)
		missing := publication("plan", "missing source")
		missing.Source = knowledge.Source{}
		if _, err := s.Create(t.Context(), id, missing, "job"); !errors.Is(err, corpus.ErrInvalid) {
			t.Fatalf("knowledge entry without a source: %v", err)
		}
		d := create(t, s, id, p)
		if d.ID == "" || d.Revision != 1 || d.State != corpus.Active {
			t.Fatalf("create: %+v", d)
		}
		if got, err := s.Lookup(t.Context(), id); err != nil || got.ID != d.ID {
			t.Fatalf("lookup: %+v %v", got, err)
		}
		if _, err := s.Create(t.Context(), id, p, "job"); !errors.Is(err, corpus.ErrExists) {
			t.Fatalf("duplicate: %v", err)
		}
		repeated, err := s.Replace(t.Context(), d.ID, d.Revision, p, "another-job")
		if err != nil || repeated.Changed || repeated.Entry.UpdatedBy != "job" {
			t.Fatalf("no-op: %+v %v", repeated, err)
		}
		if got := search(t, s, id, "originalword"); len(got) != 1 || got[0].Revision != 1 {
			t.Fatalf("search: %+v", got)
		}
		d = apply(t, s, d, knowledge.Exclude)
		if got := search(t, s, id, "originalword"); len(got) != 0 {
			t.Fatalf("excluded match: %+v", got)
		}
		content, err := s.Content(t.Context(), d.ID)
		if err != nil || content.Text != p.Text {
			t.Fatalf("excluded content: %+v %v", content, err)
		}
		p.Text = "replacementword newer text"
		p.Source.Version = "v2"
		r, err := s.Replace(t.Context(), d.ID, d.Revision, p, "job")
		if err != nil || !r.Changed || r.Entry.State != corpus.Excluded {
			t.Fatalf("refresh excluded: %+v %v", r, err)
		}
		d = r.Entry
		if got := search(t, s, id, "replacementword"); len(got) != 0 {
			t.Fatal("refresh included knowledge entry")
		}
		d = apply(t, s, d, knowledge.Include)
		if got := search(t, s, id, "originalword"); len(got) != 0 {
			t.Fatal("old text remains indexed")
		}
		if got := search(t, s, id, "replacementword"); len(got) != 1 {
			t.Fatal("new text missing")
		}
		d = apply(t, s, d, knowledge.Delete)
		content, err = s.Content(t.Context(), d.ID)
		if err != nil || content.Text != "" || content.Title != "" || len(content.Refs) != 0 ||
			content.Source != (knowledge.Source{Name: "ordos-board", ID: "discussion-1"}) {
			t.Fatalf("deleted content: %+v %v", content, err)
		}
		if got := search(t, s, id, "replacementword"); len(got) != 0 {
			t.Fatal("deleted text indexed")
		}
		other := id
		other.Key = "alternate"
		if _, err := s.Create(t.Context(), other, p, "job"); !errors.Is(err, corpus.ErrExists) {
			t.Fatalf("source identity released: %v", err)
		}
		// Deletion reserves the identity. Replace can republish it; Create cannot.
		if _, err := s.Create(t.Context(), id, p, "job"); !errors.Is(err, corpus.ErrExists) {
			t.Fatalf("create over a deleted identity: %v", err)
		}
		oldRevision := d.Revision
		if _, err := s.Replace(t.Context(), d.ID, oldRevision-1, p, "job"); !errors.Is(err, corpus.ErrConflict) {
			t.Fatalf("stale publication: %v", err)
		}
		for _, source := range []knowledge.Source{{Name: p.Source.Name, ID: "other"}, {}} {
			wrong := p
			wrong.Source = source
			if _, err := s.Replace(t.Context(), d.ID, d.Revision, wrong, "job"); !errors.Is(err, corpus.ErrInvalid) {
				t.Fatalf("source changed: %v", err)
			}
		}
		r, err = s.Replace(t.Context(), d.ID, d.Revision, p, "job")
		if err != nil || r.Entry.State != corpus.Active || r.Entry.ID != d.ID {
			t.Fatalf("republish: %+v %v", r, err)
		}
		d = apply(t, s, r.Entry, knowledge.Delete)
		final = d
	})
	s := open(t, path)
	if found := search(t, s, identity("kept"), "keptword"); len(found) != 1 {
		t.Fatal("active knowledge entry missing after reopen")
	}
	if found := search(t, s, identity("hidden"), "hiddenword"); len(found) != 0 {
		t.Fatal("exclusion lost after reopen")
	}
	hidden, err := s.Lookup(t.Context(), identity("hidden"))
	if err != nil || hidden.State != corpus.Excluded {
		t.Fatalf("excluded knowledge entry: %+v %v", hidden, err)
	}
	got, err := s.Get(t.Context(), final.ID)
	if err != nil || !reflect.DeepEqual(got, final) {
		t.Fatalf("persisted: %+v %v; want %+v", got, err, final)
	}
	if _, err := s.Create(t.Context(), id, p, "job"); !errors.Is(err, corpus.ErrExists) {
		t.Fatalf("create over a deleted identity after reload: %v", err)
	}
	if got := search(t, s, id, "replacementword"); len(got) != 0 {
		t.Fatal("deleted index restored")
	}
	var history []knowledge.Mutation
	cursor := ""
	for {
		page, err := s.Journal(t.Context(), knowledge.JournalQuery{Entry: final.ID, Limit: 2, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		history = append(history, page.Items...)
		cursor = page.Next
		if cursor == "" {
			break
		}
		if len(history) > 10 {
			t.Fatal("pagination does not advance")
		}
	}
	expected := []knowledge.Action{knowledge.Delete, knowledge.Replace, knowledge.Delete, knowledge.Include, knowledge.Replace, knowledge.Exclude, knowledge.Create}
	if len(history) != len(expected) {
		t.Fatalf("journal: %+v; want %v", history, expected)
	}
	for i, m := range history {
		if m.Action != expected[i] || m.Revision != int64(len(expected)-i) || m.Identity != id || m.At.IsZero() || m.Actor == "" {
			t.Fatalf("journal entry: %+v", m)
		}
	}
}

func TestConcurrentCAS(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "knowledge.db"))
	d := create(t, s, identity("race"), publication("race", "initial"))
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, body := range []string{"one", "two"} {
		go func() {
			<-start
			_, err := s.Replace(t.Context(), d.ID, 1, publication("race", body), "job")
			results <- err
		}()
	}
	close(start)
	winners, conflicts := 0, 0
	for range 2 {
		switch err := <-results; {
		case err == nil:
			winners++
		case errors.Is(err, corpus.ErrConflict):
			conflicts++
		default:
			t.Fatal(err)
		}
	}
	if winners != 1 || conflicts != 1 {
		t.Fatalf("winners=%d conflicts=%d", winners, conflicts)
	}
	if _, err := s.Apply(t.Context(), d.ID, 1, knowledge.Delete, "operator"); !errors.Is(err, corpus.ErrConflict) {
		t.Fatalf("stale delete: %v", err)
	}
	current, err := s.Get(t.Context(), d.ID)
	if err != nil || current.Revision != 2 {
		t.Fatalf("revision: %+v %v", current, err)
	}
}

func TestFilteringPaginationAndLimits(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "knowledge.db"))
	project := identity("project")
	other := identity("unrelated")
	other.Scope = corpus.Scope{Kind: "element", Type: "intent", ID: "43"}
	allowed := identity("allowed")
	allowed.Scope = corpus.Scope{Kind: "element", Type: "intent", ID: "42"}
	another := allowed
	another.Key = "second"
	for _, id := range []knowledge.Identity{project, other, allowed, another} {
		p := publication(id.Key, "needle français français")
		if id.Scope != allowed.Scope {
			p.Title = "needle"
			p.Text = "needle"
		}
		create(t, s, id, p)
	}
	filter := corpus.Filter{{Scope: allowed.Scope, Keys: []string{allowed.Key}}}
	for range 3 {
		found, err := s.Search(t.Context(), knowledge.SearchQuery{Filter: filter, Text: "needle", Limit: 1}, nil)
		if matches := found.Results; err != nil || len(matches) != 1 || matches[0].Identity != allowed {
			t.Fatalf("filter before top-k: %+v %v", found, err)
		}
	}
	found, err := s.Search(t.Context(), knowledge.SearchQuery{Text: "needle", Limit: 1}, nil)
	if err != nil || len(found.Results) != 0 {
		t.Fatalf("empty grant: %+v %v", found, err)
	}
	filter[0].Keys = []string{}
	page, err := s.List(t.Context(), knowledge.ListQuery{Filter: filter, Limit: 1})
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("empty keys: %+v %v", page, err)
	}
	filter[0].Keys = nil
	page, err = s.List(t.Context(), knowledge.ListQuery{Filter: filter, Limit: 1})
	if err != nil || len(page.Items) != 1 || page.Items[0].Identity != allowed || page.Next == "" {
		t.Fatalf("first page: %+v %v", page, err)
	}
	page, err = s.List(t.Context(), knowledge.ListQuery{Filter: filter, Limit: 1, Cursor: page.Next})
	if err != nil || len(page.Items) != 1 || page.Items[0].Identity != another || page.Next != "" {
		t.Fatalf("second page: %+v %v", page, err)
	}
	limits := corpus.DefaultLimits()
	limits.SnippetBytes = 13
	limits.QueryChars = 6
	if err := s.SetLimits(limits); err != nil {
		t.Fatal(err)
	}
	found, err = s.Search(t.Context(), knowledge.SearchQuery{Filter: filter, Text: "needle", Limit: 1}, nil)
	if matches := found.Results; err != nil || len(matches) != 1 || len(matches[0].Excerpts[0].Text) > 13 || !utf8.ValidString(matches[0].Excerpts[0].Text) {
		t.Fatalf("snippet: %+v %v", found, err)
	}
	reader := knowledge.NewService(s, knowledge.Access{Read: filter}, nil)
	if _, err := reader.Search(t.Context(), knowledge.SearchQuery{Text: "needle extra", Mode: knowledge.TextSearch, Limit: 1}); !errors.Is(err, corpus.ErrInvalid) {
		t.Fatalf("query limit: %v", err)
	}
	limits.QueryChars = 0
	if err := s.SetLimits(limits); !errors.Is(err, corpus.ErrInvalid) {
		t.Fatalf("invalid limits: %v", err)
	}
	if _, err := s.Search(t.Context(), knowledge.SearchQuery{Filter: filter, Text: "needle", Limit: 1}, nil); err != nil {
		t.Fatalf("invalid limits replaced snapshot: %v", err)
	}

	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			for range 10 {
				if err := s.SetLimits(corpus.DefaultLimits()); err != nil {
					t.Error(err)
				}
				if _, err := s.Search(t.Context(), knowledge.SearchQuery{Filter: filter, Text: "needle", Limit: 1}, nil); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
}

// A deleted knowledge entry keeps the external identity it copied, so the same
// material is not republished under a second key while it is gone.
func TestDeletionAndStateNoOp(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "knowledge.db"))
	if _, err := s.Get(t.Context(), "missing"); !errors.Is(err, corpus.ErrNotFound) {
		t.Fatalf("missing knowledge entry: %v", err)
	}
	p := publication("memory", "secretword")
	d := create(t, s, identity("memory"), p)
	d = apply(t, s, d, knowledge.Exclude)
	r, err := s.Apply(t.Context(), d.ID, d.Revision, knowledge.Exclude, "operator")
	if err != nil || r.Changed || r.Entry.Revision != d.Revision {
		t.Fatalf("repeated exclude: %+v %v", r, err)
	}
	d = apply(t, s, d, knowledge.Delete)
	content, err := s.Content(t.Context(), d.ID)
	if err != nil || content.Text != "" || content.Source != (knowledge.Source{Name: "ordos-board", ID: "memory"}) {
		t.Fatalf("deletion: %+v %v", content, err)
	}
	if _, err := s.Apply(t.Context(), d.ID, d.Revision, knowledge.Include, "operator"); !errors.Is(err, corpus.ErrDeleted) {
		t.Fatalf("include deleted: %v", err)
	}
	journal, err := s.Journal(t.Context(), knowledge.JournalQuery{Entry: d.ID, Limit: 10})
	if err != nil || len(journal.Items) != 3 {
		t.Fatalf("no-op journal: %+v %v", journal, err)
	}
}

func TestSearchNaturalLanguage(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "knowledge.db"))
	id := identity("search")
	d := create(t, s, id, publication("search", "nai\u0308ve title plan OR delete draft"))
	for _, query := range []string{"nai\u0308ve", "nai\u0308ve — \u0301", `title:plan OR "delete"* -draft`} {
		matches := search(t, s, id, query)
		if len(matches) != 1 || matches[0].ID != d.ID {
			t.Errorf("query %q: %+v", query, matches)
		}
	}
}

func TestListFiltersIndexStateInTheKnowledgeSnapshot(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "knowledge.db"))
	p := publication("search", "a rule")
	p.Source = knowledge.Source{Name: "discussion", ID: "one"}
	d := create(t, s, identity("index-list"), p)
	create(t, s, identity("other-list"), publication("other-list", "other source"))
	query := knowledge.ListQuery{Filter: corpus.Filter{{Scope: d.Scope}}, Sources: []string{"discussion"}, Languages: []string{"en"}, IndexState: "pending", Limit: 1}
	page, err := s.List(t.Context(), query)
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != d.ID || page.Items[0].Index.State != "pending" {
		t.Fatalf("filtered list: %+v %v", page, err)
	}
	d = apply(t, s, d, knowledge.Exclude)
	query.States = []corpus.State{corpus.Excluded}
	page, err = s.List(t.Context(), query)
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("excluded knowledge entry still looked pending: %+v %v", page, err)
	}
	query.IndexState = "excluded"
	page, err = s.List(t.Context(), query)
	if err != nil || len(page.Items) != 1 || page.Items[0].Revision != d.Revision || page.Items[0].Index.State != "excluded" {
		t.Fatalf("excluded index state: %+v %v", page, err)
	}
}
