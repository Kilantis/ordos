//go:build integration

package store_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"reflect"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	authstore "code.kilantis.com/ordos/internal/access/store"
)

func TestVaultEncryptsValuesAndPinsAttemptSecrets(t *testing.T) {
	_, database := authStore(t)
	ctx := t.Context()
	master := bytes.Repeat([]byte{1}, 32)
	v, err := authstore.NewVault(database, "test_", master)
	if err != nil {
		t.Fatal(err)
	}
	if err := v.PutSecret(ctx, "deploy", "original-value", true); err != nil {
		t.Fatal(err)
	}
	first, err := v.CaptureAttemptValues(ctx, "attempt", []string{"deploy"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := v.PutSecret(ctx, "deploy", "rotated-value", false); err != nil {
		t.Fatal(err)
	}
	if err := database.Read(ctx, func(tx *sql.Tx) error {
		var sealed []byte
		if err := tx.QueryRowContext(ctx, "SELECT ciphertext FROM test_auth_secrets WHERE key='deploy'").Scan(&sealed); err != nil {
			return err
		}
		if bytes.Contains(sealed, []byte("rotated-value")) {
			t.Fatal("plaintext registry value")
		}
		if err := tx.QueryRowContext(ctx, "SELECT ciphertext FROM test_auth_attempt_secrets WHERE execution_id='attempt'").Scan(&sealed); err != nil {
			return err
		}
		if bytes.Contains(sealed, []byte("original-value")) {
			t.Fatal("plaintext attempt value")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	reopened, err := authstore.NewVault(database, "test_", master)
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := reopened.CaptureAttemptValues(ctx, "attempt", []string{"does-not-exist"}, nil)
	if err != nil || !reflect.DeepEqual(first, replayed) {
		t.Fatalf("relaunch=%v %v", replayed, err)
	}
	current, err := reopened.ResolveSecrets(ctx)
	if err != nil || current["deploy"] != "rotated-value" {
		t.Fatalf("current=%v %v", current, err)
	}
	if err := reopened.DeleteSecret(ctx, "deploy"); err != nil {
		t.Fatal(err)
	}
	pinned, err := reopened.AttemptSecrets(ctx, "attempt")
	if err != nil || pinned["deploy"] != "original-value" {
		t.Fatalf("snapshot=%v %v", pinned, err)
	}
}

func TestSecrets_AllowMissing(t *testing.T) {
	_, database := authStore(t)
	ctx := t.Context()
	v, err := authstore.NewVault(database, "test_", bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if err := v.PutSecret(ctx, "new-secret", "value", false); !errors.Is(err, access.ErrNoSecret) {
		t.Fatalf("put without allowMissing = %v, want ErrNoSecret", err)
	}
	if err := v.PutSecret(ctx, "new-secret", "value", true); err != nil {
		t.Fatalf("put with allowMissing: %v", err)
	}
	if err := v.PutSecret(ctx, "new-secret", "rotated", false); err != nil {
		t.Fatalf("put to an existing secret without allowMissing: %v", err)
	}
}

func TestVaultRejectsWrongMasterSwappedCiphertextAndReferencedDelete(t *testing.T) {
	_, database := authStore(t)
	ctx := t.Context()
	v, err := authstore.NewVault(database, "test_", bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"a", "b"} {
		if err := v.PutSecret(ctx, key, "private-value", true); err != nil {
			t.Fatal(err)
		}
	}
	wrong, err := authstore.NewVault(database, "test_", bytes.Repeat([]byte{2}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wrong.ResolveSecrets(ctx); err == nil {
		t.Fatal("wrong master decrypted values")
	}
	v.SetSecretDeleteCheck(func(context.Context, *sql.Tx, string) error { return access.ErrSecretInUse })
	if err := v.DeleteSecret(ctx, "a"); !errors.Is(err, access.ErrSecretInUse) {
		t.Fatalf("referenced delete=%v", err)
	}
	items, err := v.ListSecrets(ctx, access.CredentialQuery{Limit: 10})
	if err != nil || len(items) != 2 {
		t.Fatalf("delete mutated values=%v %v", items, err)
	}
	if err := database.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE test_auth_secrets SET ciphertext=(SELECT ciphertext FROM test_auth_secrets WHERE key='a') WHERE key='b'")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := v.ResolveSecrets(ctx); err == nil {
		t.Fatal("ciphertext for another key accepted")
	}
}

func TestSigningKeyRotationRetainsThenRevokesJWTs(t *testing.T) {
	_, database := authStore(t)
	ctx := t.Context()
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
	now := time.Now()
	old, err := signer.Issue(access.Job{Execution: "attempt"}, now)
	if err != nil {
		t.Fatal(err)
	}
	var next access.SigningKeyMetadata
	if err := signer.UpdateKeys(func() (string, map[string][]byte, error) {
		var err error
		next, err = v.RotateSigningKey(ctx)
		if err != nil {
			return "", nil, err
		}
		return v.SigningKeys(ctx)
	}); err != nil {
		t.Fatal(err)
	}
	if next.ID == active {
		t.Fatal("rotation retained active key")
	}
	if _, err := signer.Parse(old, now); err != nil {
		t.Fatalf("rotation invalidated unexpired token: %v", err)
	}
	if err := v.DeleteSigningKey(ctx, active, false); !errors.Is(err, access.ErrSigningKeyInUse) {
		t.Fatalf("early removal=%v", err)
	}
	if err := v.DeleteSigningKey(ctx, next.ID, true); !errors.Is(err, access.ErrSigningKeyInUse) {
		t.Fatalf("active force removal=%v", err)
	}
	if err := signer.UpdateKeys(func() (string, map[string][]byte, error) {
		if err := v.DeleteSigningKey(ctx, active, true); err != nil {
			return "", nil, err
		}
		return v.SigningKeys(ctx)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := signer.Parse(old, now); err == nil {
		t.Fatal("revoked key still accepted")
	}
	if err := v.EnsureSigningKey(ctx); err != nil {
		t.Fatal(err)
	}
	current, _, err := v.SigningKeys(ctx)
	if err != nil || current != next.ID {
		t.Fatalf("startup rotated key: %s %v", current, err)
	}
}
