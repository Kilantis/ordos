//go:build integration

package store_test

import (
	"database/sql"
	"testing"

	authstore "code.kilantis.com/ordos/internal/access/store"
	"code.kilantis.com/ordos/internal/db"
)

func TestReadRolesMigration(t *testing.T) {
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
	migrateThrough(t, database, name, schema, "0006-merge-permissions.sql")
	err = database.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO ordos_auth_custom_roles(name,permissions,created,updated) VALUES
			('assigner','["iam.bindings.get","iam.bindings.update"]',0,0),
			('curator','["iam.roles.update","runs.get"]',0,0),
			('remover','["iam.roles.delete","iam.bindings.update"]',0,0),
			('reader','["runs.list","runs.get"]',0,0)`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	migrateThrough(t, database, name, schema, "0007-read-roles.sql")
	want := map[string]string{
		"assigner": `["iam.bindings.get","iam.bindings.update","iam.roles.list"]`,
		"curator":  `["iam.roles.update","runs.get","iam.roles.list","iam.roles.get"]`,
		"remover":  `["iam.roles.delete","iam.bindings.update","iam.roles.list","iam.roles.get"]`,
		"reader":   `["runs.list","runs.get"]`,
	}
	err = database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT name,permissions FROM ordos_auth_custom_roles`)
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
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
}
