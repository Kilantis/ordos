//go:build integration && squo

package squo

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/squo"
)

// memoryStore is a bucket in process memory, kept across opens of the same
// prefix until the process exits.
func memoryStore(t *testing.T) squo.Store {
	return squo.Store{Kind: squo.StoreMemory, Bucket: "ordos", Prefix: strings.ReplaceAll(t.Name(), "/", "-")}
}

func openPools(t *testing.T, dir string, store squo.Store) (writing, reading *sql.DB) {
	t.Helper()
	writing, reading, err := open(context.Background(), dir, store, 2, 5*time.Second)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return writing, reading
}

func closePools(t *testing.T, pools ...*sql.DB) {
	t.Helper()
	for _, pool := range pools {
		if err := pool.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
	}
}

// The reader pool sees the writer's commits, and keeps them after a reopen of
// the directory.
func TestOpen_ReadersSeeCommitsAcrossReopen(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "database")
	store := memoryStore(t)
	writing, reading := openPools(t, dir, store)
	if _, err := writing.Exec("CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	if _, err := writing.Exec("INSERT INTO notes (body) VALUES ('first')"); err != nil {
		t.Fatal(err)
	}
	var body string
	if err := reading.QueryRow("SELECT body FROM notes").Scan(&body); err != nil || body != "first" {
		t.Fatalf("reader got %q, %v; want first", body, err)
	}
	closePools(t, reading, writing)

	writing, reading = openPools(t, dir, store)
	defer closePools(t, reading, writing)
	if err := reading.QueryRow("SELECT body FROM notes").Scan(&body); err != nil || body != "first" {
		t.Fatalf("after reopen, reader got %q, %v; want first", body, err)
	}
}

// Readers refuse writes; the writer enforces foreign keys and reports
// constraint failures with SQLite's extended result codes.
func TestOpen_ConnectionSettings(t *testing.T) {
	writing, reading := openPools(t, filepath.Join(t.TempDir(), "database"), memoryStore(t))
	defer closePools(t, reading, writing)
	for _, statement := range []string{
		"CREATE TABLE parents (id INTEGER PRIMARY KEY)",
		"CREATE TABLE children (parent INTEGER NOT NULL REFERENCES parents (id), name TEXT UNIQUE)",
		"INSERT INTO parents (id) VALUES (1)",
		"INSERT INTO children (parent, name) VALUES (1, 'a')",
	} {
		if _, err := writing.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}

	if _, err := reading.Exec("INSERT INTO parents (id) VALUES (2)"); err == nil {
		t.Error("a reader inserted a row")
	}
	var coded interface{ Code() int }
	_, err := writing.Exec("INSERT INTO children (parent, name) VALUES (1, 'a')")
	if !errors.As(err, &coded) || coded.Code() != 2067 {
		t.Errorf("duplicate name: got %v, want SQLITE_CONSTRAINT_UNIQUE (2067)", err)
	}
	_, err = writing.Exec("INSERT INTO children (parent, name) VALUES (9, 'b')")
	if !errors.As(err, &coded) || coded.Code() != 787 {
		t.Errorf("missing parent: got %v, want SQLITE_CONSTRAINT_FOREIGNKEY (787)", err)
	}
}

func TestPathStyle(t *testing.T) {
	for endpoint, want := range map[string]bool{
		"https://s3.eu-west-3.amazonaws.com": false,
		"http://localhost:9000":              true,
		"https://storage.example.net":        true,
	} {
		if got := pathStyle(endpoint); got != want {
			t.Errorf("pathStyle(%q) = %v, want %v", endpoint, got, want)
		}
	}
}
