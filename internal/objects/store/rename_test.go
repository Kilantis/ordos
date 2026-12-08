//go:build integration

package store_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"code.kilantis.com/ordos/internal/objects"
)

// Moving a key preserves its content and ETag.
func TestRenameMovesTheKeyAndNotTheBytes(t *testing.T) {
	s, _ := setup(t)
	published := put(t, s, "project", "notes/draft.md", "the text", objects.Condition{})
	renamed, err := s.Rename(t.Context(), objects.Address{Namespace: "project", Key: "notes/draft.md"}, objects.Address{Namespace: "project", Key: "notes/final.md"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if renamed.Key != "notes/final.md" || renamed.ETag != published.ETag || renamed.Size != published.Size {
		t.Fatalf("renamed: %#v want the published object under a new key: %#v", renamed, published)
	}
	if read(t, s, "project", "notes/final.md") != "the text" {
		t.Fatal("the new key does not read the same bytes")
	}
	if _, err := s.Head(t.Context(), objects.Address{Namespace: "project", Key: "notes/draft.md"}); !errors.Is(err, objects.ErrNotFound) {
		t.Fatalf("old key: %v", err)
	}
	if n := collect(t, s); n != 0 {
		t.Fatalf("a rename left %d blobs unreferenced", n)
	}
}

// Renames require a free destination, the expected version and one namespace.
func TestRenameRefusesToDestroyOrCross(t *testing.T) {
	s, _ := setup(t)
	source := put(t, s, "project", "one", "first", objects.Condition{})
	put(t, s, "project", "two", "second", objects.Condition{})
	if _, err := s.Rename(t.Context(), objects.Address{Namespace: "project", Key: "one"}, objects.Address{Namespace: "project", Key: "two"}, ""); !errors.Is(err, objects.ErrConflict) {
		t.Fatalf("occupied destination: %v", err)
	}
	if read(t, s, "project", "two") != "second" {
		t.Fatal("a refused rename overwrote the destination")
	}
	if _, err := s.Rename(t.Context(), objects.Address{Namespace: "project", Key: "one"}, objects.Address{Namespace: "project", Key: "three"}, "another-version"); !errors.Is(err, objects.ErrConflict) {
		t.Fatalf("stale version: %v", err)
	}
	if _, err := s.Rename(t.Context(), objects.Address{Namespace: "project", Key: "one"}, objects.Address{Namespace: "run/r-1/storage", Key: "one"}, ""); !errors.Is(err, objects.ErrInvalid) {
		t.Fatalf("crossing namespaces: %v", err)
	}
	if _, err := s.Rename(t.Context(), objects.Address{Namespace: "project", Key: "absent"}, objects.Address{Namespace: "project", Key: "three"}, ""); !errors.Is(err, objects.ErrNotFound) {
		t.Fatalf("absent source: %v", err)
	}
	moved, err := s.Rename(t.Context(), objects.Address{Namespace: "project", Key: "one"}, objects.Address{Namespace: "project", Key: "three"}, source.ETag)
	if err != nil || moved.Key != "three" {
		t.Fatalf("conditional rename: %#v %v", moved, err)
	}
}

// Record one rename with its old key; earlier activity and snapshots stay readable.
func TestRenamePreservesRunAttribution(t *testing.T) {
	s, _ := setup(t)
	worker := s.WithActor("run", "job")
	written := put(t, worker, "project", "report.txt", "measurements", objects.Condition{})
	if err := s.Snapshot(t.Context(), "project", "run/run/capture"); err != nil {
		t.Fatal(err)
	}
	renamed, err := worker.Rename(t.Context(), objects.Address{Namespace: "project", Key: "report.txt"}, objects.Address{Namespace: "project", Key: "report-final.txt"}, written.ETag)
	if err != nil {
		t.Fatal(err)
	}
	page, err := s.Activity(t.Context(), objects.ActivityFilter{RunID: "run", Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 {
		t.Fatalf("a rename is one operation, not a delete and a create: %#v", page.Items)
	}
	move := page.Items[0]
	if move.Operation != "rename" || move.Key != "report-final.txt" || move.BeforeKey != "report.txt" {
		t.Fatalf("rename entry: %#v", move)
	}
	if move.ETag != written.ETag || move.BeforeETag != "" {
		t.Fatalf("a rename changes no version and replaces nothing: %#v", move)
	}
	if write := page.Items[1]; write.Operation != "write" || write.Key != "report.txt" {
		t.Fatalf("the earlier entry keeps the key it used: %#v", write)
	}
	// Both entries still open, the rename's under the new name and the
	// original write's under the old one.
	for _, entry := range page.Items {
		object, err := s.ActivityVersion(t.Context(), "run", entry.ObjectID, entry.Revision)
		if err != nil || object.ETag != written.ETag {
			t.Fatalf("entry %d metadata: %#v %v", entry.ID, object, err)
		}
	}
	writes, err := s.Activity(t.Context(), objects.ActivityFilter{RunID: "run", Direction: "write", Limit: 100})
	if err != nil || len(writes.Items) != 2 {
		t.Fatalf("a rename is a write: %#v %v", writes.Items, err)
	}
	if read(t, s, "run/run/capture", "report.txt") != "measurements" {
		t.Fatal("the run's capture no longer holds the bytes it captured, under the key it captured them")
	}
	if renamed.ETag != written.ETag {
		t.Fatalf("the renamed object changed version: %#v", renamed)
	}
	// A rename into a closed collection is refused like any other change.
	if _, err := s.Rename(t.Context(), objects.Address{Namespace: "run/run/capture", Key: "report.txt"}, objects.Address{Namespace: "run/run/capture", Key: "other.txt"}, ""); !errors.Is(err, objects.ErrReadOnly) {
		t.Fatalf("immutable namespace: %v", err)
	}
}

func TestSameKeyRenameChecksMutationGuards(t *testing.T) {
	s, _ := setup(t)
	address := objects.Address{Namespace: "project", Key: "same"}
	original := put(t, s, address.Namespace, address.Key, "text", objects.Condition{})
	same, err := s.Rename(t.Context(), address, address, original.ETag)
	if err != nil || same.ID != original.ID || same.Revision != original.Revision {
		t.Fatalf("idempotent rename: %+v %v", same, err)
	}
	closed := errors.New("attempt closed")
	guarded := s.WithGuard(func(context.Context, *sql.Tx) error { return closed })
	if _, err := guarded.Rename(t.Context(), address, address, original.ETag); !errors.Is(err, closed) {
		t.Fatalf("lifecycle guard: %v", err)
	}
	if err := s.Freeze(t.Context(), address.Namespace); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Rename(t.Context(), address, address, original.ETag); !errors.Is(err, objects.ErrReadOnly) {
		t.Fatalf("frozen namespace: %v", err)
	}
}
