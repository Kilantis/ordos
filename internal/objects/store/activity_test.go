//go:build integration

package store_test

import (
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/objects"
)

func TestActivityRetainsContentUntilForgotten(t *testing.T) {
	s, _ := setup(t)
	worker := s.WithActor("run", "job")
	first := put(t, worker, "project", "notes", "before", objects.Condition{})
	address := objects.Address{Namespace: "project", Key: "notes"}
	body, obj, err := worker.Open(t.Context(), address, first.ETag, objects.Range{Offset: 1, Length: 2})
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(body)
	if closeErr := body.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil || string(data) != "ef" || obj.Size != 6 {
		t.Fatalf("range: %q %#v %v", data, obj, err)
	}
	if _, err := worker.Head(t.Context(), address); err != nil {
		t.Fatal(err)
	}
	if _, err := worker.List(t.Context(), "project", objects.ListOptions{Prefix: "n", Limit: 10}); err != nil {
		t.Fatal(err)
	}
	second := put(t, worker, "project", "notes", "after", objects.Condition{ETag: first.ETag})
	if err := worker.Delete(t.Context(), address, objects.Condition{ETag: second.ETag}); err != nil {
		t.Fatal(err)
	}
	page, err := s.Activity(t.Context(), objects.ActivityFilter{RunID: "run", Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 6 {
		t.Fatalf("operations %#v", page.Items)
	}
	if page.Items[0].BeforeETag != second.ETag || page.Items[1].BeforeETag != first.ETag || page.Items[4].ETag != first.ETag {
		t.Fatalf("ETags %#v", page.Items)
	}
	readPage, err := s.Activity(t.Context(), objects.ActivityFilter{RunID: "run", Direction: "read", Limit: 100})
	if err != nil || len(readPage.Items) != 3 {
		t.Fatalf("read activity %#v %v", readPage, err)
	}
	if n := collect(t, s); n != 0 {
		t.Fatalf("activity-protected blobs collected: %d", n)
	}
	if err := s.ForgetActivity(t.Context(), "run"); err != nil {
		t.Fatal(err)
	}
	if n := collect(t, s); n != 2 {
		t.Fatalf("blobs reclaimable once activity is forgotten: %d", n)
	}
}

func TestActivityContentUsesRecordedRevision(t *testing.T) {
	s, _ := setup(t)
	worker := s.WithActor("run", "job")
	address := objects.Address{Namespace: "project", Key: "notes"}
	first := put(t, worker, address.Namespace, address.Key, "original", objects.Condition{})
	page, err := s.Activity(t.Context(), objects.ActivityFilter{RunID: "run", Direction: "write", Limit: 1})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("write entry: %#v %v", page, err)
	}
	write := page.Items[0]
	// Overwrite, then delete: the catalog no longer holds what was written.
	second := put(t, worker, address.Namespace, address.Key, "replaced", objects.Condition{ETag: first.ETag})
	if err := worker.Delete(t.Context(), address, objects.Condition{ETag: second.ETag}); err != nil {
		t.Fatal(err)
	}
	obj, err := s.ActivityVersion(t.Context(), "run", write.ObjectID, write.Revision)
	if err != nil || obj.ETag != first.ETag || obj.Size != int64(len("original")) || obj.Kind != objects.File {
		t.Fatalf("object still resolves the original write: %#v %v", obj, err)
	}
	// The first write created the key, so it has no prior state to resolve.
	if write.BeforeRevision != 0 {
		t.Fatalf("first write has a before revision: %d", write.BeforeRevision)
	}
	body, obj, err := s.OpenActivityVersion(t.Context(), "run", write.ObjectID, write.Revision, "", objects.Range{Length: -1})
	if err != nil {
		t.Fatal(err)
	}
	data, readErr := io.ReadAll(body)
	if closeErr := body.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(data) != "original" || obj.ETag != first.ETag {
		t.Fatalf("content still the original write: %q %#v", data, obj)
	}
	if _, _, err := s.OpenActivityVersion(t.Context(), "run", write.ObjectID, write.Revision, "wrong-etag", objects.Range{Length: -1}); !errors.Is(err, objects.ErrConflict) {
		t.Fatalf("mismatched If-Match: %v", err)
	}
	// The overwrite's before state resolves the original write's content.
	overwritePage, err := s.Activity(t.Context(), objects.ActivityFilter{RunID: "run", Operation: "write", Limit: 1})
	if err != nil || len(overwritePage.Items) != 1 {
		t.Fatalf("overwrite entry: %#v %v", overwritePage, err)
	}
	beforeObj, err := s.ActivityVersion(t.Context(), "run", overwritePage.Items[0].ObjectID, overwritePage.Items[0].BeforeRevision)
	if err != nil || beforeObj.ETag != first.ETag {
		t.Fatalf("overwrite resolves its before state: %#v %v", beforeObj, err)
	}
	beforeBody, beforeObj, err := s.OpenActivityVersion(t.Context(), "run", overwritePage.Items[0].ObjectID, overwritePage.Items[0].BeforeRevision, "", objects.Range{Length: -1})
	if err != nil {
		t.Fatal(err)
	}
	beforeData, readErr := io.ReadAll(beforeBody)
	if closeErr := beforeBody.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if readErr != nil || string(beforeData) != "original" || beforeObj.ETag != first.ETag {
		t.Fatalf("before content is the replaced write: %q %#v %v", beforeData, beforeObj, readErr)
	}
	// The delete records the revision it removed.
	deletePage, err := s.Activity(t.Context(), objects.ActivityFilter{RunID: "run", Operation: "delete", Limit: 1})
	if err != nil || len(deletePage.Items) != 1 {
		t.Fatalf("delete entry: %#v %v", deletePage, err)
	}
	deleted, err := s.ActivityVersion(t.Context(), "run", deletePage.Items[0].ObjectID, deletePage.Items[0].BeforeRevision)
	if err != nil || deleted.ETag != second.ETag {
		t.Fatalf("delete resolves the object it removed: %#v %v", deleted, err)
	}
	// A blob only this run's activity protects survives CollectUnused right up
	// until that activity is forgotten.
	if n := collect(t, s); n != 0 {
		t.Fatalf("activity-protected blob collected: %d", n)
	}
	if err := s.ForgetActivity(t.Context(), "run"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ActivityVersion(t.Context(), "run", write.ObjectID, write.Revision); !errors.Is(err, objects.ErrNotFound) {
		t.Fatalf("forgotten activity entry: %v", err)
	}
	if n := collect(t, s); n != 2 {
		t.Fatalf("blobs reclaimable once activity is forgotten: %d", n)
	}
}

func TestActivityFiltersPaginationAndRejectedWrite(t *testing.T) {
	s, _ := setup(t)
	one := s.WithActor("run", "one")
	two := s.WithActor("run", "two")
	first := put(t, one, "project", "a.txt", "one", objects.Condition{})
	put(t, two, "project", "b.txt", "two", objects.Condition{})
	put(t, one, "project", "a.txt", "three", objects.Condition{ETag: first.ETag})
	if _, err := one.Put(t.Context(), objects.Address{Namespace: "project", Key: "a.txt"}, objects.Object{}, strings.NewReader("bad"), 3, objects.Condition{ETag: first.ETag}); !errors.Is(err, objects.ErrConflict) {
		t.Fatal(err)
	}
	filter := objects.ActivityFilter{RunID: "run", JobRunID: "one", Direction: "write", Namespace: "project", Text: ".TXT", Prefix: "a.", Limit: 1}
	page, err := s.Activity(t.Context(), filter)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Next == 0 || page.Items[0].BeforeETag == "" {
		t.Fatalf("first page %#v", page)
	}
	filter.Before = page.Next
	next, err := s.Activity(t.Context(), filter)
	if err != nil {
		t.Fatal(err)
	}
	if len(next.Items) != 1 || next.Next != 0 || next.Items[0].BeforeETag != "" || next.Items[0].ID >= page.Items[0].ID {
		t.Fatalf("second page %#v", next)
	}
}

func TestActivityRevisionBelongsToRun(t *testing.T) {
	s, _ := setup(t)
	worker := s.WithActor("run", "job")
	first := put(t, worker, "input/run/event", "nested/file", "before", objects.Condition{})
	page, err := s.Activity(t.Context(), objects.ActivityFilter{RunID: "run", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	entry := page.Items[0]
	recorded, err := s.ActivityVersion(t.Context(), "run", entry.ObjectID, entry.Revision)
	if err != nil || recorded.Namespace != "input/run/event" || recorded.Key != "nested/file" {
		t.Fatalf("recorded object %#v %v", recorded, err)
	}
	address := objects.Address{Namespace: recorded.Namespace, Key: recorded.Key}
	if _, err := s.ActivityVersion(t.Context(), "other", entry.ObjectID, entry.Revision); !errors.Is(err, objects.ErrNotFound) {
		t.Fatalf("cross-run address: %v", err)
	}
	current := put(t, s, address.Namespace, address.Key, "now", objects.Condition{ETag: first.ETag})
	obj, err := s.Head(t.Context(), address)
	if err != nil || obj.ETag != current.ETag {
		t.Fatalf("current object %#v %v", obj, err)
	}
	if _, _, err := s.Open(t.Context(), address, first.ETag, objects.Range{Length: -1}); !errors.Is(err, objects.ErrConflict) {
		t.Fatalf("stale preview: %v", err)
	}
	if err := s.Delete(t.Context(), address, objects.Condition{ETag: current.ETag}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Head(t.Context(), address); !errors.Is(err, objects.ErrNotFound) {
		t.Fatalf("deleted object: %v", err)
	}
	page, err = s.Activity(t.Context(), objects.ActivityFilter{RunID: "run", Limit: 10})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("operator activity recorded: %#v %v", page, err)
	}
	if _, err := worker.List(t.Context(), address.Namespace, objects.ListOptions{Limit: 10}); err != nil {
		t.Fatal(err)
	}
	page, err = s.Activity(t.Context(), objects.ActivityFilter{RunID: "run", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if listed := page.Items[0]; listed.Operation != "list" || listed.ObjectID != "" || listed.Revision != 0 {
		t.Fatalf("list has object identity: %+v", listed)
	}
}

// An asset a job read stays readable through that run's recorded history
// after the asset collection itself is removed, and its blob survives
// collection for as long as that history does.
func TestActivityRetainsAssetBlob(t *testing.T) {
	s, _ := setup(t)
	put(t, s, "assets", "tools/bundle.tar.gz", "archive", objects.Condition{})
	worker := s.WithActor("run", "job")
	if _, err := worker.Head(t.Context(), objects.Address{Namespace: "assets", Key: "tools/bundle.tar.gz"}); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveNamespace(t.Context(), "assets"); err != nil {
		t.Fatal(err)
	}
	if n := collect(t, s); n != 0 {
		t.Fatalf("activity-protected asset blob collected: %d", n)
	}
	page, err := s.Activity(t.Context(), objects.ActivityFilter{RunID: "run", Limit: 1})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("activity: %+v %v", page, err)
	}
	body, _, err := s.OpenActivityVersion(t.Context(), "run", page.Items[0].ObjectID, page.Items[0].Revision, "", objects.Range{Length: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	data, err := io.ReadAll(body)
	if err != nil || string(data) != "archive" {
		t.Fatalf("asset content: %q %v", data, err)
	}
}

func TestActivityRetainsSymlink(t *testing.T) {
	s, _ := setup(t)
	worker := s.WithActor("run", "job")
	address := objects.Address{Namespace: "project", Key: "link"}
	if _, err := worker.Put(t.Context(), address, objects.Object{Kind: objects.Symlink, Target: "../target", Mode: 0777}, nil, 0, objects.Condition{}); err != nil {
		t.Fatal(err)
	}
	if err := worker.Delete(t.Context(), address, objects.Condition{Force: true}); err != nil {
		t.Fatal(err)
	}
	page, err := s.Activity(t.Context(), objects.ActivityFilter{RunID: "run", Limit: 2})
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("activity: %+v %v", page, err)
	}
	for _, entry := range page.Items {
		revision := entry.Revision
		if entry.Operation == "delete" {
			revision = entry.BeforeRevision
		}
		body, object, err := s.OpenActivityVersion(t.Context(), "run", entry.ObjectID, revision, "", objects.Range{Length: -1})
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(body)
		body.Close()
		if err != nil || string(data) != "../target" || object.Kind != objects.Symlink || object.Mode != 0777 {
			t.Fatalf("symlink history: %+v %q %v", object, data, err)
		}
	}
}

func TestActivityScopeFilter(t *testing.T) {
	s, _ := setup(t)
	worker := s.WithActor("run", "job")
	scopes := map[objects.Scope][]string{
		objects.Project: {"project"},
		objects.Element: {"element/intent/42"},
		objects.Run:     {"run/run/storage"},
		objects.Input:   {"input/snapshot", "run/run/input/1"},
		objects.Output:  {"output/job"},
		objects.Assets:  {"run/run/assets"},
	}
	for _, namespaces := range scopes {
		for _, namespace := range namespaces {
			put(t, worker, namespace, "notes", "content", objects.Condition{})
		}
	}
	for scope, namespaces := range scopes {
		page, err := s.Activity(t.Context(), objects.ActivityFilter{RunID: "run", Scope: scope, Limit: 100})
		if err != nil || len(page.Items) != len(namespaces) {
			t.Fatalf("scope %s: %+v %v", scope, page, err)
		}
		for _, item := range page.Items {
			if !slices.Contains(namespaces, item.Namespace) {
				t.Fatalf("scope %s returned %s", scope, item.Namespace)
			}
		}
	}
}

func TestActivityTransferGroups(t *testing.T) {
	s, _ := setup(t)
	worker := s.WithActor("run", "job")
	a := worker.WithGroup(objects.TransferGroup{ID: "first", Operation: "sync", Root: "project/docs/"})
	b := worker.WithGroup(objects.TransferGroup{ID: "second", Operation: "put", Root: "project/docs/"})
	put(t, a, "project", "docs/a", "one", objects.Condition{})
	put(t, b, "project", "docs/b", "two", objects.Condition{})
	put(t, a, "project", "docs/c", "three", objects.Condition{})
	page, err := s.Activity(t.Context(), objects.ActivityFilter{RunID: "run", GroupID: "first", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 {
		t.Fatalf("group operations: %+v", page.Items)
	}
	for _, item := range page.Items {
		if item.GroupID != "first" || item.GroupOperation != "sync" || item.GroupRoot != "project/docs/" || item.JobRunID != "job" {
			t.Fatalf("group attribution: %+v", item)
		}
	}
	other, err := s.Activity(t.Context(), objects.ActivityFilter{RunID: "other", GroupID: "first", Limit: 10})
	if err != nil || len(other.Items) != 0 {
		t.Fatalf("other run: %+v, %v", other, err)
	}
}

func TestActivityFiltersJobs(t *testing.T) {
	s, _ := setup(t)
	for _, job := range []string{"first", "parallel", "later"} {
		put(t, s.WithActor("run", job), "project", job, "text", objects.Condition{})
	}
	for _, test := range []struct {
		jobs  []string
		count int
	}{
		{nil, 3},
		{[]string{"first", "parallel"}, 2},
		{[]string{}, 0},
	} {
		page, err := s.Activity(t.Context(), objects.ActivityFilter{RunID: "run", JobRunIDs: test.jobs, Limit: 10})
		if err != nil || len(page.Items) != test.count {
			t.Fatalf("jobs %v: %+v %v", test.jobs, page, err)
		}
	}
}

func TestActivityGroupsBeforePagination(t *testing.T) {
	s, _ := setup(t)
	worker := s.WithActor("run", "job")
	a := worker.WithGroup(objects.TransferGroup{ID: "a", Operation: "sync", Root: "project/docs/"})
	b := worker.WithGroup(objects.TransferGroup{ID: "b", Operation: "put", Root: "project/docs/"})
	put(t, a, "project", "docs/a1", "a", objects.Condition{})
	put(t, b, "project", "docs/b1", "b", objects.Condition{})
	put(t, worker, "project", "single", "s", objects.Condition{})
	put(t, a, "project", "docs/a2", "a", objects.Condition{})
	put(t, b, "project", "docs/b2", "b", objects.Condition{})
	put(t, a, "project", "docs/a3", "a", objects.Condition{})

	var cursor int64
	for _, want := range []struct {
		group string
		count int
	}{{"a", 3}, {"b", 2}, {"", 1}} {
		page, err := s.Activity(t.Context(), objects.ActivityFilter{RunID: "run", Grouped: true, Before: cursor, Limit: 1})
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Items) != 1 || page.Items[0].GroupID != want.group || page.Items[0].GroupCount != want.count {
			t.Fatalf("group page: %+v, want %+v", page, want)
		}
		cursor = page.Next
		if want.group != "" && cursor == 0 {
			t.Fatal("missing continuation")
		}
	}
	if cursor != 0 {
		t.Fatal("group repeated after final page")
	}

	page, err := s.Activity(t.Context(), objects.ActivityFilter{RunID: "run", Grouped: true, GroupID: "a", Limit: 10})
	if err != nil || len(page.Items) != 3 {
		t.Fatalf("expanded group: %+v, %v", page, err)
	}
	for _, item := range page.Items {
		if item.GroupCount != 1 {
			t.Fatalf("expanded operation count: %+v", item)
		}
	}
	filtered, err := s.Activity(t.Context(), objects.ActivityFilter{RunID: "run", Grouped: true, Prefix: "docs/a2", Limit: 10})
	if err != nil || len(filtered.Items) != 1 || filtered.Items[0].GroupCount != 1 {
		t.Fatalf("filtered group: %+v, %v", filtered, err)
	}
}

func TestActivityRevisionReferences(t *testing.T) {
	s, _ := setup(t)
	worker := s.WithActor("run", "job")
	address := objects.Address{Namespace: "project", Key: "notes"}
	object := put(t, worker, address.Namespace, address.Key, "text", objects.Condition{})
	for range 2 {
		if _, err := worker.Head(t.Context(), address); err != nil {
			t.Fatal(err)
		}
	}
	page, err := s.Activity(t.Context(), objects.ActivityFilter{RunID: "run", Limit: 20})
	if err != nil || len(page.Items) != 3 {
		t.Fatalf("activity: %+v %v", page, err)
	}
	original := page.Items[0].Revision
	if original == 0 || page.Items[1].Revision != original || page.Items[2].Revision != original {
		t.Fatalf("identical snapshots differ: %+v", page.Items)
	}
	updated, err := worker.SetMetadata(t.Context(), address, map[string]string{"stage": "draft"}, roomy, objects.Condition{})
	if err != nil {
		t.Fatal(err)
	}
	if updated.ETag != object.ETag {
		t.Fatal("metadata changed content ETag")
	}
	for _, readMetadata := range []bool{true, false} {
		var err error
		if readMetadata {
			_, err = worker.Metadata(t.Context(), address)
		} else {
			_, err = worker.Head(t.Context(), address)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	page, err = s.Activity(t.Context(), objects.ActivityFilter{RunID: "run", Limit: 20})
	if err != nil || len(page.Items) != 6 {
		t.Fatalf("metadata activity: %+v %v", page, err)
	}
	changed := page.Items[0].Revision
	if changed == 0 || changed == original || page.Items[1].Revision != changed || page.Items[2].Revision != changed || page.Items[2].BeforeRevision != original {
		t.Fatalf("metadata snapshots: %+v", page.Items)
	}
	if err := worker.Delete(t.Context(), address, objects.Condition{ETag: updated.ETag}); err != nil {
		t.Fatal(err)
	}
	page, err = s.Activity(t.Context(), objects.ActivityFilter{RunID: "run", Limit: 1})
	if err != nil || len(page.Items) != 1 || page.Items[0].BeforeRevision != changed {
		t.Fatalf("delete snapshot: %+v %v", page, err)
	}
	before, err := s.ActivityVersion(t.Context(), "run", page.Items[0].ObjectID, page.Items[0].BeforeRevision)
	if err != nil || before.Metadata["stage"] != "draft" {
		t.Fatalf("deleted labels: %+v %v", before.Metadata, err)
	}
}
