//go:build integration

package store_test

import (
	"errors"
	"path/filepath"
	"testing"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/knowledge"
)

func TestActivityRecordsRevisionReferences(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "activity.db"))
	writer := s.WithActor("run-one", "job-one")
	d, err := writer.Create(t.Context(), identity("plan"), publication("plan", "old text"), "job-one")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = s.RecordRead(t.Context(), "job-reader", "run-two", d.ID, d.Revision); err != nil {
			t.Fatal(err)
		}
	}
	result, err := writer.Replace(t.Context(), d.ID, d.Revision, publication("plan", "new text"), "job-one")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = writer.Replace(t.Context(), d.ID, d.Revision, publication("plan", "stale"), "job-one"); !errors.Is(err, corpus.ErrConflict) {
		t.Fatal(err)
	}
	page, err := s.Activity(t.Context(), knowledge.ActivityQuery{RunID: "run-one", Direction: "write", Limit: 1})
	if err != nil || len(page.Items) != 1 || page.Items[0].Operation != "replace" || page.Next == "" {
		t.Fatalf("writes: %+v %v", page, err)
	}
	if page.Items[0].BeforeRevision != d.Revision || page.Items[0].Revision != result.Entry.Revision {
		t.Fatal(page.Items[0])
	}
	second, err := s.Activity(t.Context(), knowledge.ActivityQuery{RunID: "run-one", Direction: "write", Limit: 1, Cursor: page.Next})
	if err != nil || len(second.Items) != 1 || second.Items[0].Operation != "create" || second.Next != "" {
		t.Fatalf("next: %+v %v", second, err)
	}
	reads, err := s.Activity(t.Context(), knowledge.ActivityQuery{RunID: "run-two", Direction: "read", Limit: 10})
	if err != nil || len(reads.Items) != 1 || reads.Items[0].Revision != d.Revision {
		t.Fatalf("reads: %+v %v", reads, err)
	}
	hidden, err := s.Activity(t.Context(), knowledge.ActivityQuery{RunID: "run-one", JobID: "job-reader", Limit: 10})
	if err != nil || len(hidden.Items) != 0 {
		t.Fatalf("job filter: %+v %v", hidden, err)
	}
	missing, err := s.Activity(t.Context(), knowledge.ActivityQuery{RunID: "run-one", Text: "missing", Limit: 10})
	if err != nil || len(missing.Items) != 0 {
		t.Fatalf("text filter: %+v %v", missing, err)
	}
	for _, test := range []struct {
		name  string
		query knowledge.ActivityQuery
		count int
	}{
		{"selected jobs", knowledge.ActivityQuery{JobIDs: []string{"job-one", "another"}}, 2},
		{"no matching jobs", knowledge.ActivityQuery{JobIDs: []string{}}, 0},
		{"exact entry", knowledge.ActivityQuery{EntryID: d.ID, Key: "plan"}, 2},
		{"different entry", knowledge.ActivityQuery{EntryID: "missing", Key: "plan"}, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			test.query.RunID, test.query.Limit = "run-one", 10
			result, err := s.Activity(t.Context(), test.query)
			if err != nil || len(result.Items) != test.count {
				t.Fatalf("activity: %+v %v", result, err)
			}
		})
	}
	if _, err = s.ReadContent(t.Context(), d.ID, d.Revision, 0, 100, true); !errors.Is(err, corpus.ErrConflict) {
		t.Fatalf("old content must remain unavailable: %v", err)
	}
	operator := knowledge.NewService(s, knowledge.Access{Operator: &knowledge.OperatorRights{List: true}}, nil)
	if _, err = operator.Activity(t.Context(), knowledge.ActivityQuery{RunID: "run-one", Limit: 10}); !errors.Is(err, corpus.ErrForbidden) {
		t.Fatalf("activity needs read permission: %v", err)
	}
}

func TestActivityCoalescesListResultsByJobAndRevision(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "activity.db"))
	d, err := s.Create(t.Context(), identity("plan"), publication("plan", "text"), "operator")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.RecordAccess(t.Context(), "run", "job", "list", []knowledge.Entry{d}); err != nil {
			t.Fatal(err)
		}
	}
	page, err := s.Activity(t.Context(), knowledge.ActivityQuery{RunID: "run", JobID: "job", Limit: 10})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("repeated list: %+v %v", page, err)
	}
	if err := s.RecordAccess(t.Context(), "run", "other-job", "list", []knowledge.Entry{d}); err != nil {
		t.Fatal(err)
	}
	page, err = s.Activity(t.Context(), knowledge.ActivityQuery{RunID: "run", Limit: 10})
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("separate jobs: %+v %v", page, err)
	}
}

func TestActivityWorkflowScope(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "workflow.db"))
	writer := s.WithActor("run", "job")
	for _, scope := range []corpus.Scope{{Kind: corpus.ProjectScope}, {Kind: corpus.RunScope, ID: "run"}, {Kind: corpus.WorkflowScope, ID: "Workflow_A"}, {Kind: corpus.WorkflowScope, ID: "other"}} {
		id := identity("notes")
		id.Scope = scope
		if _, err := writer.Create(t.Context(), id, publication("notes", "text"), "job"); err != nil {
			t.Fatal(err)
		}
	}
	query := knowledge.ActivityQuery{RunID: "run", Scope: corpus.WorkflowScope, Limit: 1}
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
