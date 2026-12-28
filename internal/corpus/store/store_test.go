//go:build integration

package store_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/corpus/store"
	"code.kilantis.com/ordos/internal/db"
)

type fixture struct {
	*testing.T
	db      *db.Database
	calls   *activity.Store
	records *store.Store
}

var (
	global    = store.View{Collection: corpus.Memory}
	layer     = store.View{Collection: corpus.Memory, Element: "ticket/one"}
	job       = store.View{Collection: corpus.Memory, Element: "ticket/one", Overlay: true}
	otherJob  = store.View{Collection: corpus.Memory, Element: "ticket/two", Overlay: true}
	knowledge = store.View{Collection: corpus.Knowledge}
)

func setup(t *testing.T) *fixture {
	t.Helper()
	database, err := db.Open(t.Context(), db.Settings{Path: filepath.Join(t.TempDir(), "ordos.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	for _, schema := range []func() (string, fs.FS, error){activity.Schema, store.Schema} {
		name, files, err := schema()
		if err != nil {
			t.Fatal(err)
		}
		if err := database.Migrate(t.Context(), name, files); err != nil {
			t.Fatal(err)
		}
	}
	if err := database.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec("CREATE TABLE closed(element TEXT)")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	calls := activity.New(database)
	limits := store.Limits{EntryBytes: map[corpus.Collection]int{corpus.Memory: 1 << 10, corpus.Knowledge: 1 << 12}, Language: "en"}
	records := store.New(store.Options{
		Database: database, Activity: calls, Limits: func() store.Limits { return limits },
		ElementState: func(element string) string {
			return "CASE WHEN EXISTS(SELECT 1 FROM closed c WHERE c.element=" + element + ") THEN 'closed' ELSE 'open' END=?"
		},
	})
	return &fixture{T: t, db: database, calls: calls, records: records.For("alice@example.com", activity.Caller{}, nil)}
}

func document(text string) corpus.Document {
	return corpus.Document{Metadata: corpus.Metadata{Summary: "About " + text}, Text: text}
}

func copied(id, text string) corpus.Document {
	document := document(text)
	document.Source = &corpus.Source{Name: "wiki", ID: id}
	return document
}

func (f *fixture) put(view store.View, key, text string) corpus.Entry {
	f.Helper()
	value := document(text)
	if view.Collection == corpus.Knowledge {
		value = copied(key, text)
	}
	result, err := f.records.Put(f.Context(), view, key, value, store.PutOptions{})
	if err != nil {
		f.Fatal(err)
	}
	return result.Entry
}

func (f *fixture) remove(view store.View, key string) corpus.Entry {
	f.Helper()
	entry, err := f.records.Delete(f.Context(), view, key, store.Condition{})
	if err != nil {
		f.Fatal(err)
	}
	return entry
}

// sees checks the text a view shows at a key, "" standing for nothing, in the
// entry itself, in a list and in a search.
func (f *fixture) sees(view store.View, key, text string) {
	f.Helper()
	content, err := f.records.Read(f.Context(), view, key)
	if text == "" {
		if !errors.Is(err, corpus.ErrNotFound) {
			f.Errorf("%s in %+v = %q, %v; want nothing", key, view, content.Text, err)
		}
	} else if err != nil || content.Text != text {
		f.Errorf("%s in %+v = %q, %v; want %q", key, view, content.Text, err, text)
	}
	page, err := f.records.List(f.Context(), store.ListQuery{View: view, Filter: store.Filter{Prefix: key}, Limit: 10})
	if err != nil {
		f.Fatal(err)
	}
	if listed := len(page.Items) == 1 && page.Items[0].ID == content.ID; listed != (text != "") {
		f.Errorf("%s in the list of %+v: %+v", key, view, page.Items)
	}
	if text != "" {
		result, err := f.records.Search(f.Context(), store.SearchQuery{Views: []store.View{view}, Text: text, Mode: store.Text})
		if err != nil || len(result.Matches) != 1 || result.Matches[0].ID != content.ID {
			f.Errorf("search for %q in %+v: %+v, %v", text, view, result.Matches, err)
		}
	}
}

func TestLayerStaysWithItsElement(t *testing.T) {
	f := setup(t)
	original := f.put(global, "conventions/naming", "shared")
	f.sees(job, "conventions/naming", "shared")

	own := f.put(job, "conventions/naming", "adapted")
	if own.ID == original.ID || own.Element != "ticket/one" || own.Base != 1 || own.Stale || own.Revision != 1 {
		t.Fatalf("the element's own version: %+v", own)
	}
	f.sees(job, "conventions/naming", "adapted")
	f.sees(otherJob, "conventions/naming", "shared")
	f.sees(global, "conventions/naming", "shared")

	f.put(global, "conventions/naming", "revised")
	f.sees(job, "conventions/naming", "adapted")
	stale, err := f.records.Read(t.Context(), layer, "conventions/naming")
	if err != nil || !stale.Stale || stale.Base != 1 {
		t.Fatalf("a changed global entry leaves the layer's stale: %+v %v", stale.Entry, err)
	}
	if rewritten := f.put(job, "conventions/naming", "again"); !rewritten.Stale || rewritten.Base != 1 || rewritten.ID != own.ID {
		t.Fatalf("a job's write does not account for the global change: %+v", rewritten)
	}
	base := int64(2)
	rebased, err := f.records.Put(t.Context(), layer, "conventions/naming", document("merged"), store.PutOptions{Base: &base})
	if err != nil || rebased.Entry.Stale || rebased.Entry.Base != 2 {
		t.Fatalf("rebased entry: %+v %v", rebased, err)
	}
	base = 3
	if _, err := f.records.Put(t.Context(), layer, "conventions/naming", document("merged"), store.PutOptions{Base: &base}); !errors.Is(err, corpus.ErrInvalid) {
		t.Fatalf("a base beyond the global revision: %v", err)
	}
	f.remove(layer, "conventions/naming")
	f.sees(job, "conventions/naming", "revised")
}

func TestJobDeletionHidesTheGlobalEntry(t *testing.T) {
	f := setup(t)
	f.put(global, "shared", "shared")
	if hidden := f.remove(job, "shared"); hidden.State != corpus.Hidden || hidden.Base != 1 {
		t.Fatalf("hidden entry: %+v", hidden)
	}
	f.sees(job, "shared", "")
	f.sees(otherJob, "shared", "shared")
	if _, err := f.records.Delete(t.Context(), job, "shared", store.Condition{}); !errors.Is(err, corpus.ErrNotFound) {
		t.Fatalf("deleting what the job does not see: %v", err)
	}
	if again := f.put(job, "shared", "own"); again.State != corpus.Active || again.Base != 1 {
		t.Fatalf("a write after the deletion: %+v", again)
	}
	f.sees(job, "shared", "own")
	f.remove(job, "shared")
	f.sees(job, "shared", "")
	f.remove(layer, "shared")
	f.sees(job, "shared", "shared")

	f.put(job, "private", "private")
	if deleted := f.remove(job, "private"); deleted.State != corpus.Deleted {
		t.Fatalf("an entry without a global one: %+v", deleted)
	}
	f.sees(job, "private", "")
	if recreated := f.put(job, "private", "recreated"); recreated.Revision != 3 || recreated.Stale {
		t.Fatalf("recreated entry: %+v", recreated)
	}
}

func TestExcludedEntryStaysOutOfReach(t *testing.T) {
	f := setup(t)
	exclude := func(view store.View, key string, excluded bool) {
		t.Helper()
		if _, err := f.records.SetExcluded(t.Context(), view, key, store.Condition{}, excluded); err != nil {
			t.Fatal(err)
		}
	}
	f.put(global, "shared", "shared")
	exclude(global, "shared", true)
	f.sees(job, "shared", "")
	f.put(global, "shared", "rewritten")
	f.sees(job, "shared", "")
	exclude(global, "shared", false)
	f.sees(job, "shared", "rewritten")

	f.put(job, "shared", "own")
	exclude(layer, "shared", true)
	f.sees(job, "shared", "")
	if _, err := f.records.Put(t.Context(), job, "shared", document("again"), store.PutOptions{Condition: store.Condition{Create: true}}); !errors.Is(err, corpus.ErrExists) {
		t.Fatalf("a job replaced an entry a person excluded: %v", err)
	}
	if _, err := f.records.SetExcluded(t.Context(), global, "missing", store.Condition{}, true); !errors.Is(err, corpus.ErrNotFound) {
		t.Fatalf("excluding nothing: %v", err)
	}
}

func TestConditions(t *testing.T) {
	f := setup(t)
	put := func(view store.View, text string, condition store.Condition) (store.Result, error) {
		return f.records.Put(t.Context(), view, "note", document(text), store.PutOptions{Condition: condition})
	}
	created, err := put(global, "one", store.Condition{Create: true})
	if err != nil || !created.Created || !created.Changed {
		t.Fatalf("created: %+v %v", created, err)
	}
	if _, err := put(global, "two", store.Condition{Create: true}); !errors.Is(err, corpus.ErrExists) {
		t.Fatalf("created twice: %v", err)
	}
	if _, err := put(job, "two", store.Condition{Create: true}); !errors.Is(err, corpus.ErrExists) {
		t.Fatalf("a job created an entry it already sees: %v", err)
	}
	own, err := put(job, "two", store.Condition{ETag: created.Entry.ETag})
	if err != nil || own.Created {
		t.Fatalf("a job replaced the entry it saw: %+v %v", own, err)
	}
	if _, err := put(job, "three", store.Condition{ETag: created.Entry.ETag}); !errors.Is(err, corpus.ErrConflict) {
		t.Fatalf("a job replaced an entry it no longer sees: %v", err)
	}
	same, err := put(job, "two", store.Condition{ETag: own.Entry.ETag})
	if err != nil || same.Changed || same.Entry.Revision != own.Entry.Revision {
		t.Fatalf("identical write: %+v %v", same, err)
	}
	if _, err := f.records.Delete(t.Context(), global, "note", store.Condition{ETag: "other"}); !errors.Is(err, corpus.ErrConflict) {
		t.Fatalf("deleted another version: %v", err)
	}
	refused := errors.New("the job ended")
	guarded := f.records.For("job", activity.Caller{}, func(context.Context, *sql.Tx) error { return refused })
	if _, err := guarded.Put(t.Context(), global, "note", document("late"), store.PutOptions{}); !errors.Is(err, refused) {
		t.Fatalf("a refused request wrote: %v", err)
	}
	f.sees(global, "note", "one")
}

func TestKnowledgeSources(t *testing.T) {
	f := setup(t)
	f.put(knowledge, "docs/api", "api")
	if _, err := f.records.Put(t.Context(), knowledge, "docs/copy", copied("docs/api", "copy"), store.PutOptions{}); !errors.Is(err, corpus.ErrExists) {
		t.Fatalf("two entries copy one source: %v", err)
	}
	f.remove(knowledge, "docs/api")
	if _, err := f.records.Put(t.Context(), knowledge, "docs/copy", copied("docs/api", "copy"), store.PutOptions{}); err != nil {
		t.Fatalf("a deleted entry keeps its source: %v", err)
	}
	if _, err := f.records.Put(t.Context(), knowledge, "docs/none", document("none"), store.PutOptions{}); !errors.Is(err, corpus.ErrInvalid) {
		t.Fatalf("knowledge without a source: %v", err)
	}
	if _, err := f.records.Put(t.Context(), global, "note", copied("x", "x"), store.PutOptions{}); !errors.Is(err, corpus.ErrInvalid) {
		t.Fatalf("a memory with a source: %v", err)
	}
	if _, err := f.records.Put(t.Context(), knowledge, "docs/long", copied("long", strings.Repeat("x", 1<<12+1)), store.PutOptions{}); !errors.Is(err, corpus.ErrInvalid) {
		t.Fatalf("knowledge beyond its limit: %v", err)
	}
}

func TestListFiltersAndPages(t *testing.T) {
	f := setup(t)
	for i := range 5 {
		f.put(global, fmt.Sprintf("docs/%d", i), fmt.Sprint("text ", i))
	}
	f.put(global, "docsx/5", "beside the prefix")
	f.put(global, "docs/1", "changed last")
	list := func(query store.ListQuery) []string {
		t.Helper()
		var keys []string
		for {
			page, err := f.records.List(t.Context(), query)
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range page.Items {
				keys = append(keys, item.Key)
			}
			if page.Next == "" {
				return keys
			}
			query.Cursor = page.Next
		}
	}
	docs := store.Filter{Prefix: "docs/"}
	if got := list(store.ListQuery{View: global, Filter: docs, Limit: 2}); !slices.Equal(got, []string{"docs/0", "docs/1", "docs/2", "docs/3", "docs/4"}) {
		t.Errorf("by key: %v", got)
	}
	if got := list(store.ListQuery{View: global, Filter: docs, Order: store.ByUpdated, Limit: 2}); !slices.Equal(got, []string{"docs/1", "docs/4", "docs/3", "docs/2", "docs/0"}) {
		t.Errorf("by change: %v", got)
	}
	changed, err := f.records.Read(t.Context(), global, "docs/4")
	if err != nil {
		t.Fatal(err)
	}
	if got := list(store.ListQuery{View: global, Filter: store.Filter{UpdatedAfter: changed.UpdatedAt}, Limit: 9}); !slices.Equal(got, []string{"docs/1", "docsx/5"}) {
		t.Errorf("changed after: %v", got)
	}
	if got := list(store.ListQuery{View: global, Filter: store.Filter{UpdatedBefore: changed.UpdatedAt, States: []corpus.State{corpus.Active}}, Limit: 9}); !slices.Equal(got, []string{"docs/0", "docs/2", "docs/3"}) {
		t.Errorf("changed before: %v", got)
	}
	narrowed := global
	narrowed.Prefixes = []string{"docsx/"}
	if got := list(store.ListQuery{View: narrowed, Limit: 9}); !slices.Equal(got, []string{"docsx/5"}) {
		t.Errorf("view prefix: %v", got)
	}
	narrowed.Prefixes = []string{}
	if got := list(store.ListQuery{View: narrowed, Limit: 9}); len(got) != 0 {
		t.Errorf("a view without prefixes shows nothing: %v", got)
	}
	f.remove(global, "docs/0")
	if got := list(store.ListQuery{View: global, Filter: store.Filter{States: []corpus.State{corpus.Deleted}}, Limit: 9}); !slices.Equal(got, []string{"docs/0"}) {
		t.Errorf("deleted: %v", got)
	}
	if got := list(store.ListQuery{View: global, Filter: store.Filter{IndexState: "pending", Languages: []string{"en"}, Prefix: "docsx"}, Limit: 9}); !slices.Equal(got, []string{"docsx/5"}) {
		t.Errorf("pending: %v", got)
	}
}

func TestLayers(t *testing.T) {
	f := setup(t)
	f.put(global, "a", "a")
	f.put(global, "b", "b")
	f.put(job, "a", "own")
	f.put(job, "c", "c")
	f.remove(job, "b")
	f.put(otherJob, "a", "other")
	epic := store.View{Collection: corpus.Memory, Element: "epic/one", Overlay: true}
	f.put(epic, "a", "epic")
	f.put(global, "a", "changed")
	f.remove(epic, "a")
	if err := f.db.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT INTO closed VALUES('ticket/two')")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	names := func(query store.LayerQuery) (names []string) {
		t.Helper()
		for {
			page, err := f.records.Layers(t.Context(), query)
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range page.Items {
				names = append(names, item.Element)
			}
			if page.Next == "" {
				return names
			}
			query.Cursor = page.Next
		}
	}
	page, err := f.records.Layers(t.Context(), store.LayerQuery{ElementType: "ticket", Limit: 1})
	if err != nil || len(page.Items) != 1 || page.Next == "" {
		t.Fatalf("layers: %+v %v", page, err)
	}
	if got := page.Items[0]; got.Element != "ticket/one" || got.Memories != 2 || got.Hidden != 1 || got.Stale != 1 || got.UpdatedAt.IsZero() {
		t.Errorf("layer: %+v", got)
	}
	if got := names(store.LayerQuery{Limit: 1}); !slices.Equal(got, []string{"epic/one", "ticket/one", "ticket/two"}) {
		t.Errorf("by element: %v", got)
	}
	if got := names(store.LayerQuery{Order: store.ByUpdated, Limit: 1}); !slices.Equal(got, []string{"epic/one", "ticket/two", "ticket/one"}) {
		t.Errorf("by change: %v", got)
	}
	if got := names(store.LayerQuery{ElementState: "closed", Limit: 5}); !slices.Equal(got, []string{"ticket/two"}) {
		t.Errorf("closed: %v", got)
	}
	if got := names(store.LayerQuery{UpdatedAfter: page.Items[0].UpdatedAt, Limit: 5}); !slices.Equal(got, []string{"epic/one", "ticket/two"}) {
		t.Errorf("changed after: %v", got)
	}
	everywhere := store.View{Collection: corpus.Memory, Layers: true, ElementType: "ticket", ElementState: "open"}
	list, err := f.records.List(t.Context(), store.ListQuery{View: everywhere, Filter: store.Filter{States: []corpus.State{corpus.Active}}, Limit: 5})
	if err != nil || len(list.Items) != 2 || list.Items[0].Element != "ticket/one" || !list.Items[0].Stale || list.Items[1].Stale {
		t.Errorf("entries of the open tickets: %+v %v", list, err)
	}
	found, err := f.records.Search(t.Context(), store.SearchQuery{Views: []store.View{everywhere}, Text: "own", Mode: store.Text})
	if err != nil || len(found.Matches) != 1 || found.Matches[0].Element != "ticket/one" {
		t.Errorf("search in the open tickets: %+v %v", found, err)
	}
}

func TestSearchCombinesViews(t *testing.T) {
	f := setup(t)
	f.put(global, "note", "retry policy")
	f.put(job, "note", "retry policy adapted")
	f.put(knowledge, "docs/retry", "retry policy reference")
	f.put(knowledge, "private/retry", "retry policy secret")
	found, err := f.records.Search(t.Context(), store.SearchQuery{
		Views: []store.View{job, {Collection: corpus.Knowledge, Prefixes: []string{"docs/"}}}, Text: "retry policy", Mode: store.Text,
	})
	var keys []string
	for _, match := range found.Matches {
		keys = append(keys, match.Element+":"+match.Key)
	}
	slices.Sort(keys)
	if err != nil || !slices.Equal(keys, []string{":docs/retry", "ticket/one:note"}) || found.IndexingPending != 2 {
		t.Fatalf("results: %v %+v %v", keys, found, err)
	}
}

func TestSearchWithoutEmbeddings(t *testing.T) {
	f := setup(t)
	f.put(global, "a", "retry policy")
	query := store.SearchQuery{Views: []store.View{global}, Text: "retry"}
	result, err := f.records.Search(t.Context(), query)
	if err != nil || result.Mode != store.Text || len(result.Matches) != 1 {
		t.Errorf("a search that names no mode: %+v, %v; want the text ranking", result, err)
	}
	for _, mode := range []store.Mode{store.Vector, store.Hybrid} {
		query.Mode = mode
		if _, err := f.records.Search(t.Context(), query); !errors.Is(err, corpus.ErrIndexUnavailable) {
			t.Errorf("a %s search: %v, want %v", mode, err, corpus.ErrIndexUnavailable)
		}
	}
}

func TestRunActivityKeepsWhatItCites(t *testing.T) {
	f := setup(t)
	caller := activity.Caller{RunID: "run", JobRunID: "job", API: activity.Context}
	bound := f.records.For("job", caller, nil)
	original := f.put(global, "note", "original")
	if _, err := bound.Read(t.Context(), job, "note"); err != nil {
		t.Fatal(err)
	}
	f.put(global, "note", "replaced")
	f.put(global, "note", "current")
	if err := bound.KeepUnretained(t.Context(), job, "secret", document("unretained")); err != nil {
		t.Fatal(err)
	}
	f.sees(job, "secret", "")
	if _, err := bound.Search(t.Context(), store.SearchQuery{Views: []store.View{job, knowledge}, Text: "current", Mode: store.Text}); err != nil {
		t.Fatal(err)
	}

	page, err := f.calls.List(t.Context(), activity.Filter{RunID: "run", Limit: 10})
	if err != nil || len(page.Calls) != 4 {
		t.Fatalf("calls: %+v %v", page, err)
	}
	nothing, match, unretained, read := page.Calls[0], page.Calls[1], page.Calls[2], page.Calls[3]
	if nothing.Resource != activity.Knowledge || nothing.Version != nil || nothing.Query != "current" ||
		match.Operation != activity.Search || match.Version == nil || match.Key != "note" ||
		unretained.Outcome != activity.Unretained || unretained.Element != "ticket/one" ||
		read.Operation != activity.Read || *read.Version != (activity.Version{Item: original.ID, Revision: 1}) {
		t.Fatalf("calls: %+v", page.Calls)
	}

	collect := func(want int) {
		t.Helper()
		if got, err := f.records.CollectUnusedRevisions(t.Context(), 1); err != nil || got != want {
			t.Fatalf("collected %d revisions, %v; want %d", got, err, want)
		}
	}
	collect(1)
	for text, version := range map[string]activity.Version{"original": *read.Version, "unretained": *unretained.Version, "current": *match.Version} {
		if content, err := f.records.Recorded(t.Context(), "run", version); err != nil || content.Text != text || content.Key == "" {
			t.Errorf("recorded %q: %+v %v", text, content, err)
		}
		if _, err := f.records.Recorded(t.Context(), "other", version); !errors.Is(err, corpus.ErrNotFound) {
			t.Errorf("another run reads %q: %v", text, err)
		}
	}
	history, err := f.records.Revisions(t.Context(), global, "note", 0, 2)
	if err != nil || len(history.Items) != 2 || history.Next != "2" || !history.Items[0].Available || history.Items[1].Available {
		t.Fatalf("history: %+v %v", history, err)
	}
	if history, err = f.records.Revisions(t.Context(), global, "note", 2, 2); err != nil || len(history.Items) != 1 || !history.Items[0].Available || history.Items[0].Actor != "alice@example.com" {
		t.Fatalf("history: %+v %v", history, err)
	}
	if content, err := f.records.Revision(t.Context(), global, "note", 1); err != nil || content.Text != "original" || content.Revision != 1 {
		t.Fatalf("first revision: %+v %v", content, err)
	}
	if _, err := f.records.Revision(t.Context(), global, "note", 2); !errors.Is(err, corpus.ErrNotFound) {
		t.Fatalf("dropped revision: %v", err)
	}
	if err := f.calls.Forget(t.Context(), "run"); err != nil {
		t.Fatal(err)
	}
	collect(1)
	collect(1)
	collect(0)
}

func TestTimestampsKeepTheirOrder(t *testing.T) {
	f := setup(t)
	entry := f.put(global, "note", "note")
	if entry.UpdatedAt.Location() != time.UTC {
		t.Fatalf("time zone: %v", entry.UpdatedAt)
	}
	read, err := f.records.Read(t.Context(), global, "note")
	if err != nil || !read.UpdatedAt.Equal(entry.UpdatedAt) || !read.CreatedAt.Equal(entry.CreatedAt) {
		t.Fatalf("stored times: %+v %v", read.Entry, err)
	}
}

func TestHideAfterReturningToGlobalMemory(t *testing.T) {
	f := setup(t)
	f.put(global, "key", "first")
	f.put(job, "key", "own")
	f.remove(layer, "key")
	current := f.put(global, "key", "latest")
	hidden := f.remove(job, "key")
	if hidden.Base != current.Revision || hidden.Summary != current.Summary {
		t.Fatalf("hid an obsolete version: %+v", hidden)
	}
	f.sees(job, "key", "")
}

func TestActivityFailureRollsBackEntryAndSearch(t *testing.T) {
	f := setup(t)
	f.put(global, "key", "first")
	if err := f.db.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec("CREATE TRIGGER reject_call BEFORE INSERT ON ordos_activity BEGIN SELECT RAISE(ABORT,'activity unavailable'); END")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	bound := f.records.For("job", activity.Caller{RunID: "run", JobRunID: "job", API: activity.Context}, nil)
	if _, err := bound.Put(t.Context(), job, "key", document("changed"), store.PutOptions{}); err == nil {
		t.Fatal("write succeeded without activity")
	}
	f.sees(job, "key", "first")
	if got, err := bound.Search(t.Context(), store.SearchQuery{Views: []store.View{job}, Text: "first"}); err == nil || len(got.Matches) > 0 {
		t.Fatalf("search returned unrecorded results: %+v %v", got, err)
	}
}
