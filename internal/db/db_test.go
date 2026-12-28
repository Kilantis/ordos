//go:build integration

package db_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"code.kilantis.com/ordos/internal/db"
	_ "code.kilantis.com/ordos/internal/db/driver"
)

// operationTimeout bounds operations that should proceed without lock contention. Ten
// seconds tolerates slow test hosts while turning a deadlock into a failure.
const operationTimeout = 10 * time.Second

// schema keeps transaction tests focused on a single table of names.
var schema = fstest.MapFS{
	"0001-names.sql": {Data: []byte("CREATE TABLE names (name TEXT PRIMARY KEY)")},
}

// A callback error must roll back every write in its transaction.
func TestDatabase_WriteRollback(t *testing.T) {
	refused := errors.New("repository write failed")
	names := migrated(t, open(t, filepath.Join(t.TempDir(), "ordos.db")))
	names.insertNames(t, "intents-42-1")

	err := names.db.Write(t.Context(), func(tx *sql.Tx) error {
		if err := names.insert(t.Context(), tx, "intents-42-2"); err != nil {
			return err
		}
		return refused
	})

	if err == nil {
		t.Fatal("Write succeeded after its callback returned an error")
	}
	if got, want := names.allNames(t), []string{"intents-42-1"}; !slices.Equal(got, want) {
		t.Errorf("rows after rollback = %v, want pre-transaction rows %v", got, want)
	}
}

// The reader pool sees committed data without waiting for an active writer.
func TestDatabase_ReadDuringWrite(t *testing.T) {
	names := migrated(t, open(t, filepath.Join(t.TempDir(), "ordos.db")))
	names.insertNames(t, "intents-42-1")

	writePending := make(chan struct{})
	release := make(chan struct{})
	released := sync.OnceFunc(func() { close(release) })
	defer released()
	written := make(chan error, 1)
	go func() {
		written <- names.db.Write(t.Context(), func(tx *sql.Tx) error {
			if err := names.insert(t.Context(), tx, "intents-42-2"); err != nil {
				return err
			}
			close(writePending)
			<-release
			return nil
		})
	}()
	select {
	case <-writePending:
	case err := <-written:
		t.Fatalf("writer returned before reaching the transaction checkpoint: %v", err)
	case <-time.After(operationTimeout):
		t.Fatal("writer did not reach the transaction checkpoint")
	}

	reading, stop := context.WithTimeout(t.Context(), operationTimeout)
	defer stop()
	var read []string
	if err := names.db.Read(reading, func(tx *sql.Tx) error {
		var err error
		read, err = names.rows(reading, tx)
		return err
	}); err != nil {
		t.Fatalf("reading during uncommitted write: %v", err)
	}
	released()
	if err := <-written; err != nil {
		t.Fatalf("committing concurrent write: %v", err)
	}

	if want := []string{"intents-42-1"}; !slices.Equal(read, want) {
		t.Errorf("rows during uncommitted write = %v, want %v",
			read, want)
	}
}

// Read-only enforcement must reject changes before they acquire a write lock.
func TestDatabase_ReadCannotWrite(t *testing.T) {
	names := migrated(t, open(t, filepath.Join(t.TempDir(), "ordos.db")))

	err := names.db.Read(t.Context(), func(tx *sql.Tx) error {
		return names.insert(t.Context(), tx, "intents-42-1")
	})

	if err == nil {
		t.Fatal("read-only transaction accepted a write")
	}
	if got := names.allNames(t); len(got) != 0 {
		t.Errorf("rows after rejected read-only write = %v, want none", got)
	}
}

// Concurrent writes serialize through the pool without losing accepted data.
func TestDatabase_ConcurrentWrites(t *testing.T) {
	names := migrated(t, open(t, filepath.Join(t.TempDir(), "ordos.db")))

	const writers = 8
	var writing sync.WaitGroup
	for at := range writers {
		writing.Add(1)
		go func() {
			defer writing.Done()
			run := fmt.Sprintf("intents-42-%d", at)
			if err := names.db.Write(t.Context(), func(tx *sql.Tx) error {
				return names.insert(t.Context(), tx, run)
			}); err != nil {
				t.Errorf("inserting run %s: %v", run, err)
				return
			}
			if err := names.db.Read(t.Context(), func(tx *sql.Tx) error {
				_, err := names.rows(t.Context(), tx)
				return err
			}); err != nil {
				t.Errorf("reading runs after inserting %s: %v", run, err)
			}
		}()
	}
	writing.Wait()

	var want []string
	for at := range writers {
		want = append(want, fmt.Sprintf("intents-42-%d", at))
	}
	slices.Sort(want)
	if got := names.allNames(t); !slices.Equal(got, want) {
		t.Errorf("rows after concurrent writes = %v, want %v", got, want)
	}
}

// A server refuses to open a database it cannot write and identifies the path
// an operator must correct.
func TestDatabase_UnwritablePath(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory write permissions")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatalf("removing write permission from %s: %v", dir, err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Errorf("restoring permissions on %s: %v", dir, err)
		}
	})

	path := filepath.Join(dir, "ordos.db")
	database, err := db.Open(t.Context(), db.Settings{Path: path})

	if err == nil {
		t.Fatalf("Open accepted unwritable directory %s; cleanup error: %v", dir, database.Close())
	}
	if !strings.Contains(err.Error(), path) {
		t.Errorf("unwritable database error = %v, want path %s included", err, path)
	}
}

// Invalid database content must fail during Open and identify the path.
func TestDatabase_InvalidFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordos.db")
	// Use an invalid header: SQLite initializes empty files as valid databases.
	if err := os.WriteFile(path, []byte("invalid SQLite header\n"), 0o600); err != nil {
		t.Fatalf("writing %s: %v", path, err)
	}

	database, err := db.Open(t.Context(), db.Settings{Path: path})

	if err == nil {
		t.Fatalf("Open accepted invalid SQLite file %s; cleanup error: %v", path, database.Close())
	}
	if !strings.Contains(err.Error(), path) {
		t.Errorf("invalid database error = %v, want path %s included", err, path)
	}
}

// open opens the database at path and registers cleanup. Callers may close the
// database before cleanup runs.
func open(t *testing.T, path string) *db.Database {
	t.Helper()
	database, err := db.Open(t.Context(), db.Settings{Path: path})
	if err != nil {
		t.Fatalf("opening database %s: %v", path, err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil && !errors.Is(err, sql.ErrConnDone) {
			t.Errorf("closing the database %s: %v", path, err)
		}
	})
	return database
}

// table provides test operations on a named table in a database.
type table struct {
	db   *db.Database
	name string
}

// migrated creates the transaction-test schema and returns its table.
func migrated(t *testing.T, database *db.Database) table {
	t.Helper()
	if err := database.Migrate(t.Context(), "names", schema); err != nil {
		t.Fatalf("creating names table: %v", err)
	}
	return table{db: database, name: "names"}
}

// insert writes one name through the transaction.
func (tb table) insert(ctx context.Context, tx *sql.Tx, name string) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO "+tb.name+" (name) VALUES (?)", name)
	return err
}

// insertNames writes all names in one transaction.
func (tb table) insertNames(t *testing.T, names ...string) {
	t.Helper()
	err := tb.db.Write(t.Context(), func(tx *sql.Tx) error {
		for _, name := range names {
			if err := tb.insert(t.Context(), tx, name); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("inserting names %v: %v", names, err)
	}
}

// allNames returns all stored names in ascending order.
func (tb table) allNames(t *testing.T) []string {
	t.Helper()
	var read []string
	if err := tb.db.Read(t.Context(), func(tx *sql.Tx) error {
		var err error
		read, err = tb.rows(t.Context(), tx)
		return err
	}); err != nil {
		t.Fatalf("reading names: %v", err)
	}
	return read
}

// rows returns every name the transaction can see, in order.
func (tb table) rows(ctx context.Context, tx *sql.Tx) ([]string, error) {
	found, err := tx.QueryContext(ctx, "SELECT name FROM "+tb.name+" ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer found.Close()

	var names []string
	for found.Next() {
		var name string
		if err := found.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, found.Err()
}

// Successful rollback preserves the callback error's identity.
func TestDatabase_CallbackErrorIdentity(t *testing.T) {
	names := migrated(t, open(t, filepath.Join(t.TempDir(), "ordos.db")))
	callbackErr := errors.New("repository write failed")

	got := names.db.Write(t.Context(), func(tx *sql.Tx) error { return callbackErr })

	if got != callbackErr {
		t.Errorf("Write error = %#v, want original callback error", got)
	}
}

// Panic rollback must release the sole writer connection or all later writes block.
func TestDatabase_PanicRollback(t *testing.T) {
	names := migrated(t, open(t, filepath.Join(t.TempDir(), "ordos.db")))

	func() {
		defer func() {
			if recover() == nil {
				t.Error("Write did not propagate the callback panic")
			}
		}()
		_ = names.db.Write(t.Context(), func(tx *sql.Tx) error {
			if err := names.insert(t.Context(), tx, "intents-42-1"); err != nil {
				return err
			}
			panic("repository callback panicked")
		})
	}()

	writing, stop := context.WithTimeout(t.Context(), operationTimeout)
	defer stop()
	if err := names.db.Write(writing, func(tx *sql.Tx) error {
		return names.insert(writing, tx, "intents-42-2")
	}); err != nil {
		t.Fatalf("writing after panic rollback: %v", err)
	}
	if got, want := names.allNames(t), []string{"intents-42-2"}; !slices.Equal(got, want) {
		t.Errorf("rows after panic rollback and subsequent write = %v, want %v", got, want)
	}
}

// Queries in one transaction retain a snapshot despite intervening commits.
func TestDatabase_ReadSnapshot(t *testing.T) {
	names := migrated(t, open(t, filepath.Join(t.TempDir(), "ordos.db")))
	names.insertNames(t, "intents-42-1")

	var first, second []string
	err := names.db.Read(t.Context(), func(tx *sql.Tx) error {
		var err error
		if first, err = names.rows(t.Context(), tx); err != nil {
			return err
		}
		// Commit from another connection between queries on the same read transaction.
		written := make(chan error, 1)
		go func() {
			written <- names.db.Write(t.Context(), func(tx *sql.Tx) error {
				return names.insert(t.Context(), tx, "intents-42-2")
			})
		}()
		if err := <-written; err != nil {
			return err
		}
		second, err = names.rows(t.Context(), tx)
		return err
	})

	if err != nil {
		t.Fatalf("reading snapshot across concurrent commit: %v", err)
	}
	if !slices.Equal(first, second) {
		t.Errorf("snapshot changed between queries: %v then %v", first, second)
	}
	if want := []string{"intents-42-1"}; !slices.Equal(first, want) {
		t.Errorf("snapshot before concurrent commit = %v, want %v", first, want)
	}
}
