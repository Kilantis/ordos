//go:build integration

package store_test

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/db"
	_ "code.kilantis.com/ordos/internal/db/driver"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/objects/store"
)

func setup(t *testing.T) (*store.Store, *db.Database) {
	s, database, _ := setupFiles(t)
	return s, database
}

func setupFiles(t *testing.T) (*store.Store, *db.Database, *blobstore.Files) {
	t.Helper()
	database, err := db.Open(t.Context(), db.Settings{Path: filepath.Join(t.TempDir(), "ordos.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	migrate(t, database)
	bytes, err := blobstore.OnDisk(blobstore.Disk{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bytes.Close() })
	return store.New(database, bytes.Files(), activity.New(database)), database, bytes.Files()
}

func migrate(t *testing.T, database *db.Database) {
	t.Helper()
	for _, schema := range []func() (string, fs.FS, error){activity.Schema, store.Schema} {
		name, files, err := schema()
		if err == nil {
			err = database.Migrate(t.Context(), name, files)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// binding is a job's request on its element's files.
func binding(job string) store.Binding {
	return store.Binding{Caller: activity.Caller{RunID: "run", JobRunID: job, API: activity.Context}, Resource: activity.Files, Over: true}
}

func snapshot(t *testing.T, database *db.Database, s *store.Store, source, destination string) error {
	return database.Write(t.Context(), func(tx *sql.Tx) error { return s.Snapshot(t.Context(), tx, source, destination) })
}

func freeze(t *testing.T, database *db.Database, s *store.Store, namespace string) error {
	return database.Write(t.Context(), func(tx *sql.Tx) error { return s.Freeze(t.Context(), tx, namespace) })
}

func removeNamespace(t *testing.T, database *db.Database, s *store.Store, namespace string) error {
	return database.Write(t.Context(), func(tx *sql.Tx) error { return s.Remove(t.Context(), tx, namespace) })
}

func put(t *testing.T, s *store.Store, ns, key, content string) objects.Object {
	t.Helper()
	object, err := s.Put(t.Context(), objects.Address{Namespace: ns, Key: key}, objects.Object{Kind: objects.File, Mode: 0o644}, strings.NewReader(content), int64(len(content)), store.PutOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return object
}

func read(t *testing.T, s *store.Store, ns, key string) string {
	t.Helper()
	body, _, err := s.Open(t.Context(), objects.Address{Namespace: ns, Key: key}, "", objects.Range{Length: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	content, err := io.ReadAll(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func TestConditionalWritesAndSnapshots(t *testing.T) {
	s, database := setup(t)
	address := objects.Address{Namespace: "run/one", Key: "plan.md"}
	initial := put(t, s, address.Namespace, address.Key, "old")
	if err := snapshot(t, database, s, address.Namespace, "input/snapshot"); err != nil {
		t.Fatal(err)
	}
	body, _, err := s.Open(t.Context(), address, initial.ETag, objects.Range{Length: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	var wg sync.WaitGroup
	errorsFound := make(chan error, 2)
	for _, value := range []string{"first", "second"} {
		wg.Go(func() {
			_, err := s.Put(t.Context(), address, objects.Object{Kind: objects.File}, strings.NewReader(value), int64(len(value)), store.PutOptions{Condition: objects.Condition{ETag: initial.ETag}})
			errorsFound <- err
		})
	}
	wg.Wait()
	close(errorsFound)
	var successes, conflicts int
	for err := range errorsFound {
		if err == nil {
			successes++
		} else if errors.Is(err, objects.ErrConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("successes=%d conflicts=%d", successes, conflicts)
	}
	old, err := io.ReadAll(body)
	if err != nil || string(old) != "old" {
		t.Fatalf("open reader changed: %q %v", old, err)
	}
	if got := read(t, s, "input/snapshot", address.Key); got != "old" {
		t.Fatalf("snapshot = %q", got)
	}
	if _, _, err := s.Open(t.Context(), address, initial.ETag, objects.Range{Length: -1}); !errors.Is(err, objects.ErrConflict) {
		t.Fatalf("stale read: %v", err)
	}
	if err := s.Delete(t.Context(), address, objects.Condition{ETag: initial.ETag}); !errors.Is(err, objects.ErrConflict) {
		t.Fatalf("stale delete: %v", err)
	}
	if err := s.Delete(t.Context(), address, objects.Condition{}); err != nil {
		t.Fatal(err)
	}
	if got := read(t, s, "input/snapshot", address.Key); got != "old" {
		t.Fatalf("deleted snapshot = %q", got)
	}
	if err := s.Delete(t.Context(), objects.Address{Namespace: "input/snapshot", Key: address.Key}, objects.Condition{}); !errors.Is(err, objects.ErrReadOnly) {
		t.Fatalf("snapshot delete: %v", err)
	}
	if err := snapshot(t, database, s, address.Namespace, "input/snapshot"); !errors.Is(err, objects.ErrConflict) {
		t.Fatalf("snapshot overwrite: %v", err)
	}
}

func TestCreateOnlyAndFailedUpload(t *testing.T) {
	s, _ := setup(t)
	address := objects.Address{Namespace: "files", Key: "notes"}
	initial := put(t, s, address.Namespace, address.Key, "keep")
	if _, err := s.Put(t.Context(), address, objects.Object{}, strings.NewReader("replace"), -1, store.PutOptions{Condition: objects.Condition{Create: true}}); !errors.Is(err, objects.ErrConflict) {
		t.Fatalf("create over existing: %v", err)
	}
	if _, err := s.Put(t.Context(), address, objects.Object{}, strings.NewReader("short"), 20, store.PutOptions{Condition: objects.Condition{ETag: initial.ETag}}); err == nil {
		t.Fatal("short upload accepted")
	}
	if got := read(t, s, address.Namespace, address.Key); got != "keep" {
		t.Fatalf("failed upload replaced content: %q", got)
	}
	newObject := put(t, s, address.Namespace, address.Key, "forced")
	if newObject.ETag == initial.ETag {
		t.Fatal("version reused")
	}
	if err := s.Delete(t.Context(), objects.Address{Namespace: "files", Key: "absent"}, objects.Condition{}); !errors.Is(err, objects.ErrNotFound) {
		t.Fatalf("deletion of nothing: %v", err)
	}
}

func TestLifecycleGuardAtPublication(t *testing.T) {
	s, database := setup(t)
	if err := database.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec("CREATE TABLE lifecycle (active INTEGER); INSERT INTO lifecycle VALUES (1)")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	closed := errors.New("attempt closed")
	guarded := s.Bind(store.Binding{Guard: func(ctx context.Context, tx *sql.Tx) error {
		var active bool
		if err := tx.QueryRowContext(ctx, "SELECT active FROM lifecycle").Scan(&active); err != nil {
			return err
		}
		if !active {
			return closed
		}
		return nil
	}})
	reader := &closingReader{Reader: strings.NewReader("bytes"), close: func() {
		if err := database.Write(t.Context(), func(tx *sql.Tx) error { _, err := tx.Exec("UPDATE lifecycle SET active=0"); return err }); err != nil {
			t.Fatal(err)
		}
	}}
	address := objects.Address{Namespace: "run/one", Key: "late"}
	if _, err := guarded.Put(t.Context(), address, objects.Object{}, reader, -1, store.PutOptions{Condition: objects.Condition{Create: true}}); !errors.Is(err, closed) {
		t.Fatalf("late publication: %v", err)
	}
	if _, err := s.Head(t.Context(), address); !errors.Is(err, objects.ErrNotFound) {
		t.Fatalf("late object exists: %v", err)
	}
}

type closingReader struct {
	io.Reader
	close func()
}

func (r *closingReader) Read(p []byte) (int, error) {
	if r.close != nil {
		r.close()
		r.close = nil
	}
	return r.Reader.Read(p)
}

func TestKeysLinksAndListing(t *testing.T) {
	s, _ := setup(t)
	keys := []string{"toto", "toto/titi", "toto/tree/leaf", "totoro", "Été 2026.md", "../opaque"}
	for _, key := range keys {
		put(t, s, "files", key, key)
	}
	for _, key := range keys {
		if got := read(t, s, "files", key); got != key {
			t.Fatalf("key %q returned %q", key, got)
		}
	}
	link, err := s.Put(t.Context(), objects.Address{Namespace: "files", Key: "link"}, objects.Object{Kind: objects.Symlink, Target: "../../absent", Mode: 0o777}, nil, 0, store.PutOptions{Condition: objects.Condition{Create: true}})
	if err != nil {
		t.Fatal(err)
	}
	if read(t, s, "files", "link") != "../../absent" || link.Size != 12 {
		t.Fatalf("link: %+v", link)
	}
	var names []string
	options := objects.ListOptions{Prefix: "toto", Delimiter: "/", Limit: 1}
	for {
		page, err := s.List(t.Context(), "files", options)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range page.Items {
			names = append(names, item.Key)
		}
		names = append(names, page.Prefixes...)
		if page.Next == "" {
			break
		}
		options.Cursor = page.Next
	}
	if !slices.Equal(names, []string{"toto", "toto/", "totoro"}) {
		t.Fatalf("listing: %v", names)
	}
	body, _, err := s.Open(t.Context(), objects.Address{Namespace: "files", Key: "toto/titi"}, "", objects.Range{Offset: 5, Length: 3})
	if err != nil {
		t.Fatal(err)
	}
	content, err := io.ReadAll(body)
	body.Close()
	if err != nil || string(content) != "tit" {
		t.Fatalf("range: %q %v", content, err)
	}
}

func TestPublishedObjectsSurviveReopen(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "ordos.db")
	bytes, err := blobstore.OnDisk(blobstore.Disk{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer bytes.Close()
	database, err := db.Open(ctx, db.Settings{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	migrate(t, database)
	s := store.New(database, bytes.Files(), activity.New(database))
	original := put(t, s, "files", "plan", "saved")
	if err := snapshot(t, database, s, "files", "input/saved"); err != nil {
		t.Fatal(err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	database, err = db.Open(ctx, db.Settings{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	s = store.New(database, bytes.Files(), activity.New(database))
	object, err := s.Head(ctx, objects.Address{Namespace: "files", Key: "plan"})
	if err != nil || object.ETag != original.ETag {
		t.Fatalf("reopened object: %+v, %v", object, err)
	}
	if got := read(t, s, "input/saved", "plan"); got != "saved" {
		t.Fatalf("reopened snapshot: %q", got)
	}
}

func TestReplacementOfAnObjectDeletedDuringTheUpload(t *testing.T) {
	s, _ := setup(t)
	address := objects.Address{Namespace: "files", Key: "file"}
	original := put(t, s, address.Namespace, address.Key, "old")
	content := &deleteBeforeRead{Reader: strings.NewReader("new"), remove: func() error {
		return s.Delete(t.Context(), address, objects.Condition{})
	}}
	if _, err := s.Put(t.Context(), address, objects.Object{Kind: objects.File}, content, 3, store.PutOptions{Condition: objects.Condition{ETag: original.ETag}}); !errors.Is(err, objects.ErrConflict) {
		t.Fatalf("put: %v; want a conflict", err)
	}
	if _, err := s.Head(t.Context(), address); !errors.Is(err, objects.ErrNotFound) {
		t.Fatalf("deleted object was recreated: %v", err)
	}
}

type deleteBeforeRead struct {
	io.Reader
	remove func() error
}

func (r *deleteBeforeRead) Read(p []byte) (int, error) {
	if r.remove != nil {
		remove := r.remove
		r.remove = nil
		if err := remove(); err != nil {
			return 0, err
		}
	}
	return r.Reader.Read(p)
}

func TestReplacePreservesFrozenDestination(t *testing.T) {
	s, database := setup(t)
	ctx := t.Context()
	put(t, s, "draft", "notes", "original")
	if err := snapshot(t, database, s, "draft", "published"); err != nil {
		t.Fatal(err)
	}
	put(t, s, "draft", "notes", "edited")
	replace := func(source, destination string) error {
		return database.Write(ctx, func(tx *sql.Tx) error { return s.Replace(ctx, tx, source, destination) })
	}
	for _, source := range []string{"draft", "absent"} {
		if err := replace(source, "published"); !errors.Is(err, objects.ErrReadOnly) {
			t.Errorf("replace from %s: %v", source, err)
		}
		if got := read(t, s, "published", "notes"); got != "original" {
			t.Fatalf("snapshot now holds %q", got)
		}
	}
	if err := replace("published", "draft"); err != nil {
		t.Fatal(err)
	}
	if got := read(t, s, "draft", "notes"); got != "original" {
		t.Errorf("restored draft holds %q", got)
	}
}

func TestOpenRefusesATruncatedBlob(t *testing.T) {
	s, _, files := setupFiles(t)
	address := objects.Address{Namespace: "files", Key: "notes"}
	object := put(t, s, address.Namespace, address.Key, "complete")
	if err := files.Write(t.Context(), blobKeyFor(object.ETag), strings.NewReader("part"), 4); err != nil {
		t.Fatal(err)
	}
	if body, _, err := s.Open(t.Context(), address, "", objects.Range{Length: -1}); err == nil {
		body.Close()
		t.Error("opened a truncated blob")
	}
}
