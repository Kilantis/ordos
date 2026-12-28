//go:build integration

package store_test

import (
	"errors"
	"path/filepath"
	"testing"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/memories"
	"code.kilantis.com/ordos/internal/memories/store"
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

func identity(key string) memories.Identity {
	return memories.Identity{Scope: corpus.Scope{Kind: corpus.ProjectScope}, Key: key}
}

func publication(text string) memories.Publication {
	return memories.Publication{Metadata: memories.Metadata{Title: "Notes", MediaType: "text/markdown", Language: "en"}, Text: text}
}

// A memory is written without naming any source: nothing outside ordos
// authored it, so the store has no source columns to fill.
func TestMemoryLifecycle(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "memories.db"))
	first, err := s.Create(t.Context(), identity("notes"), publication("first uniqueword"), "job")
	if err != nil || first.Revision != 1 || first.State != corpus.Active {
		t.Fatalf("create: %+v %v", first, err)
	}
	// Two memories in one scope never collide on anything but their key.
	if _, err := s.Create(t.Context(), identity("other"), publication("first uniqueword"), "job"); err != nil {
		t.Fatalf("identical body in another key: %v", err)
	}
	if _, err := s.Create(t.Context(), identity("notes"), publication("again"), "job"); !errors.Is(err, corpus.ErrExists) {
		t.Fatalf("duplicate key: %v", err)
	}
	found, err := s.Search(t.Context(), memories.SearchQuery{
		Filter: corpus.Filter{{Scope: first.Scope}}, Text: "uniqueword", Limit: 10,
	}, nil)
	if err != nil || len(found.Results) != 2 {
		t.Fatalf("search: %+v %v", found, err)
	}
	replaced, err := s.Replace(t.Context(), first.ID, first.Revision, publication("second uniqueword"), "job")
	if err != nil || !replaced.Changed || replaced.Memory.Revision != 2 {
		t.Fatalf("replace: %+v %v", replaced, err)
	}
	if _, err := s.Replace(t.Context(), first.ID, first.Revision, publication("stale"), "job"); !errors.Is(err, corpus.ErrConflict) {
		t.Fatalf("stale replace: %v", err)
	}
	if current, err := s.Revision(t.Context(), first.ID, 2); err != nil || current.Text != "second uniqueword" {
		t.Fatalf("current revision: %+v %v", current, err)
	}
	retained, err := s.Revision(t.Context(), first.ID, 1)
	if err != nil || retained.Text != "first uniqueword" {
		t.Fatalf("retained revision: %+v %v", retained, err)
	}
}

// Deleting a memory keeps its address and history but nothing of its content:
// there is no source identity to reserve, and no withdrawal to distinguish
// from a deletion.
func TestMemoryDeletionClearsContent(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "memories.db"))
	d, err := s.Create(t.Context(), identity("notes"), publication("secretword"), "job")
	if err != nil {
		t.Fatal(err)
	}
	deleted, err := s.Apply(t.Context(), d.ID, d.Revision, memories.Delete, "operator")
	if err != nil || !deleted.Changed || deleted.Memory.State != corpus.Deleted {
		t.Fatalf("delete: %+v %v", deleted, err)
	}
	content, err := s.Content(t.Context(), d.ID)
	if err != nil || content.Text != "" || content.Title != "" {
		t.Fatalf("deleted content: %+v %v", content, err)
	}
	repeated, err := s.Apply(t.Context(), d.ID, deleted.Memory.Revision, memories.Delete, "operator")
	if err != nil || repeated.Changed {
		t.Fatalf("repeated delete: %+v %v", repeated, err)
	}
	// The same key is published again directly, without reopening anything.
	republished, err := s.Replace(t.Context(), d.ID, deleted.Memory.Revision, publication("new body"), "job")
	if err != nil || republished.Memory.State != corpus.Active {
		t.Fatalf("republish: %+v %v", republished, err)
	}
	journal, err := s.Journal(t.Context(), memories.JournalQuery{Memory: d.ID, Limit: 10})
	if err != nil || len(journal.Items) != 3 {
		t.Fatalf("journal: %+v %v", journal.Items, err)
	}
	for _, m := range journal.Items {
		if m.Memory != d.ID || m.Identity != identity("notes") {
			t.Fatalf("journal entry: %+v", m)
		}
	}
}

// An excluded memory keeps its content for its owner but leaves the search
// index, the same as a knowledge entry.
func TestMemoryExclusion(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "memories.db"))
	d, err := s.Create(t.Context(), identity("notes"), publication("hiddenword"), "job")
	if err != nil {
		t.Fatal(err)
	}
	excluded, err := s.Apply(t.Context(), d.ID, d.Revision, memories.Exclude, "operator")
	if err != nil || excluded.Memory.State != corpus.Excluded {
		t.Fatalf("exclude: %+v %v", excluded, err)
	}
	found, err := s.Search(t.Context(), memories.SearchQuery{
		Filter: corpus.Filter{{Scope: d.Scope}}, Text: "hiddenword", Limit: 10,
	}, nil)
	if err != nil || len(found.Results) != 0 {
		t.Fatalf("excluded match: %+v %v", found, err)
	}
	content, err := s.Content(t.Context(), d.ID)
	if err != nil || content.Text != "hiddenword" {
		t.Fatalf("excluded content: %+v %v", content, err)
	}
	included, err := s.Apply(t.Context(), d.ID, excluded.Memory.Revision, memories.Include, "operator")
	if err != nil || included.Memory.State != corpus.Active {
		t.Fatalf("include: %+v %v", included, err)
	}
}
