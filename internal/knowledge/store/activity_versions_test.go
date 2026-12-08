//go:build integration

package store_test

import (
	"errors"
	"path/filepath"
	"testing"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/knowledge"
)

func TestActivityVersions(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "history.db"))
	writer := s.WithActor("run-a", "job-a")
	original := publication("doc", "first")
	original.Title, original.Language = "Original", "fr"
	first, err := writer.Create(t.Context(), identity("doc"), original, "job-a")
	if err != nil {
		t.Fatal(err)
	}
	next := publication("doc", "second")
	next.Title, next.Language = "Updated", "en"
	second, err := writer.Replace(t.Context(), first.ID, first.Revision, next, "job-a")
	if err != nil {
		t.Fatal(err)
	}
	before, err := s.ActivityVersion(t.Context(), "run-a", first.ID, first.Revision)
	if err != nil || before.Text != "first" || before.Title != "Original" || before.Language != "fr" || before.Key != "doc" {
		t.Fatalf("retained version: %+v %v", before, err)
	}
	current, err := s.ActivityVersion(t.Context(), "run-a", first.ID, second.Entry.Revision)
	if err != nil || current.Text != "second" || current.Language != "en" {
		t.Fatalf("current version: %+v %v", current, err)
	}
	if _, err = s.ActivityVersion(t.Context(), "run-b", first.ID, first.Revision); !errors.Is(err, corpus.ErrNotFound) {
		t.Fatalf("other run: %v", err)
	}
	third, err := s.Replace(t.Context(), first.ID, second.Entry.Revision, publication("doc", "third"), "operator")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.ActivityVersion(t.Context(), "run-a", first.ID, third.Entry.Revision); !errors.Is(err, corpus.ErrNotFound) {
		t.Fatalf("unobserved current revision: %v", err)
	}
	if _, err = s.Apply(t.Context(), first.ID, third.Entry.Revision, knowledge.Delete, "operator"); err != nil {
		t.Fatal(err)
	}
	before, err = s.ActivityVersion(t.Context(), "run-a", first.ID, first.Revision)
	if err != nil || before.Text != "first" || before.Language != "fr" {
		t.Fatalf("history after delete: %+v %v", before, err)
	}
	if err = s.ForgetActivity(t.Context(), "run-a"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ActivityVersion(t.Context(), "run-a", first.ID, first.Revision); !errors.Is(err, corpus.ErrNotFound) {
		t.Fatalf("forgotten run: %v", err)
	}
}

// A replacement and cleanup may run between reading a page and recording its citation.
func TestAccessRejectsCollectedRevision(t *testing.T) {
	for _, operation := range []string{"read", "search", "list", "metadata"} {
		t.Run(operation, func(t *testing.T) {
			s := open(t, filepath.Join(t.TempDir(), "history.db"))
			first, err := s.Create(t.Context(), identity("doc"), publication("doc", "first"), "operator")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.Replace(t.Context(), first.ID, first.Revision, publication("doc", "second"), "operator"); err != nil {
				t.Fatal(err)
			}
			if n, err := s.CollectUnusedRevisions(t.Context(), 100); err != nil || n != 1 {
				t.Fatalf("cleanup: %d %v", n, err)
			}
			if operation == "read" {
				err = s.RecordRead(t.Context(), "job", "run", first.ID, first.Revision)
			} else {
				err = s.RecordAccess(t.Context(), "run", "job", operation, []knowledge.Entry{first})
			}
			if !errors.Is(err, corpus.ErrConflict) {
				t.Fatalf("record missing revision: %v", err)
			}
			activity, err := s.Activity(t.Context(), knowledge.ActivityQuery{RunID: "run", Limit: 10})
			if err != nil || len(activity.Items) != 0 {
				t.Fatalf("dangling activity: %+v %v", activity, err)
			}
			reads, err := s.ReadReferences(t.Context(), "run", 10, "")
			if err != nil || len(reads.Items) != 0 {
				t.Fatalf("dangling reads: %+v %v", reads, err)
			}
		})
	}
}
