//go:build integration

package store_test

import (
	"database/sql"
	"errors"
	"io"
	"testing"

	"code.kilantis.com/ordos/internal/objects"
)

func TestStableObjectIdentityAndRetainedRevisions(t *testing.T) {
	s, _ := setup(t)
	worker := s.WithActor("run-a", "job-a")
	address := objects.Address{Namespace: "project", Key: "draft"}
	first := put(t, worker, address.Namespace, address.Key, "first", objects.Condition{})
	if first.ID == "" || first.Revision != 1 {
		t.Fatalf("initial identity: %+v", first)
	}
	labelled, err := worker.SetMetadata(t.Context(), address, map[string]string{"stage": "draft"}, roomy, objects.Condition{})
	if err != nil {
		t.Fatal(err)
	}
	if labelled.ID != first.ID || labelled.Revision != 2 || labelled.ETag != first.ETag {
		t.Fatalf("metadata revision: %+v", labelled)
	}
	second := put(t, worker, address.Namespace, address.Key, "second", objects.Condition{ETag: first.ETag})
	if second.ID != first.ID || second.Revision != 3 {
		t.Fatalf("replacement identity: %+v", second)
	}
	moved, err := worker.Rename(t.Context(), address, objects.Address{Namespace: "project", Key: "final"}, second.ETag)
	if err != nil {
		t.Fatal(err)
	}
	if moved.ID != first.ID || moved.Revision != 4 {
		t.Fatalf("rename identity: %+v", moved)
	}
	current, err := s.GetByID(t.Context(), first.ID)
	if err != nil || current.Key != "final" || current.Namespace != "project" || current.Metadata["stage"] != "draft" {
		t.Fatalf("lookup: %+v %v", current, err)
	}
	for _, want := range []struct {
		revision         int64
		key, text, label string
	}{{1, "draft", "first", ""}, {2, "draft", "first", "draft"}, {3, "draft", "second", "draft"}, {4, "final", "second", "draft"}} {
		body, obj, err := s.OpenActivityVersion(t.Context(), "run-a", first.ID, want.revision, "", objects.Range{Length: -1})
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(body)
		body.Close()
		if err != nil || string(data) != want.text || obj.Key != want.key || obj.Metadata["stage"] != want.label || obj.Revision != want.revision {
			t.Fatalf("revision %d: %+v %q %v", want.revision, obj, data, err)
		}
	}
	if _, err := s.ActivityVersion(t.Context(), "run-b", first.ID, 1); !errors.Is(err, objects.ErrNotFound) {
		t.Fatalf("cross-run: %v", err)
	}
	if _, _, err := s.OpenRevision(t.Context(), first.ID, 1, "wrong", objects.Range{Length: -1}); !errors.Is(err, objects.ErrConflict) {
		t.Fatalf("wrong ETag: %v", err)
	}
	if err := worker.Delete(t.Context(), objects.Address{Namespace: "project", Key: "final"}, objects.Condition{ETag: second.ETag}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetByID(t.Context(), first.ID); !errors.Is(err, objects.ErrNotFound) {
		t.Fatalf("deleted current: %v", err)
	}
	if obj, err := s.Revision(t.Context(), first.ID, 4); err != nil || obj.Metadata["stage"] != "draft" {
		t.Fatalf("deleted revision: %+v %v", obj, err)
	}
	again := put(t, s, "project", "final", "new identity", objects.Condition{})
	if again.ID == first.ID || again.Revision != 1 {
		t.Fatalf("recreation: %+v", again)
	}
	page, err := s.Activity(t.Context(), objects.ActivityFilter{RunID: "run-a", ObjectID: first.ID, Limit: 20})
	if err != nil || len(page.Items) != 5 || page.Items[0].BeforeRevision != 4 || page.Items[0].Revision != 0 {
		t.Fatalf("activity: %+v %v", page, err)
	}
	if removed := collect(t, s); removed != 0 {
		t.Fatalf("collected activity revisions: %d", removed)
	}
	if err := s.ForgetActivity(t.Context(), "run-a"); err != nil {
		t.Fatal(err)
	}
	if removed := collect(t, s); removed != 2 {
		t.Fatalf("unreferenced content blobs: %d", removed)
	}
	if _, err := s.Revision(t.Context(), first.ID, 4); !errors.Is(err, objects.ErrNotFound) {
		t.Fatalf("collected revision: %v", err)
	}
}

func TestSnapshotHasIndependentObjectIdentity(t *testing.T) {
	s, _ := setup(t)
	first := put(t, s, "project", "a", "text", objects.Condition{})
	if err := s.Snapshot(t.Context(), "project", "input/copy"); err != nil {
		t.Fatal(err)
	}
	copied, err := s.Head(t.Context(), objects.Address{Namespace: "input/copy", Key: "a"})
	if err != nil || copied.ID == first.ID || copied.ID == "" || copied.Revision != 1 || copied.ETag != first.ETag {
		t.Fatalf("snapshot: %+v %v", copied, err)
	}
	obj, err := s.Revision(t.Context(), copied.ID, 1)
	if err != nil || obj.Namespace != "input/copy" {
		t.Fatalf("snapshot revision: %+v %v", obj, err)
	}
}

func TestRevisionReadReportsClaimedBlobAsNotFound(t *testing.T) {
	s, database := setup(t)
	original := put(t, s, "project", "claimed", "text", objects.Condition{})
	// Reproduce cleanup winning the race before the reader obtains its lease.
	if err := database.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), "INSERT INTO ordos_resource_deletions(blob) VALUES(?)", blobKeyFor(original.ETag))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	body, _, err := s.OpenRevision(t.Context(), original.ID, original.Revision, "", objects.Range{Length: -1})
	if body != nil {
		body.Close()
		t.Fatal("claimed blob opened")
	}
	if !errors.Is(err, objects.ErrNotFound) {
		t.Fatalf("claimed revision: %v", err)
	}
}
