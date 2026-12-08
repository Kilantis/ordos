//go:build integration

package db_test

import (
	"database/sql"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"code.kilantis.com/ordos/internal/db"
)

// Reopening must not reapply migrations or replace existing data.
func TestMigrate_ApplyOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordos.db")
	first := migrated(t, open(t, path))
	first.insertNames(t, "intents-42-1")
	if err := first.db.Close(); err != nil {
		t.Fatalf("closing the database: %v", err)
	}

	again := migrated(t, open(t, path))

	if got, want := again.allNames(t), []string{"intents-42-1"}; !slices.Equal(got, want) {
		t.Errorf("names after repeated migration = %v, want %v", got, want)
	}
}

// A failed batch rolls back both schema changes and tracking records.
func TestMigrate_BatchRollback(t *testing.T) {
	database := open(t, filepath.Join(t.TempDir(), "ordos.db"))

	err := database.Migrate(t.Context(), "names", fstest.MapFS{
		"0001-names.sql":       {Data: []byte("CREATE TABLE names (name TEXT PRIMARY KEY)")},
		"0002-identifiers.sql": {Data: []byte("CREATE TABLE names (name TEXT)")},
	})

	if err == nil {
		t.Fatal("migration batch succeeded despite invalid second file")
	}
	if !strings.Contains(err.Error(), "0002-identifiers.sql") {
		t.Errorf("migration error = %v, want filename 0002-identifiers.sql included", err)
	}
	if got := tables(t, database); len(got) != 0 {
		t.Errorf("tables after failed migration batch = %v, want none", got)
	}

	// With no applied records, correcting the failed batch retries both files.
	if err := database.Migrate(t.Context(), "names", fstest.MapFS{
		"0001-names.sql":       {Data: []byte("CREATE TABLE names (name TEXT PRIMARY KEY)")},
		"0002-identifiers.sql": {Data: []byte("CREATE TABLE identifiers (name TEXT)")},
	}); err != nil {
		t.Fatalf("applying corrected migration batch: %v", err)
	}
}

// A migration file may contain multiple statements.
func TestMigrate_MultipleStatements(t *testing.T) {
	database := open(t, filepath.Join(t.TempDir(), "ordos.db"))

	if err := database.Migrate(t.Context(), "names", fstest.MapFS{"0001-names.sql": {Data: []byte(
		"CREATE TABLE names (name TEXT PRIMARY KEY, state TEXT NOT NULL);\n" +
			"CREATE INDEX names_of_one_state ON names (state, name DESC);\n")}},
	); err != nil {
		t.Fatalf("applying migration with two statements: %v", err)
	}

	if got, want := tables(t, database), []string{"migrations", "names"}; strings.Join(got, ", ") != strings.Join(want, ", ") {
		t.Errorf("tables = %v, want %v", got, want)
	}
	if got := indexes(t, database); len(got) != 1 || got[0] != "names_of_one_state" {
		t.Errorf("indexes = %v, want [names_of_one_state]", got)
	}
}

// Hash validation rejects edits to applied migrations on a later startup.
func TestMigrate_ChangedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordos.db")
	first := migrated(t, open(t, path))
	if err := first.db.Close(); err != nil {
		t.Fatalf("closing the database: %v", err)
	}

	err := open(t, path).Migrate(t.Context(), "names", fstest.MapFS{
		"0001-names.sql": {Data: []byte("CREATE TABLE names (name TEXT PRIMARY KEY, at TEXT)")},
	})

	if err == nil {
		t.Fatal("Migrate accepted a modified previously applied migration")
	}
	for _, expected := range []string{"0001-names.sql", path} {
		if !strings.Contains(err.Error(), expected) {
			t.Errorf("modified migration error = %v, want substring %s", err, expected)
		}
	}
}

// Named schemas maintain independent applied sequences in one database.
func TestMigrate_IndependentSchemas(t *testing.T) {
	database := open(t, filepath.Join(t.TempDir(), "ordos.db"))
	workflows := fstest.MapFS{"0001-workflows.sql": {Data: []byte("CREATE TABLE workflows (name TEXT)")}}
	hooks := fstest.MapFS{"0001-hooks.sql": {Data: []byte("CREATE TABLE received_hooks (name TEXT)")}}

	if err := database.Migrate(t.Context(), "workflows", workflows); err != nil {
		t.Fatalf("applying workflow schema: %v", err)
	}
	if err := database.Migrate(t.Context(), "hooks", hooks); err != nil {
		t.Fatalf("applying hook schema to shared database: %v", err)
	}

	if got, want := tables(t, database), "migrations, received_hooks, workflows"; strings.Join(got, ", ") != want {
		t.Errorf("tables = %v, want %s", got, want)
	}
	// Reapplying validates each schema against its own records.
	for _, schema := range []struct {
		name   string
		schema fstest.MapFS
	}{{"workflows", workflows}, {"hooks", hooks}} {
		if err := database.Migrate(t.Context(), schema.name, schema.schema); err != nil {
			t.Errorf("reapplying schema %s: %v", schema.name, err)
		}
	}
}

// A stable nonempty name is required to track a schema independently.
func TestMigrate_EmptyName(t *testing.T) {
	database := open(t, filepath.Join(t.TempDir(), "ordos.db"))

	err := database.Migrate(t.Context(), "", fstest.MapFS{
		"0001-names.sql": {Data: []byte("CREATE TABLE names (name TEXT)")},
	})

	if err == nil {
		t.Fatal("Migrate accepted an empty schema name")
	}
	if !strings.Contains(err.Error(), "field name") {
		t.Errorf("empty schema name error = %v, want field name included", err)
	}
	if got := tables(t, database); len(got) != 0 {
		t.Errorf("tables after rejected schema name = %v, want none", got)
	}
}

// An empty schema must not create even the migration tracking table.
func TestMigrate_EmptySchema(t *testing.T) {
	database := open(t, filepath.Join(t.TempDir(), "ordos.db"))

	err := database.Migrate(t.Context(), "names", fstest.MapFS{"README.md": {Data: []byte("Schema documentation")}})

	if err != nil {
		t.Fatalf("applying empty schema: %v", err)
	}
	if got := tables(t, database); len(got) != 0 {
		t.Errorf("tables after empty schema = %v, want none", got)
	}
}

// tables returns every table name.
func tables(t *testing.T, database *db.Database) []string {
	t.Helper()
	return schemaObjectNames(t, database, "table")
}

// indexes returns explicitly created indexes, excluding SQLite's internal ones.
func indexes(t *testing.T, database *db.Database) []string {
	t.Helper()
	var named []string
	for _, name := range schemaObjectNames(t, database, "index") {
		if !strings.HasPrefix(name, "sqlite_") {
			named = append(named, name)
		}
	}
	return named
}

// schemaObjectNames lists schema objects of the requested kind by name.
func schemaObjectNames(t *testing.T, database *db.Database, kind string) []string {
	t.Helper()
	var named []string
	err := database.Read(t.Context(), func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(t.Context(),
			"SELECT name FROM sqlite_master WHERE type = ? ORDER BY name", kind)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				return err
			}
			named = append(named, name)
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatalf("reading names: %v", err)
	}
	return named
}
