package db

import (
	"strings"
	"testing"
	"testing/fstest"

	"code.kilantis.com/ordos/internal/db/internal/sqlite"
)

// Only top-level SQL files are migrations, returned in filename order.
func TestMigrate_FileSelectionAndOrder(t *testing.T) {
	migrations, err := readMigrations(fstest.MapFS{
		"0002-steps.sql":  {Data: []byte("CREATE TABLE steps (name TEXT)")},
		"0001-runs.sql":   {Data: []byte("CREATE TABLE runs (name TEXT)")},
		"0010-jobs.sql":   {Data: []byte("CREATE TABLE jobs (name TEXT)")},
		"README.md":       {Data: []byte("Schema documentation")},
		"drafts/next.sql": {Data: []byte("CREATE TABLE nothing (name TEXT)")},
	})

	if err != nil {
		t.Fatalf("reading schema files: %v", err)
	}
	var named []string
	for _, migration := range migrations {
		named = append(named, migration.name)
	}
	want := "0001-runs.sql, 0002-steps.sql, 0010-jobs.sql"
	if got := strings.Join(named, ", "); got != want {
		t.Errorf("migration filenames = %s, want %s", got, want)
	}
}

// Pending migrations are the suffix after the applied prefix.
func TestMigrate_PendingSuffix(t *testing.T) {
	schema := []migration{
		{name: "0001-runs.sql", statements: []byte("CREATE TABLE runs (name TEXT)")},
		{name: "0002-steps.sql", statements: []byte("CREATE TABLE steps (name TEXT)")},
		{name: "0003-jobs.sql", statements: []byte("CREATE TABLE jobs (name TEXT)")},
	}

	for _, tc := range []struct {
		what     string
		recorded []sqlite.Record
		want     string
	}{
		{what: "no applied migrations", want: "0001-runs.sql, 0002-steps.sql, 0003-jobs.sql"},
		{what: "first migration applied", recorded: applied(schema, 1), want: "0002-steps.sql, 0003-jobs.sql"},
		{what: "all migrations applied", recorded: applied(schema, 3), want: ""},
	} {
		t.Run(tc.what, func(t *testing.T) {
			waiting, err := pending("runs", schema, tc.recorded)

			if err != nil {
				t.Fatalf("pending migrations: %v", err)
			}
			var named []string
			for _, migration := range waiting {
				named = append(named, migration.name)
			}
			if got := strings.Join(named, ", "); got != tc.want {
				t.Errorf("pending migrations = %q, want %q", got, tc.want)
			}
		})
	}
}

// Changed or reordered migrations must identify the mismatch and stop startup.
func TestMigrate_AppliedPrefixMismatch(t *testing.T) {
	schema := []migration{
		{name: "0001-runs.sql", statements: []byte("CREATE TABLE runs (name TEXT)")},
		{name: "0002-steps.sql", statements: []byte("CREATE TABLE steps (name TEXT)")},
	}

	for _, tc := range []struct {
		what     string
		schema   []migration
		mentions string
	}{
		{
			what: "modified migration",
			schema: []migration{
				{name: "0001-runs.sql", statements: []byte("CREATE TABLE runs (name TEXT, identifier TEXT)")},
				schema[1],
			},
			mentions: "0001-runs.sql",
		},
		{
			what: "inserted migration",
			schema: []migration{
				{name: "0000-identifiers.sql", statements: []byte("CREATE TABLE identifiers (name TEXT)")},
				schema[0], schema[1],
			},
			mentions: "0000-identifiers.sql",
		},
	} {
		t.Run(tc.what, func(t *testing.T) {
			waiting, err := pending("runs", tc.schema, applied(schema, 2))

			if err == nil {
				t.Fatalf("pending returned %d migrations without error", len(waiting))
			}
			if !strings.Contains(err.Error(), tc.mentions) {
				t.Errorf("error = %v, want mention of %s", err, tc.mentions)
			}
		})
	}
}

// An older server tolerates extra applied migrations during a rolling upgrade.
func TestMigrate_NewerDatabase(t *testing.T) {
	later := []migration{
		{name: "0001-runs.sql", statements: []byte("CREATE TABLE runs (name TEXT)")},
		{name: "0002-steps.sql", statements: []byte("CREATE TABLE steps (name TEXT)")},
	}

	waiting, err := pending("runs", later[:1], applied(later, 2))

	if err != nil {
		t.Fatalf("checking older schema against newer database: %v", err)
	}
	if len(waiting) != 0 {
		t.Errorf("pending migrations = %d, want none for an older schema", len(waiting))
	}
}

// applied builds records for the first count migrations.
func applied(schema []migration, count int) []sqlite.Record {
	var records []sqlite.Record
	for _, migration := range schema[:count] {
		records = append(records, sqlite.Record{Name: migration.name, Digest: digest(migration)})
	}
	return records
}
