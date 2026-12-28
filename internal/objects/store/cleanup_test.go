//go:build integration

package store_test

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/objects/store"
)

func collect(t *testing.T, s *store.Store) int {
	t.Helper()
	removed := 0
	for range 3 {
		n, err := s.CollectUnused(t.Context(), 100)
		if err != nil {
			t.Fatal(err)
		}
		removed += n
	}
	return removed
}

func TestCollectionPinsOpenReadersAndSnapshots(t *testing.T) {
	s, database, _ := setupFiles(t)
	address := objects.Address{Namespace: "files", Key: "file"}
	object := put(t, s, address.Namespace, address.Key, "pinned")
	body, _, err := s.Open(t.Context(), address, object.ETag, objects.Range{Length: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	if err := snapshot(t, database, s, "files", "input/copy"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(t.Context(), address, objects.Condition{ETag: object.ETag}); err != nil {
		t.Fatal(err)
	}
	if n := collect(t, s); n != 0 {
		t.Fatalf("collected referenced blob: %d", n)
	}
	if err := removeNamespace(t, database, s, "input/copy"); err != nil {
		t.Fatal(err)
	}
	if n := collect(t, s); n != 0 {
		t.Fatalf("collected open reader: %d", n)
	}
	content, err := io.ReadAll(body)
	if err != nil || string(content) != "pinned" {
		t.Fatalf("reader: %q %v", content, err)
	}
	if err := body.Close(); err != nil {
		t.Fatal(err)
	}
	if n := collect(t, s); n != 1 {
		t.Fatalf("unreferenced blob not reclaimed: %d", n)
	}
}

// Exercise lease expiry and orphan rescanning with explicit persisted leases.
// TestCleanupDuringChunkedUpload covers cleanup during a live upload.
func TestCollectionFencesExpiredUploadAndRescansLateBytes(t *testing.T) {
	for _, expire := range []bool{false, true} {
		s, database, files := setupFiles(t)
		blob := "resources/blob/staging/" + "in-flight"
		if err := database.Write(t.Context(), func(tx *sql.Tx) error {
			if _, err := tx.Exec("INSERT INTO ordos_resource_leases(id,expires) VALUES (?,?)", "lease-under-test", time.Now().Add(5*time.Minute).UnixNano()); err != nil {
				return err
			}
			_, err := tx.Exec("INSERT INTO ordos_resource_pins(lease_id,key) VALUES (?,?)", "lease-under-test", blob)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		// A backend can publish bytes before its upload call returns to the server.
		if err := files.Write(t.Context(), blob, strings.NewReader("complete"), 8); err != nil {
			t.Fatal(err)
		}
		if expire {
			if err := database.Write(t.Context(), func(tx *sql.Tx) error { _, err := tx.Exec("UPDATE ordos_resource_leases SET expires=0"); return err }); err != nil {
				t.Fatal(err)
			}
		}
		removed := collect(t, s)
		if !expire && removed != 0 {
			t.Fatal("active upload collected")
		}
		if expire && removed != 1 {
			t.Fatalf("expired upload retained: %d", removed)
		}
		if !expire {
			continue
		}
		if _, _, err := files.Read(t.Context(), blob); !errors.Is(err, blobstore.ErrNotFound) {
			t.Fatalf("expired upload retained: %v", err)
		}
		// A lost remote response can be followed by another late backend completion.
		if err := files.Write(t.Context(), blob, strings.NewReader("late"), 4); err != nil {
			t.Fatal(err)
		}
		if n := collect(t, s); n != 1 {
			t.Fatalf("late orphan was not discovered: %d", n)
		}
	}
}

func TestCollectionResumesCrashClaims(t *testing.T) {
	s, database, files := setupFiles(t)
	blob := "resources/blob/orphan"
	if err := files.Write(t.Context(), blob, strings.NewReader("orphan"), 6); err != nil {
		t.Fatal(err)
	}
	if err := database.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT INTO ordos_resource_deletions(blob) VALUES (?)", blob)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// A new Store has no process-local upload or read ownership information.
	s = store.New(database, files, activity.New(database))
	if n := collect(t, s); n != 1 {
		t.Fatalf("abandoned claim not reclaimed: %d", n)
	}
	var claims int
	if err := database.Read(t.Context(), func(tx *sql.Tx) error {
		return tx.QueryRow("SELECT count(*) FROM ordos_resource_deletions").Scan(&claims)
	}); err != nil {
		t.Fatal(err)
	}
	if claims != 0 {
		t.Fatalf("completed claims retained: %d", claims)
	}
}

func TestCollectionContinuesAfterUndeletableBlob(t *testing.T) {
	_, database, _ := setupFiles(t)
	folder := t.TempDir()
	backend, err := blobstore.OnDisk(blobstore.Disk{Path: folder})
	if err != nil {
		t.Fatal(err)
	}
	defer backend.Close()
	files := backend.Files()
	s := store.New(database, files, activity.New(database))
	bad, good := "resources/blob/a", "resources/blob/b"
	for _, key := range []string{bad, good} {
		if err := files.Write(t.Context(), key, strings.NewReader("x"), 1); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(folder, "files", fmt.Sprintf("%x", sha256.Sum256([]byte(bad))))
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "blocked"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	n, err := s.CollectUnused(t.Context(), 100)
	if err == nil || n != 1 {
		t.Fatalf("removed=%d error=%v", n, err)
	}
	if _, _, err := files.Read(t.Context(), good); !errors.Is(err, blobstore.ErrNotFound) {
		t.Fatal(err)
	}
	var claim string
	if err := database.Read(t.Context(), func(tx *sql.Tx) error { return tx.QueryRow("SELECT blob FROM ordos_resource_deletions").Scan(&claim) }); err != nil || claim != bad {
		t.Fatalf("claim=%q error=%v", claim, err)
	}
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if n := collect(t, s); n != 1 {
		t.Fatalf("retry removed=%d", n)
	}
}
