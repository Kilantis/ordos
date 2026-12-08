//go:build integration

package store_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/db"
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
	name, schema, err := store.Schema()
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(t.Context(), name, schema); err != nil {
		t.Fatal(err)
	}
	bytes, err := blobstore.OnDisk(blobstore.Disk{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bytes.Close() })
	return store.New(database, bytes.Files()), database, bytes.Files()
}

func put(t *testing.T, s *store.Store, ns, key, content string, condition objects.Condition) objects.Object {
	t.Helper()
	object, err := s.Put(t.Context(), objects.Address{Namespace: ns, Key: key}, objects.Object{Kind: objects.File, Mode: 0o644}, strings.NewReader(content), int64(len(content)), condition)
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
	s, _ := setup(t)
	address := objects.Address{Namespace: "run/one", Key: "plan.md"}
	initial := put(t, s, address.Namespace, address.Key, "old", objects.Condition{})
	if err := s.Snapshot(t.Context(), address.Namespace, "input/snapshot"); err != nil {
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
			_, err := s.Put(t.Context(), address, objects.Object{Kind: objects.File}, strings.NewReader(value), int64(len(value)), objects.Condition{ETag: initial.ETag})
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
	if err := s.Delete(t.Context(), address, objects.Condition{Force: true}); err != nil {
		t.Fatal(err)
	}
	if got := read(t, s, "input/snapshot", address.Key); got != "old" {
		t.Fatalf("deleted snapshot = %q", got)
	}
	if err := s.Delete(t.Context(), objects.Address{Namespace: "input/snapshot", Key: address.Key}, objects.Condition{Force: true}); !errors.Is(err, objects.ErrReadOnly) {
		t.Fatalf("snapshot delete: %v", err)
	}
	if err := s.Snapshot(t.Context(), address.Namespace, "input/snapshot"); !errors.Is(err, objects.ErrConflict) {
		t.Fatalf("snapshot overwrite: %v", err)
	}
}

func TestCreateOnlyAndFailedUpload(t *testing.T) {
	s, _ := setup(t)
	address := objects.Address{Namespace: "project", Key: "notes"}
	initial := put(t, s, address.Namespace, address.Key, "keep", objects.Condition{})
	if _, err := s.Put(t.Context(), address, objects.Object{}, strings.NewReader("replace"), -1, objects.Condition{}); !errors.Is(err, objects.ErrConflict) {
		t.Fatalf("create over existing: %v", err)
	}
	if _, err := s.Put(t.Context(), address, objects.Object{}, strings.NewReader("short"), 20, objects.Condition{ETag: initial.ETag}); err == nil {
		t.Fatal("short upload accepted")
	}
	if got := read(t, s, address.Namespace, address.Key); got != "keep" {
		t.Fatalf("failed upload replaced content: %q", got)
	}
	newObject := put(t, s, address.Namespace, address.Key, "forced", objects.Condition{Force: true})
	if newObject.ETag == initial.ETag {
		t.Fatal("version reused")
	}
	if err := s.Delete(t.Context(), address, objects.Condition{}); !errors.Is(err, objects.ErrInvalid) {
		t.Fatalf("unconditional delete: %v", err)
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
	guarded := s.WithGuard(func(ctx context.Context, tx *sql.Tx) error {
		var active bool
		if err := tx.QueryRowContext(ctx, "SELECT active FROM lifecycle").Scan(&active); err != nil {
			return err
		}
		if !active {
			return closed
		}
		return nil
	})
	reader := &closingReader{Reader: strings.NewReader("bytes"), close: func() {
		if err := database.Write(t.Context(), func(tx *sql.Tx) error { _, err := tx.Exec("UPDATE lifecycle SET active=0"); return err }); err != nil {
			t.Fatal(err)
		}
	}}
	address := objects.Address{Namespace: "run/one", Key: "late"}
	if _, err := guarded.Put(t.Context(), address, objects.Object{}, reader, -1, objects.Condition{}); !errors.Is(err, closed) {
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
		put(t, s, "project", key, key, objects.Condition{})
	}
	for _, key := range keys {
		if got := read(t, s, "project", key); got != key {
			t.Fatalf("key %q returned %q", key, got)
		}
	}
	link, err := s.Put(t.Context(), objects.Address{Namespace: "project", Key: "link"}, objects.Object{Kind: objects.Symlink, Target: "../../absent", Mode: 0o777}, nil, 0, objects.Condition{})
	if err != nil {
		t.Fatal(err)
	}
	if read(t, s, "project", "link") != "../../absent" || link.Size != 12 {
		t.Fatalf("link: %+v", link)
	}
	var names []string
	options := objects.ListOptions{Prefix: "toto", Delimiter: "/", Limit: 1}
	for {
		page, err := s.List(t.Context(), "project", options)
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
		if _, err := s.List(t.Context(), "run/another", objects.ListOptions{Prefix: "toto", Delimiter: "/", Limit: 1, Cursor: page.Next}); !errors.Is(err, objects.ErrInvalid) {
			t.Fatalf("foreign cursor: %v", err)
		}
		options.Cursor = page.Next
	}
	if !slices.Equal(names, []string{"toto", "toto/", "totoro"}) {
		t.Fatalf("listing: %v", names)
	}
	body, _, err := s.Open(t.Context(), objects.Address{Namespace: "project", Key: "toto/titi"}, "", objects.Range{Offset: 5, Length: 3})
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
	name, schema, err := store.Schema()
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(ctx, name, schema); err != nil {
		t.Fatal(err)
	}
	s := store.New(database, bytes.Files())
	original := put(t, s, "project", "plan", "saved", objects.Condition{})
	if err := s.Snapshot(ctx, "project", "input/saved"); err != nil {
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
	s = store.New(database, bytes.Files())
	object, err := s.Head(ctx, objects.Address{Namespace: "project", Key: "plan"})
	if err != nil || object.ETag != original.ETag {
		t.Fatalf("reopened object: %+v, %v", object, err)
	}
	if got := read(t, s, "input/saved", "plan"); got != "saved" {
		t.Fatalf("reopened snapshot: %q", got)
	}
}

func TestPutRequiresExistingObject(t *testing.T) {
	s, _ := setup(t)
	address := objects.Address{Namespace: "project", Key: "file"}
	for _, force := range []bool{false, true} {
		t.Run(fmt.Sprint(force), func(t *testing.T) {
			original := put(t, s, address.Namespace, address.Key, "old", objects.Condition{})
			condition := objects.Condition{RequireExisting: true, Force: force}
			if !force {
				condition.ETag = original.ETag
			}
			content := &deleteBeforeRead{Reader: strings.NewReader("new"), remove: func() error {
				return s.Delete(t.Context(), address, objects.Condition{Force: true})
			}}
			_, err := s.Put(t.Context(), address, objects.Object{Kind: objects.File}, content, 3, condition)
			if !errors.Is(err, objects.ErrNotFound) {
				t.Fatalf("put: %v; want not found", err)
			}
			if _, err := s.Head(t.Context(), address); !errors.Is(err, objects.ErrNotFound) {
				t.Fatalf("deleted object was recreated: %v", err)
			}
		})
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
