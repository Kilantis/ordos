//go:build integration

package store_test

import (
	"errors"
	"path/filepath"
	"testing"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/memories"
)

func TestActivityVersions(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "history.db"))
	writer := s.WithActor("run-a", "job-a")
	original := publication("first")
	original.Title, original.Language = "Original", "fr"
	first, err := writer.Create(t.Context(), identity("doc"), original, "job-a")
	if err != nil {
		t.Fatal(err)
	}
	next := publication("second")
	next.Title, next.Language = "Updated", "en"
	second, err := writer.Replace(t.Context(), first.ID, first.Revision, next, "job-a")
	if err != nil {
		t.Fatal(err)
	}
	before, err := s.ActivityVersion(t.Context(), "run-a", first.ID, first.Revision)
	if err != nil || before.Text != "first" || before.Title != "Original" || before.Language != "fr" || before.Key != "doc" {
		t.Fatalf("retained version: %+v %v", before, err)
	}
	current, err := s.ActivityVersion(t.Context(), "run-a", first.ID, second.Memory.Revision)
	if err != nil || current.Text != "second" || current.Language != "en" {
		t.Fatalf("current version: %+v %v", current, err)
	}
	if _, err = s.ActivityVersion(t.Context(), "run-b", first.ID, first.Revision); !errors.Is(err, corpus.ErrNotFound) {
		t.Fatalf("other run: %v", err)
	}
	third, err := s.Replace(t.Context(), first.ID, second.Memory.Revision, publication("third"), "operator")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.ActivityVersion(t.Context(), "run-a", first.ID, third.Memory.Revision); !errors.Is(err, corpus.ErrNotFound) {
		t.Fatalf("unobserved current revision: %v", err)
	}
	if _, err = s.Apply(t.Context(), first.ID, third.Memory.Revision, memories.Delete, "operator"); err != nil {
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

func TestActivityWorkflowScope(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "workflow.db"))
	writer := s.WithActor("run", "job")
	for _, scope := range []corpus.Scope{{Kind: corpus.ProjectScope}, {Kind: corpus.RunScope, ID: "run"}, {Kind: corpus.WorkflowScope, ID: "Workflow_A"}, {Kind: corpus.WorkflowScope, ID: "other"}} {
		id := identity("notes")
		id.Scope = scope
		if _, err := writer.Create(t.Context(), id, publication("text"), "job"); err != nil {
			t.Fatal(err)
		}
	}
	query := memories.ActivityQuery{RunID: "run", Scope: corpus.WorkflowScope, Limit: 1}
	seen := map[string]bool{}
	for {
		page, err := s.Activity(t.Context(), query)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range page.Items {
			if item.Scope.Kind != corpus.WorkflowScope || seen[item.Scope.ID] {
				t.Fatalf("unexpected activity: %+v", item)
			}
			seen[item.Scope.ID] = true
		}
		if page.Next == "" {
			break
		}
		query.Cursor = page.Next
	}
	if len(seen) != 2 || !seen["Workflow_A"] || !seen["other"] {
		t.Fatalf("workflow activity: %v", seen)
	}
	query.RunID, query.Cursor = "another-run", ""
	page, err := s.Activity(t.Context(), query)
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("cross-run activity: %+v %v", page, err)
	}
}

// A replacement and cleanup may run between reading a page and recording its citation.
func TestAccessRejectsCollectedRevision(t *testing.T) {
	for _, operation := range []string{"read", "search", "list", "metadata"} {
		t.Run(operation, func(t *testing.T) {
			s := open(t, filepath.Join(t.TempDir(), "history.db"))
			first, err := s.Create(t.Context(), identity("doc"), publication("first"), "operator")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.Replace(t.Context(), first.ID, first.Revision, publication("second"), "operator"); err != nil {
				t.Fatal(err)
			}
			if n, err := s.CollectUnusedRevisions(t.Context(), 100); err != nil || n != 1 {
				t.Fatalf("cleanup: %d %v", n, err)
			}
			if operation == "read" {
				err = s.RecordRead(t.Context(), "job", "run", first.ID, first.Revision)
			} else {
				err = s.RecordAccess(t.Context(), "run", "job", operation, []memories.Memory{first})
			}
			if !errors.Is(err, corpus.ErrConflict) {
				t.Fatalf("record missing revision: %v", err)
			}
			activity, err := s.Activity(t.Context(), memories.ActivityQuery{RunID: "run", Limit: 10})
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
