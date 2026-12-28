//go:build integration

package layers_test

import (
	"context"
	"database/sql"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/corpus"
	corpusstore "code.kilantis.com/ordos/internal/corpus/store"
	"code.kilantis.com/ordos/internal/db"
	_ "code.kilantis.com/ordos/internal/db/driver"
	"code.kilantis.com/ordos/internal/layers"
	"code.kilantis.com/ordos/internal/objects"
	objectstore "code.kilantis.com/ordos/internal/objects/store"
)

type fixture struct {
	*testing.T
	database *db.Database
	entries  *corpusstore.Store
	files    *objectstore.Store
	layers   *layers.Store
}

func setup(t *testing.T) *fixture {
	t.Helper()
	database, err := db.Open(t.Context(), db.Settings{Path: filepath.Join(t.TempDir(), "ordos.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	for _, schema := range []func() (string, fs.FS, error){activity.Schema, corpusstore.Schema, objectstore.Schema} {
		name, files, err := schema()
		if err == nil {
			err = database.Migrate(t.Context(), name, files)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	blobs, err := blobstore.OnDisk(blobstore.Disk{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { blobs.Close() })
	elementState := func(element string) string {
		return "CASE WHEN EXISTS(SELECT 1 FROM closed c WHERE c.element=" + element + ") THEN 'closed' ELSE 'open' END=?"
	}
	calls := activity.New(database)
	limits := corpusstore.Limits{EntryBytes: map[corpus.Collection]int{corpus.Memory: 1 << 10}, Language: "en"}
	entries := corpusstore.New(corpusstore.Options{Database: database, Activity: calls, Limits: func() corpusstore.Limits { return limits }, ElementState: elementState})
	f := &fixture{T: t, database: database, entries: entries.For("alice@example.com", activity.Caller{}, nil), files: objectstore.New(database, blobs.Files(), calls), layers: layers.New(database, elementState)}
	f.exec("CREATE TABLE closed(element TEXT)")
	return f
}

func (f *fixture) exec(statement string) {
	f.Helper()
	if err := f.database.Write(f.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec(statement)
		return err
	}); err != nil {
		f.Fatal(err)
	}
}

// remember writes a memory: a global one, or as the jobs of an element do.
func (f *fixture) remember(element, key, text string) {
	f.Helper()
	view := corpusstore.View{Collection: corpus.Memory, Element: element, Overlay: element != ""}
	if _, err := f.entries.Put(f.Context(), view, key, corpus.Document{Metadata: corpus.Metadata{Summary: "A note"}, Text: text}, corpusstore.PutOptions{}); err != nil {
		f.Fatal(err)
	}
}

func (f *fixture) forget(element, key string) {
	f.Helper()
	if _, err := f.entries.Delete(f.Context(), corpusstore.View{Collection: corpus.Memory, Element: element, Overlay: true}, key, corpusstore.Condition{}); err != nil {
		f.Fatal(err)
	}
}

// address binds the store as people use it for global files, and as jobs use it
// for an element.
func (f *fixture) address(element, key string) (*objectstore.Store, objects.Address) {
	if element == "" {
		return f.files, objects.Address{Namespace: objects.Files, Key: key}
	}
	return f.files.Bind(objectstore.Binding{Over: true}), objects.Address{Namespace: objects.Layer(element), Key: key}
}

func (f *fixture) save(element, key, content string) {
	f.Helper()
	files, address := f.address(element, key)
	if _, err := files.Put(f.Context(), address, objects.Object{Kind: objects.File}, strings.NewReader(content), int64(len(content)), objectstore.PutOptions{}); err != nil {
		f.Fatal(err)
	}
}

func (f *fixture) remove(element, key string) {
	f.Helper()
	files, address := f.address(element, key)
	if err := files.Delete(f.Context(), address, objects.Condition{}); err != nil {
		f.Fatal(err)
	}
}

// names follows a list to its end.
func (f *fixture) names(query layers.Query) (names []string) {
	f.Helper()
	for {
		page, err := f.layers.List(context.WithoutCancel(f.Context()), query)
		if err != nil {
			f.Fatal(err)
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

func TestLayersSumUpMemoriesAndFiles(t *testing.T) {
	f := setup(t)
	f.remember("", "a", "first")
	f.remember("", "b", "first")
	f.save("", "plan", "one")
	f.save("", "old", "old")

	f.remember("ticket/one", "a", "first")
	f.remember("ticket/one", "c", "first")
	f.forget("ticket/one", "b")
	f.save("ticket/one", "plan", "adapted")
	f.save("ticket/one", "report", "own")
	f.remove("ticket/one", "old")

	f.remember("ticket/two", "a", "first")
	f.save("epic/one", "plan", "epic")
	f.remember("epic/two", "own", "first")
	f.forget("epic/two", "own")
	f.remember("", "a", "changed")
	f.save("", "plan", "two")
	f.exec("INSERT INTO closed VALUES('ticket/two')")

	page, err := f.layers.List(t.Context(), layers.Query{ElementType: "ticket", Limit: 1})
	if err != nil || len(page.Items) != 1 || page.Next == "" {
		t.Fatalf("layers: %+v %v", page, err)
	}
	first := page.Items[0]
	want := layers.Layer{Element: "ticket/one", Memories: 2, Files: 2, Hidden: 2, Stale: 2, UpdatedAt: first.UpdatedAt}
	if first != want || first.UpdatedAt.IsZero() {
		t.Errorf("layer: %+v, want %+v", first, want)
	}
	if page, err = f.layers.List(t.Context(), layers.Query{Prefix: "p", ElementType: "ticket", Limit: 5}); err != nil || len(page.Items) != 1 || page.Items[0].Files != 1 || page.Items[0].Memories != 0 || page.Items[0].Stale != 1 {
		t.Errorf("layers of a prefix: %+v %v", page.Items, err)
	}
	for name, test := range map[string]struct {
		query layers.Query
		want  []string
	}{
		"by element":     {layers.Query{Limit: 1}, []string{"epic/one", "ticket/one", "ticket/two"}},
		"by change":      {layers.Query{Order: corpusstore.ByUpdated, Limit: 1}, []string{"epic/one", "ticket/two", "ticket/one"}},
		"closed":         {layers.Query{ElementState: "closed", Limit: 5}, []string{"ticket/two"}},
		"open tickets":   {layers.Query{ElementType: "ticket", ElementState: "open", Limit: 5}, []string{"ticket/one"}},
		"changed after":  {layers.Query{UpdatedAfter: first.UpdatedAt, Limit: 5}, []string{"epic/one", "ticket/two"}},
		"by key":         {layers.Query{Prefix: "pl", Limit: 5}, []string{"epic/one", "ticket/one"}},
		"changed before": {layers.Query{UpdatedBefore: first.UpdatedAt, Limit: 5}, nil},
	} {
		if got := f.names(test.query); !slices.Equal(got, test.want) {
			t.Errorf("%s: %v, want %v", name, got, test.want)
		}
	}
	for _, query := range []layers.Query{{}, {Limit: 1, Cursor: "x"}, {Limit: 1, ElementType: "Ticket"}} {
		if _, err := f.layers.List(t.Context(), query); err == nil {
			t.Errorf("accepted %+v", query)
		}
	}
}
