//go:build integration

package store_test

import (
	"database/sql"
	"encoding/hex"
	"errors"
	"io/fs"
	"testing"
	"testing/fstest"

	"code.kilantis.com/ordos/internal/access"
	authstore "code.kilantis.com/ordos/internal/access/store"
	"code.kilantis.com/ordos/internal/db"
)

func TestServicePublicIDSurvivesEditsAndKeyRotation(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	if err := s.CreateIdentity(ctx, access.Identity{ID: "builder", Kind: "service", Enabled: true}, ""); err != nil {
		t.Fatal(err)
	}
	original, err := s.GetIdentity(ctx, "builder", "service")
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := hex.DecodeString(original.PublicID)
	if err != nil || len(decoded) != 16 {
		t.Fatalf("public ID = %q", original.PublicID)
	}
	name := "Build service"
	if err := s.UpdateIdentity(ctx, "builder", "service", access.IdentityPatch{Name: &name}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"old", "new"} {
		_, public, err := access.GenerateServiceCredentials("builder", id)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.PutKey(ctx, "builder", id, public); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.DeleteKey(ctx, "builder", "old"); err != nil {
		t.Fatal(err)
	}
	current, err := s.GetServiceAccountByPublicID(ctx, original.PublicID)
	if err != nil || current.ID != "builder" || current.Name != name || current.PublicID != original.PublicID {
		t.Fatalf("account = %+v, %v", current, err)
	}
	for _, id := range []string{"builder", ""} {
		if _, err := s.GetServiceAccountByPublicID(ctx, id); !errors.Is(err, access.ErrNoIdentity) {
			t.Fatalf("accepted login %q: %v", id, err)
		}
	}
	if err := s.CreateIdentity(ctx, access.Identity{ID: "alice", Kind: "user", Enabled: true}, "administrator password"); err != nil {
		t.Fatal(err)
	}
	user, err := s.GetIdentity(ctx, "alice", "user")
	if err != nil || user.PublicID != "" {
		t.Fatalf("user = %+v, %v", user, err)
	}
	if _, err := s.GetServiceAccountByPublicID(ctx, "alice"); !errors.Is(err, access.ErrNoIdentity) {
		t.Fatalf("accepted user: %v", err)
	}
}

func TestServicePublicIDMigration(t *testing.T) {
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
	previous := fstest.MapFS{}
	err = fs.WalkDir(schema, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || entry.Name() == "0005-service-public-id.sql" {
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
	err = database.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO ordos_auth_identities(id,kind,roles,updated) VALUES ('one','service','[]',0),('two','service','[]',0),('alice','user','[]',0)`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(ctx, name, schema); err != nil {
		t.Fatal(err)
	}
	err = database.Read(ctx, func(tx *sql.Tx) error {
		var distinct, users int
		if err := tx.QueryRowContext(ctx, `SELECT count(DISTINCT public_id) FROM ordos_auth_identities WHERE kind='service' AND length(public_id)=32`).Scan(&distinct); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM ordos_auth_identities WHERE kind='user' AND public_id=''`).Scan(&users); err != nil {
			return err
		}
		if distinct != 2 || users != 1 {
			t.Errorf("service IDs=%d, users without public ID=%d", distinct, users)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
