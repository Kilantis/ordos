//go:build integration

package db

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"code.kilantis.com/ordos/internal/db/internal/sqlite"
)

// A dedicated connection must retain the database even if both pools close
// every idle connection; SQLite deletes it when the last connection closes.
func TestMemory_SurvivesEmptyPools(t *testing.T) {
	database, err := Memory(t.Context())
	if err != nil {
		t.Fatalf("opening in-memory database: %v", err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("closing in-memory database: %v", err)
		}
	})
	if err := database.Migrate(t.Context(), "names", fstest.MapFS{
		"0001-names.sql": {Data: []byte("CREATE TABLE names (name TEXT PRIMARY KEY)")},
	}); err != nil {
		t.Fatalf("creating names table: %v", err)
	}

	// Close each pooled connection as soon as its operation finishes.
	database.writing.SetMaxIdleConns(0)
	database.reading.SetMaxIdleConns(0)
	if err := database.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), "INSERT INTO names (name) VALUES ('intents-42-1')")
		return err
	}); err != nil {
		t.Fatalf("inserting name: %v", err)
	}
	if err := database.Read(t.Context(), func(tx *sql.Tx) error { return countRows(t.Context(), tx, "names", new(int)) }); err != nil {
		t.Fatalf("counting names: %v", err)
	}
	if open := database.writing.Stats().OpenConnections + database.reading.Stats().OpenConnections; open != 0 {
		t.Fatalf("pooled connections = %d, want zero before checking retained data", open)
	}

	got := 0
	if err := database.Read(t.Context(), func(tx *sql.Tx) error { return countRows(t.Context(), tx, "names", &got) }); err != nil {
		t.Fatalf("counting names after pooled connections close: %v", err)
	}
	if got != 1 {
		t.Errorf("rows after pooled connections close = %d, want 1", got)
	}
}

// countRows reads the table's row count within the transaction.
func countRows(ctx context.Context, tx *sql.Tx, table string, count *int) error {
	return tx.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(count)
}

// Closing must release every connection so reopening the same name starts empty.
func TestMemory_CloseReleasesDatabase(t *testing.T) {
	database, err := Memory(t.Context())
	if err != nil {
		t.Fatalf("opening in-memory database: %v", err)
	}
	name := database.path
	if err := database.Migrate(t.Context(), "names", fstest.MapFS{
		"0001-names.sql": {Data: []byte("CREATE TABLE names (name TEXT PRIMARY KEY)")},
	}); err != nil {
		t.Fatalf("creating names table: %v", err)
	}

	if err := database.Close(); err != nil {
		t.Fatalf("closing in-memory database: %v", err)
	}

	// Reuse the exact name to detect a leaked retaining connection.
	writing, reading, keeper, err := sqlite.Memory(t.Context(), name, 2, time.Second)
	if err != nil {
		t.Fatalf("reopening database %s: %v", name, err)
	}
	t.Cleanup(func() {
		reading.Close()
		writing.Close()
		keeper.Close()
	})
	var count int
	err = writing.QueryRowContext(t.Context(), "SELECT count(*) FROM names").Scan(&count)
	if err == nil {
		t.Fatalf("reopened database %s still has table names (%d rows)", name, count)
	}
	if !strings.Contains(err.Error(), "names") {
		t.Errorf("querying reopened database %s: %v, want missing names table error", name, err)
	}
}
