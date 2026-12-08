//go:build integration

package db_test

import (
	"database/sql"
	"testing"

	"code.kilantis.com/ordos/internal/db"
)

// Independent Memory calls must not share data through SQLite's named cache.
func TestMemory_Isolation(t *testing.T) {
	first, second := migrated(t, openMemory(t)), migrated(t, openMemory(t))

	first.insertNames(t, "intents-42-1")

	if got := second.allNames(t); len(got) != 0 {
		t.Errorf("second database contains %v after writing to the first, want no rows", got)
	}
}

// Memory enforces the same read-only contract as file databases.
func TestMemory_ReadOnly(t *testing.T) {
	names := migrated(t, openMemory(t))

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

// openMemory opens an in-memory database and registers cleanup.
func openMemory(t *testing.T) *db.Database {
	t.Helper()
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatalf("opening in-memory database: %v", err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("closing in-memory database: %v", err)
		}
	})
	return database
}
