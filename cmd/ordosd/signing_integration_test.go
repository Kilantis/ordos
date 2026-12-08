//go:build integration

package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	authstore "code.kilantis.com/ordos/internal/access/store"
	"code.kilantis.com/ordos/internal/db"
)

func TestSigningPortConcurrentRotationAndRollback(t *testing.T) {
	ctx := t.Context()
	database, err := db.Memory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	name, files, err := authstore.Schema("test_")
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(ctx, name, files); err != nil {
		t.Fatal(err)
	}
	v, err := authstore.NewVault(database, "test_", bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if err := v.EnsureSigningKey(ctx); err != nil {
		t.Fatal(err)
	}
	active, keys, err := v.SigningKeys(ctx)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := access.NewKeyring(access.HS256, active, keys)
	if err != nil {
		t.Fatal(err)
	}
	p := &signingKeysPort{Vault: v, signer: signer}
	now := time.Now()
	old, err := signer.Issue(access.Job{Execution: "attempt"}, now)
	if err != nil {
		t.Fatal(err)
	}
	var changes sync.WaitGroup
	for range 8 {
		changes.Go(func() {
			if _, err := p.RotateSigningKey(ctx, "operator"); err != nil {
				t.Error(err)
			}
			token, err := signer.Issue(access.Job{Execution: "attempt"}, now)
			if err != nil {
				t.Error(err)
				return
			}
			if _, err := signer.Parse(token, now); err != nil {
				t.Error(err)
			}
		})
	}
	changes.Wait()
	if _, err := signer.Parse(old, now); err != nil {
		t.Fatalf("rotation revoked token=%v", err)
	}
	current, retained, err := v.SigningKeys(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := access.NewKeyring(access.HS256, current, retained)
	if err != nil {
		t.Fatal(err)
	}
	token, err := signer.Issue(access.Job{Execution: "attempt"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.Parse(token, now); err != nil {
		t.Fatalf("memory differs from durable keyring: %v", err)
	}
	if err := p.DeleteSigningKey(ctx, active, "operator", false); !errors.Is(err, access.ErrSigningKeyInUse) {
		t.Fatalf("early removal=%v", err)
	}
	if err := p.DeleteSigningKey(ctx, active, "operator", true); err != nil {
		t.Fatal(err)
	}
	if _, err := signer.Parse(old, now); err == nil {
		t.Fatal("force removal retained old token")
	}
	// A failure loading retained keys must roll back rotation and keep the live
	// signer usable, rather than retiring its key without installing a successor.
	if err := database.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE test_auth_signing_keys SET ciphertext=x'00' WHERE id=?", current)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.RotateSigningKey(ctx, "operator"); err == nil {
		t.Fatal("rotation with unreadable registry succeeded")
	}
	if _, err := signer.Parse(token, now); err != nil {
		t.Fatalf("failed rotation changed signer: %v", err)
	}
	if err := database.Read(ctx, func(tx *sql.Tx) error {
		var stillActive string
		if err := tx.QueryRowContext(ctx, "SELECT id FROM test_auth_signing_keys WHERE retired_at IS NULL").Scan(&stillActive); err != nil {
			return err
		}
		if stillActive != current {
			t.Fatal("failed rotation committed")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := p.RotateSigningKey(cancelled, "operator"); err == nil {
		t.Fatal("cancelled rotation succeeded")
	}
}
