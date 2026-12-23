//go:build integration

package store_test

import (
	"database/sql"
	"encoding/json"
	"io/fs"
	"testing"
	"testing/fstest"

	"code.kilantis.com/ordos/internal/access"
	authstore "code.kilantis.com/ordos/internal/access/store"
	"code.kilantis.com/ordos/internal/db"
)

func TestMergedPermissionsMigration(t *testing.T) {
	ctx := t.Context()
	database, err := db.Memory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	name, schema, err := authstore.Schema("ordos_")
	if err != nil {
		t.Fatal(err)
	}
	migrateThrough(t, database, name, schema, "0005-service-public-id.sql")
	err = database.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO ordos_auth_custom_roles(name,permissions,created,updated) VALUES
			('editor','["definitions.workflows.list","definitions.drafts.validate","runs.get","definitions.triggers.get","definitions.drafts.update","project.objects.rename"]',0,0),
			('assigner','["iam.bindings.principals.get","iam.bindings.roles.update","iam.bindings.replaceAll"]',0,0),
			('reader','["runs.list","runs.get"]',0,0)`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	migrateThrough(t, database, name, schema, "0006-merge-permissions.sql")
	want := map[string]string{
		"editor":   `["definitions.get","definitions.drafts.update","runs.get","project.objects.update"]`,
		"assigner": `["iam.bindings.get","iam.bindings.update"]`,
		"reader":   `["runs.list","runs.get"]`,
	}
	err = database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT name,permissions FROM ordos_auth_custom_roles ORDER BY name`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var role, permissions string
			if err := rows.Scan(&role, &permissions); err != nil {
				return err
			}
			if permissions != want[role] {
				t.Errorf("%s permissions = %s, want %s", role, permissions, want[role])
			}
			var parsed []access.Permission
			if err := json.Unmarshal([]byte(permissions), &parsed); err != nil {
				return err
			}
			for _, permission := range parsed {
				if !permission.Valid() {
					t.Errorf("%s keeps unknown permission %s", role, permission)
				}
			}
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
}

// migrateThrough applies the schema files up to and including last.
func migrateThrough(t *testing.T, database *db.Database, name string, schema fs.FS, last string) {
	t.Helper()
	files := fstest.MapFS{}
	err := fs.WalkDir(schema, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || entry.Name() > last {
			return err
		}
		data, err := fs.ReadFile(schema, path)
		if err != nil {
			return err
		}
		files[path] = &fstest.MapFile{Data: data}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(t.Context(), name, files); err != nil {
		t.Fatal(err)
	}
}
