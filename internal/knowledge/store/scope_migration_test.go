//go:build integration

package store_test

import (
	"database/sql"
	"io/fs"
	"path/filepath"
	"slices"
	"testing"
	"testing/fstest"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/knowledge"
	"code.kilantis.com/ordos/internal/knowledge/store"
)

// Entries of the former run and workflow scopes are removed with their
// history; project and element entries remain readable and the vector index
// is rebuilt.
func TestMigrationRemovesRunAndWorkflowScopes(t *testing.T) {
	ctx := t.Context()
	database, err := db.Open(ctx, db.Settings{Path: filepath.Join(t.TempDir(), "knowledge.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	name, schema, err := store.Schema("test_")
	if err != nil {
		t.Fatal(err)
	}
	previous := fstest.MapFS{}
	err = fs.WalkDir(schema, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || entry.Name() >= "0002-drop-run-workflow-scopes.sql" {
			return err
		}
		data, err := fs.ReadFile(schema, path)
		if err != nil {
			return err
		}
		previous[path] = &fstest.MapFile{Data: data}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(ctx, name, previous); err != nil {
		t.Fatal(err)
	}
	s, err := store.New(database, "test_", corpus.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	writer := s.WithActor("run-one", "job")
	former := map[string]string{"run-notes": "run/run-one", "workflow-notes": "workflow/build"}
	for _, key := range []string{"project-notes", "element-notes", "run-notes", "workflow-notes"} {
		scope := corpus.Scope{Kind: corpus.ProjectScope}
		if key != "project-notes" {
			scope = corpus.Scope{Kind: corpus.ElementScope, Type: "intent", ID: key}
		}
		if _, err := writer.Create(ctx, knowledge.Identity{Scope: scope, Key: key}, publication(key, "notes "+key), "job"); err != nil {
			t.Fatal(err)
		}
	}
	// Store the former scopes as servers before the migration wrote them.
	err = database.Write(ctx, func(tx *sql.Tx) error {
		for key, stored := range former {
			for _, table := range []string{"test_entries", "test_mutations", "test_activity"} {
				if _, err := tx.ExecContext(ctx, "UPDATE "+table+" SET scope=? WHERE key=?", stored, key); err != nil {
					return err
				}
			}
		}
		_, err := tx.ExecContext(ctx, "UPDATE test_index SET reset_requested=0")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(ctx, name, schema); err != nil {
		t.Fatal(err)
	}
	operator := knowledge.NewService(s, knowledge.Access{Operator: &knowledge.OperatorRights{List: true, Read: true}}, nil)
	page, err := operator.List(ctx, knowledge.ListQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, item := range page.Items {
		keys = append(keys, item.Key)
	}
	slices.Sort(keys)
	if !slices.Equal(keys, []string{"element-notes", "project-notes"}) {
		t.Fatalf("remaining entries: %v", keys)
	}
	err = database.Read(ctx, func(tx *sql.Tx) error {
		for _, table := range []string{"test_mutations", "test_activity", "test_targets"} {
			var left int
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM "+table+" WHERE entry NOT IN (SELECT id FROM test_entries)").Scan(&left); err != nil {
				return err
			}
			if left != 0 {
				t.Errorf("%s keeps %d rows of removed entries", table, left)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.IndexSnapshot(ctx)
	if err != nil || !snapshot.ResetRequested {
		t.Fatalf("index after migration: %+v, %v", snapshot, err)
	}
}
