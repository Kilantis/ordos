//go:build integration

package store_test

import (
	"database/sql"
	"errors"
	"maps"
	"strconv"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/objects/store"
)

var roomy = objects.MetadataLimits{TotalBytes: 8 << 10}

func TestListMetadataMatchesObjectRevisionDuringWrites(t *testing.T) {
	s, _ := setup(t)
	address := objects.Address{Namespace: "project", Key: "changing"}
	put(t, s, address.Namespace, address.Key, "content", objects.Condition{})
	if _, err := s.SetMetadata(t.Context(), address, map[string]string{"revision": "2"}, roomy, objects.Condition{}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		for revision := 3; revision <= 502; revision++ {
			_, err := s.SetMetadata(t.Context(), address, map[string]string{"revision": strconv.Itoa(revision)}, roomy, objects.Condition{})
			if err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	var mismatch bool
	for {
		page, err := s.List(t.Context(), address.Namespace, objects.ListOptions{Limit: 10, IncludeMetadata: true})
		if err != nil {
			t.Error(err)
		} else if len(page.Items) != 1 {
			t.Errorf("listing returned %d objects", len(page.Items))
		} else if item := page.Items[0]; item.Metadata["revision"] != strconv.FormatInt(item.Revision, 10) && !mismatch {
			mismatch = true
			t.Errorf("object revision %d has metadata from revision %s", item.Revision, item.Metadata["revision"])
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			return
		default:
		}
	}
}

func value(text string) *string { return &text }

func metadataOf(t *testing.T, s *store.Store, ns, key string) map[string]string {
	t.Helper()
	object, err := s.Metadata(t.Context(), objects.Address{Namespace: ns, Key: key})
	if err != nil {
		t.Fatal(err)
	}
	return object.Metadata
}

func TestMetadataSurviveContentAndFollowTheKey(t *testing.T) {
	s, _ := setup(t)
	first := put(t, s, "project", "report.md", "first", objects.Condition{})
	if _, err := s.SetMetadata(t.Context(), objects.Address{Namespace: "project", Key: "report.md"},
		map[string]string{"description": "a report", "stage": "draft"}, roomy, objects.Condition{}); err != nil {
		t.Fatal(err)
	}

	// Replacing the bytes leaves the labels: they belong to the key.
	second := put(t, s, "project", "report.md", "second", objects.Condition{ETag: first.ETag})
	if got := metadataOf(t, s, "project", "report.md"); got["description"] != "a report" || got["stage"] != "draft" {
		t.Fatalf("a replacement dropped the labels: %v", got)
	}

	// A rename carries them to the new key and leaves nothing behind.
	if _, err := s.Rename(t.Context(), objects.Address{Namespace: "project", Key: "report.md"}, objects.Address{Namespace: "project", Key: "final.md"}, second.ETag); err != nil {
		t.Fatal(err)
	}
	if got := metadataOf(t, s, "project", "final.md"); got["description"] != "a report" {
		t.Fatalf("a rename dropped the labels: %v", got)
	}

	// A deleted key takes its labels with it, so re-creating it starts clean.
	final, err := s.Head(t.Context(), objects.Address{Namespace: "project", Key: "final.md"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(t.Context(), objects.Address{Namespace: "project", Key: "final.md"}, objects.Condition{ETag: final.ETag}); err != nil {
		t.Fatal(err)
	}
	put(t, s, "project", "final.md", "again", objects.Condition{})
	if got := metadataOf(t, s, "project", "final.md"); len(got) != 0 {
		t.Fatalf("labels of a deleted key came back: %v", got)
	}
}

func TestRemovedNamespaceTakesItsMetadata(t *testing.T) {
	s, database := setup(t)
	put(t, s, "scratch", "note.txt", "note", objects.Condition{})
	if _, err := s.SetMetadata(t.Context(), objects.Address{Namespace: "scratch", Key: "note.txt"}, map[string]string{"stage": "draft"}, roomy, objects.Condition{}); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveNamespace(t.Context(), "scratch"); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := database.Read(t.Context(), func(tx *sql.Tx) error {
		return tx.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM ordos_resource_object_metadata WHERE namespace='scratch'").Scan(&count)
	}); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("removing the collection left %d label rows", count)
	}
}

func TestPatchMetadataMergesAndRemoves(t *testing.T) {
	s, _ := setup(t)
	put(t, s, "project", "report.md", "first", objects.Condition{})
	address := objects.Address{Namespace: "project", Key: "report.md"}
	if _, err := s.SetMetadata(t.Context(), address, map[string]string{"description": "a report", "stage": "draft"}, roomy, objects.Condition{}); err != nil {
		t.Fatal(err)
	}
	object, err := s.PatchMetadata(t.Context(), address, map[string]*string{"stage": value("final"), "description": nil}, roomy, objects.Condition{})
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(object.Metadata, map[string]string{"stage": "final"}) {
		t.Fatalf("merge produced %v", object.Metadata)
	}
}

func TestMetadataRefusedBeyondTheirLimits(t *testing.T) {
	s, _ := setup(t)
	put(t, s, "project", "report.md", "first", objects.Condition{})
	address := objects.Address{Namespace: "project", Key: "report.md"}
	tight := objects.MetadataLimits{TotalBytes: 32}
	if _, err := s.SetMetadata(t.Context(), address, map[string]string{"description": strings.Repeat("x", 64)}, tight, objects.Condition{}); !errors.Is(err, objects.ErrTooLarge) {
		t.Fatalf("want ErrTooLarge over the budget, got %v", err)
	}
	// A merge is measured on the set it produces, not on what it carries.
	if _, err := s.SetMetadata(t.Context(), address, map[string]string{"description": "short"}, tight, objects.Condition{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PatchMetadata(t.Context(), address, map[string]*string{"stage": value(strings.Repeat("y", 64))}, tight, objects.Condition{}); !errors.Is(err, objects.ErrTooLarge) {
		t.Fatalf("want ErrTooLarge over the budget, got %v", err)
	}
	if _, err := s.SetMetadata(t.Context(), address, map[string]string{"Stage": "draft"}, roomy, objects.Condition{}); !errors.Is(err, objects.ErrInvalid) {
		t.Fatalf("want ErrInvalid for a name outside the syntax, got %v", err)
	}
}

func TestMetadataRefusedOnAFrozenCollection(t *testing.T) {
	s, _ := setup(t)
	put(t, s, "project", "report.md", "first", objects.Condition{})
	if err := s.Snapshot(t.Context(), "project", "run/1/storage"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetMetadata(t.Context(), objects.Address{Namespace: "run/1/storage", Key: "report.md"}, map[string]string{"stage": "draft"}, roomy, objects.Condition{}); !errors.Is(err, objects.ErrReadOnly) {
		t.Fatalf("want ErrReadOnly on a settled collection, got %v", err)
	}
}

func TestSnapshotCopiesMetadata(t *testing.T) {
	s, _ := setup(t)
	put(t, s, "assets", "tools/compile", "binary", objects.Condition{})
	if _, err := s.SetMetadata(t.Context(), objects.Address{Namespace: "assets", Key: "tools/compile"}, map[string]string{"description": "the compiler"}, roomy, objects.Condition{}); err != nil {
		t.Fatal(err)
	}
	if err := s.Snapshot(t.Context(), "assets", "run/1/assets"); err != nil {
		t.Fatal(err)
	}
	if got := metadataOf(t, s, "run/1/assets", "tools/compile"); got["description"] != "the compiler" {
		t.Fatalf("the capture lost the labels: %v", got)
	}
}

func TestListFiltersAndReportsMetadata(t *testing.T) {
	s, _ := setup(t)
	for key, description := range map[string]string{"a.md": "alpha report", "b.md": "beta report", "c.md": "gamma note"} {
		put(t, s, "project", key, "text", objects.Condition{})
		if _, err := s.SetMetadata(t.Context(), objects.Address{Namespace: "project", Key: key}, map[string]string{"description": description}, roomy, objects.Condition{}); err != nil {
			t.Fatal(err)
		}
	}
	put(t, s, "project", "d.md", "text", objects.Condition{})

	page, err := s.List(t.Context(), "project", objects.ListOptions{Limit: 50, Metadata: map[string]string{"description": "beta report"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].Key != "b.md" {
		t.Fatalf("an exact label filter returned %v", page.Items)
	}
	if page.Items[0].Metadata != nil {
		t.Fatalf("a listing not asked for labels reported %v", page.Items[0].Metadata)
	}

	page, err = s.List(t.Context(), "project", objects.ListOptions{Limit: 50, MetaPrefixes: map[string]string{"description": ""}, IncludeMetadata: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 3 {
		t.Fatalf("an empty prefix should keep every labelled object, got %v", page.Items)
	}
	if page.Items[0].Metadata["description"] != "alpha report" {
		t.Fatalf("includeMetadata did not report the labels: %v", page.Items[0].Metadata)
	}

	page, err = s.List(t.Context(), "project", objects.ListOptions{Limit: 50, MetaPrefixes: map[string]string{"description": "b"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].Key != "b.md" {
		t.Fatalf("a prefix label filter returned %v", page.Items)
	}
}

// A cursor carries the label filters it was produced under, so a caller
// cannot page through one set of rows with a position taken from another.
func TestListCursorIsBoundToLabelFilters(t *testing.T) {
	s, _ := setup(t)
	for _, key := range []string{"a.md", "b.md", "c.md"} {
		put(t, s, "project", key, "text", objects.Condition{})
		if _, err := s.SetMetadata(t.Context(), objects.Address{Namespace: "project", Key: key}, map[string]string{"stage": "draft"}, roomy, objects.Condition{}); err != nil {
			t.Fatal(err)
		}
	}
	filtered := objects.ListOptions{Limit: 1, Metadata: map[string]string{"stage": "draft"}}
	page, err := s.List(t.Context(), "project", filtered)
	if err != nil {
		t.Fatal(err)
	}
	if page.Next == "" {
		t.Fatal("want a continuation cursor")
	}
	if _, err := s.List(t.Context(), "project", objects.ListOptions{Limit: 1, Cursor: page.Next}); !errors.Is(err, objects.ErrInvalid) {
		t.Fatalf("want a refusal when the filters change mid-listing, got %v", err)
	}
	filtered.Cursor = page.Next
	if _, err := s.List(t.Context(), "project", filtered); err != nil {
		t.Fatalf("the same filters should continue the listing: %v", err)
	}
}

// A job's label write is an operation of its run, like any other write.
func TestMetadataWriteIsRecordedForTheRun(t *testing.T) {
	s, _ := setup(t)
	put(t, s, "project", "report.md", "first", objects.Condition{})
	worker := s.WithActor("run-1", "job-1")
	if _, err := worker.SetMetadata(t.Context(), objects.Address{Namespace: "project", Key: "report.md"}, map[string]string{"stage": "final"}, roomy, objects.Condition{}); err != nil {
		t.Fatal(err)
	}
	page, err := s.Activity(t.Context(), objects.ActivityFilter{RunID: "run-1", Direction: "write", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].Operation != "metadata" || page.Items[0].Key != "report.md" {
		t.Fatalf("want one metadata operation, got %v", page.Items)
	}
	object, err := s.ActivityVersion(t.Context(), "run-1", page.Items[0].ObjectID, page.Items[0].Revision)
	if err != nil {
		t.Fatal(err)
	}
	if object.Metadata["stage"] != "final" {
		t.Fatalf("the recorded state does not carry the labels written: %v", object.Metadata)
	}
	before, err := s.ActivityVersion(t.Context(), "run-1", page.Items[0].ObjectID, page.Items[0].BeforeRevision)
	if err != nil {
		t.Fatal(err)
	}
	if len(before.Metadata) != 0 {
		t.Fatalf("the state replaced carried no labels, got %v", before.Metadata)
	}
}
