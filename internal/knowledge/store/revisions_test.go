//go:build integration

package store_test

import (
	"errors"
	"path/filepath"
	"testing"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/knowledge"
)

func TestReplaceRetainsPreviousRevisionBody(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "knowledge.db"))
	d := create(t, s, identity("doc"), publication("doc", "first"))
	if _, err := s.Replace(t.Context(), d.ID, d.Revision, publication("doc", "second"), "job"); err != nil {
		t.Fatal(err)
	}
	r, err := s.Revision(t.Context(), d.ID, 1)
	if err != nil || r.Text != "first" || r.Title != "Design" {
		t.Fatalf("retained revision 1: %+v %v", r, err)
	}
	if current, err := s.Revision(t.Context(), d.ID, 2); err != nil || current.Text != "second" {
		t.Fatalf("current revision: %+v %v", current, err)
	}
	if _, err := s.Revision(t.Context(), d.ID, 99); !errors.Is(err, corpus.ErrNotFound) {
		t.Fatalf("unknown revision: %v", err)
	}
}

func TestRevisionReadRetention(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "knowledge.db"))
	d := create(t, s, identity("doc"), publication("doc", "v1"))
	if _, err := s.Replace(t.Context(), d.ID, d.Revision, publication("doc", "v2"), "job"); err != nil {
		t.Fatal(err)
	}
	d2, err := s.Get(t.Context(), d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Replace(t.Context(), d2.ID, d2.Revision, publication("doc", "v3"), "job"); err != nil {
		t.Fatal(err)
	}
	// Revisions 1 and 2 are now retained; the current revision is 3. Only
	// revision 1 is cited by a read.
	if err := s.RecordRead(t.Context(), "attempt", "run-1", d.ID, 1); err != nil {
		t.Fatal(err)
	}
	if n, err := s.CollectUnusedRevisions(t.Context(), 100); err != nil || n != 1 {
		t.Fatalf("expected exactly the uncited revision 2 collected: n=%d err=%v", n, err)
	}
	if _, err := s.Revision(t.Context(), d.ID, 1); err != nil {
		t.Fatalf("revision cited by a read must survive: %v", err)
	}
	if _, err := s.Revision(t.Context(), d.ID, 2); !errors.Is(err, corpus.ErrNotFound) {
		t.Fatalf("uncited old revision should have been collected: %v", err)
	}
	if err := s.ForgetReads(t.Context(), "run-1"); err != nil {
		t.Fatal(err)
	}
	// RecordRead cites both document_reads and the run activity log
	// (document_activity — see content.go); forgetting the read citation
	// alone leaves the activity citation, so the revision still survives.
	if n, err := s.CollectUnusedRevisions(t.Context(), 100); err != nil || n != 0 {
		t.Fatalf("revision 1 still cited by activity: n=%d err=%v", n, err)
	}
	if err := s.ForgetActivity(t.Context(), "run-1"); err != nil {
		t.Fatal(err)
	}
	if n, err := s.CollectUnusedRevisions(t.Context(), 100); err != nil || n != 1 {
		t.Fatalf("revision 1 should become collectible once both citations are forgotten: n=%d err=%v", n, err)
	}
	if _, err := s.Revision(t.Context(), d.ID, 1); !errors.Is(err, corpus.ErrNotFound) {
		t.Fatalf("revision 1 should now be gone: %v", err)
	}
}

func TestRevisionWriteRetention(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "knowledge.db"))
	writer := s.WithActor("run-1", "job-1")
	d := create(t, writer, identity("doc"), publication("doc", "v1"))
	if _, err := writer.Replace(t.Context(), d.ID, d.Revision, publication("doc", "v2"), "job-1"); err != nil {
		t.Fatal(err)
	}
	if n, err := s.CollectUnusedRevisions(t.Context(), 100); err != nil || n != 0 {
		t.Fatalf("revision protected only by activity was collected: n=%d err=%v", n, err)
	}
	if _, err := s.Revision(t.Context(), d.ID, 1); err != nil {
		t.Fatalf("revision cited by activity must survive: %v", err)
	}
	if err := s.ForgetActivity(t.Context(), "run-1"); err != nil {
		t.Fatal(err)
	}
	if n, err := s.CollectUnusedRevisions(t.Context(), 100); err != nil || n != 1 {
		t.Fatalf("revision should become collectible once its activity is forgotten: n=%d err=%v", n, err)
	}
	if _, err := s.Revision(t.Context(), d.ID, 1); !errors.Is(err, corpus.ErrNotFound) {
		t.Fatalf("revision should now be gone: %v", err)
	}
}

func TestForgetRunReads(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "knowledge.db"))
	d := create(t, s, identity("doc"), publication("doc", "v1"))
	if _, err := s.Replace(t.Context(), d.ID, d.Revision, publication("doc", "v2"), "job"); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordRead(t.Context(), "attempt-a", "run-a", d.ID, 1); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordRead(t.Context(), "attempt-b", "run-b", d.ID, 1); err != nil {
		t.Fatal(err)
	}
	if err := s.ForgetReads(t.Context(), "run-a"); err != nil {
		t.Fatal(err)
	}
	pageA, err := s.ReadReferences(t.Context(), "run-a", 10, "")
	if err != nil || len(pageA.Items) != 0 {
		t.Fatalf("run-a citations remain: %+v %v", pageA, err)
	}
	pageB, err := s.ReadReferences(t.Context(), "run-b", 10, "")
	if err != nil || len(pageB.Items) != 1 {
		t.Fatalf("forgetting run-a affected run-b's citations: %+v %v", pageB, err)
	}
	// run-b still cites revision 1, so it must survive a sweep.
	if n, err := s.CollectUnusedRevisions(t.Context(), 100); err != nil || n != 0 {
		t.Fatalf("revision collected while run-b still cites it: n=%d err=%v", n, err)
	}
	if _, err := s.Revision(t.Context(), d.ID, 1); err != nil {
		t.Fatalf("revision 1 should survive: %v", err)
	}
	// The knowledge entry itself, its revision and its journal are untouched by ForgetReads.
	got, err := s.Get(t.Context(), d.ID)
	if err != nil || got.Revision != 2 {
		t.Fatalf("forgetting reads affected the knowledge entry: %+v %v", got, err)
	}
}

func TestStateChangesRetainRevision(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "knowledge.db"))
	d := create(t, s, identity("doc"), publication("doc", "original"))
	for _, action := range []knowledge.Action{knowledge.Exclude, knowledge.Include, knowledge.Delete} {
		result, err := s.Apply(t.Context(), d.ID, d.Revision, action, "operator")
		if err != nil {
			t.Fatal(err)
		}
		prior, err := s.Revision(t.Context(), d.ID, d.Revision)
		if err != nil || prior.Text != "original" {
			t.Fatalf("%s lost revision %d: %+v %v", action, d.Revision, prior, err)
		}
		d = result.Entry
	}
}
