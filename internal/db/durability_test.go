//go:build integration

package db

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

// Read back settings to confirm the driver applied them. Explicit synchronous
// configuration is tested separately because the driver's FULL default would
// hide an omitted setting here; readback cannot prove crash durability.
func TestDurability_PoolPragmas(t *testing.T) {
	database, err := Open(t.Context(), Settings{Path: filepath.Join(t.TempDir(), "ordos.db")})
	if err != nil {
		t.Fatalf("opening database: %v", err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("closing the database: %v", err)
		}
	})

	for _, tc := range []struct {
		what   string
		pool   *sql.DB
		pragma string
		want   string
	}{
		{what: "concurrent readers and writer", pool: database.writing, pragma: "journal_mode", want: "wal"},
		{what: "foreign-key enforcement", pool: database.writing, pragma: "foreign_keys", want: "1"},
		{what: "read-only connection", pool: database.reading, pragma: "query_only", want: "1"},
	} {
		var got string
		if err := tc.pool.QueryRow("PRAGMA " + tc.pragma).Scan(&got); err != nil {
			t.Fatalf("reading PRAGMA %s: %v", tc.pragma, err)
		}
		if got != tc.want {
			t.Errorf("PRAGMA %s = %q, want %q (%s)", tc.pragma, got, tc.want, tc.what)
		}
	}
}

// Configured limits must reach both pools and the reader pool size.
func TestDurability_ConfiguredSettings(t *testing.T) {
	database, err := Open(t.Context(), Settings{
		Path:    filepath.Join(t.TempDir(), "ordos.db"),
		Readers: 3,
		Wait:    "1s",
	})
	if err != nil {
		t.Fatalf("opening database: %v", err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("closing the database: %v", err)
		}
	})

	for _, tc := range []struct {
		what string
		pool *sql.DB
	}{
		{what: "the writer", pool: database.writing},
		{what: "a reader", pool: database.reading},
	} {
		var got string
		if err := tc.pool.QueryRow("PRAGMA busy_timeout").Scan(&got); err != nil {
			t.Fatalf("reading %s PRAGMA busy_timeout: %v", tc.what, err)
		}
		if got != "1000" {
			t.Errorf("%s busy_timeout = %q, want %q from configuration", tc.what, got, "1000")
		}
	}
	if got := database.reading.Stats().MaxOpenConnections; got != 3 {
		t.Errorf("reader connection limit = %d, want configured limit 3", got)
	}
}

// Extra writers only contend for SQLite's single write lock. Functional tests
// could still pass with several, so verify the pool limit directly.
func TestDurability_SingleWriter(t *testing.T) {
	database, err := Open(t.Context(), Settings{Path: filepath.Join(t.TempDir(), "ordos.db")})
	if err != nil {
		t.Fatalf("opening database: %v", err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("closing the database: %v", err)
		}
	})

	if got := database.writing.Stats().MaxOpenConnections; got != 1 {
		t.Errorf("writer connection limit = %d, want 1", got)
	}
}

// Health requires both pools: a readable database may still be unable to persist work.
func TestDurability_HealthChecksBothPools(t *testing.T) {
	for _, tc := range []struct {
		what   string
		closed func(*Database) *sql.DB
	}{
		{what: "closed writer", closed: func(d *Database) *sql.DB { return d.writing }},
		{what: "closed reader", closed: func(d *Database) *sql.DB { return d.reading }},
	} {
		t.Run(tc.what, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "ordos.db")
			database, err := Open(t.Context(), Settings{Path: path})
			if err != nil {
				t.Fatalf("opening database: %v", err)
			}
			t.Cleanup(func() { database.Close() })
			if err := database.CheckHealth(t.Context()); err != nil {
				t.Fatalf("checking open database health: %v", err)
			}

			if err := tc.closed(database).Close(); err != nil {
				t.Fatalf("closing one pool of the database: %v", err)
			}

			err = database.CheckHealth(t.Context())
			if err == nil {
				t.Fatal("health check succeeded with a closed pool")
			}
			if !strings.Contains(err.Error(), path) {
				t.Errorf("%s: health error %v does not identify path %s", tc.what, err, path)
			}
		})
	}
}
