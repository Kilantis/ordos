//go:build integration

package store_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	authstore "code.kilantis.com/ordos/internal/access/store"
	"code.kilantis.com/ordos/internal/db"
)

var (
	formerMaster = bytes.Repeat([]byte{1}, 32)
	nextMaster   = bytes.Repeat([]byte{2}, 32)
)

func openVault(t *testing.T, database *db.Database, master []byte) *authstore.Vault {
	t.Helper()
	v, err := authstore.NewVault(database, "test_", master)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// ciphertexts reads every table that has a ciphertext column from the schema,
// so a new encrypted table fails these tests until the replacement covers it.
func ciphertexts(t *testing.T, database *db.Database) map[string]string {
	t.Helper()
	values := map[string]string{}
	err := database.Read(t.Context(), func(tx *sql.Tx) error {
		tables := map[string]string{}
		rows, err := tx.QueryContext(t.Context(), `SELECT m.name, k.name FROM sqlite_master m
			JOIN pragma_table_info(m.name) c ON c.name = 'ciphertext'
			JOIN pragma_table_info(m.name) k ON k.pk = 1
			WHERE m.type = 'table'`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var table, key string
			if err := rows.Scan(&table, &key); err != nil {
				return err
			}
			tables[table] = key
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for table, key := range tables {
			before := len(values)
			if err := readCiphertexts(t.Context(), tx, table, key, values); err != nil {
				return err
			}
			if len(values) == before {
				t.Errorf("%s holds no encrypted value: store one in fillVault", table)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return values
}

func readCiphertexts(ctx context.Context, tx *sql.Tx, table, key string, values map[string]string) error {
	rows, err := tx.QueryContext(ctx, "SELECT "+key+",ciphertext FROM "+table)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, ciphertext string
		if err := rows.Scan(&id, &ciphertext); err != nil {
			return err
		}
		values[table+" "+id] = ciphertext
	}
	return rows.Err()
}

// fillVault stores every kind of encrypted value, including a retired signing
// key and more secrets than one page of the replacement.
func fillVault(t *testing.T, v *authstore.Vault) {
	t.Helper()
	ctx := t.Context()
	for index := range 205 {
		if err := v.PutSecret(ctx, fmt.Sprintf("secret-%03d", index), fmt.Sprintf("value-%d", index), true); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := v.CaptureAttemptValues(ctx, "attempt", []string{"secret-007"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := v.PutRegistry(ctx, "registry.example", "robot", "registry-password", true); err != nil {
		t.Fatal(err)
	}
	if err := v.EnsureSigningKey(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := v.RotateSigningKey(ctx); err != nil {
		t.Fatal(err)
	}
	if err := v.EnsureWorkloadKey(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestReplaceMasterKey_ReencryptsEveryCredential(t *testing.T) {
	_, database := authStore(t)
	ctx := t.Context()
	former := openVault(t, database, formerMaster)
	fillVault(t, former)
	before := ciphertexts(t, database)
	metadata, err := former.ListSecrets(ctx, access.CredentialQuery{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	active, signingKeys, err := former.SigningKeys(ctx)
	if err != nil {
		t.Fatal(err)
	}

	next := openVault(t, database, nextMaster)
	replaced, err := next.ReplaceMasterKey(ctx, formerMaster)
	if err != nil || replaced != len(before) {
		t.Fatalf("replaced %d of %d values: %v", replaced, len(before), err)
	}
	after := ciphertexts(t, database)
	if len(after) != len(before) {
		t.Fatalf("%d values, want %d", len(after), len(before))
	}
	for id, ciphertext := range after {
		if ciphertext == before[id] {
			t.Errorf("%s keeps its former ciphertext", id)
		}
	}

	secrets, err := next.ResolveSecrets(ctx)
	if err != nil || len(secrets) != 205 || secrets["secret-204"] != "value-204" {
		t.Fatalf("secrets: %d values, %v", len(secrets), err)
	}
	attempt, err := next.AttemptSecrets(ctx, "attempt")
	if err != nil || attempt["secret-007"] != "value-7" {
		t.Fatalf("attempt: %v %v", attempt, err)
	}
	registries, err := next.ResolveRegistries(ctx)
	if err != nil || len(registries) != 1 || registries[0].Password != "registry-password" {
		t.Fatalf("registries: %v %v", registries, err)
	}
	nextActive, nextKeys, err := next.SigningKeys(ctx)
	if err != nil || nextActive != active || !reflect.DeepEqual(nextKeys, signingKeys) {
		t.Fatalf("signing keys changed: %v", err)
	}
	if _, _, err := next.IssueIdentityToken(ctx, "https://ordos.example", access.Job{Execution: "attempt"}, "audience", time.Now()); err != nil {
		t.Fatalf("workload key: %v", err)
	}
	unchanged, err := next.ListSecrets(ctx, access.CredentialQuery{Limit: 200})
	if err != nil || !reflect.DeepEqual(unchanged, metadata) {
		t.Fatalf("secret metadata changed: %v", err)
	}
	if _, err := former.ResolveSecrets(ctx); !errors.Is(err, authstore.ErrUnreadable) {
		t.Fatalf("the former key still decrypts secrets: %v", err)
	}

	// A restart with both keys still configured changes nothing.
	if replaced, err := next.ReplaceMasterKey(ctx, formerMaster); err != nil || replaced != 0 {
		t.Fatalf("second replacement: %d values, %v", replaced, err)
	}
	if !maps.Equal(ciphertexts(t, database), after) {
		t.Fatal("second replacement rewrote values")
	}
}

func TestReplaceMasterKey_UnreadableCredentialLeavesDatabaseUnchanged(t *testing.T) {
	_, database := authStore(t)
	ctx := t.Context()
	fillVault(t, openVault(t, database, formerMaster))
	// Secrets precede registries, so the failure follows successful updates.
	if err := database.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE test_auth_registries SET ciphertext=zeroblob(64)")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	before := ciphertexts(t, database)
	_, err := openVault(t, database, nextMaster).ReplaceMasterKey(ctx, formerMaster)
	if !errors.Is(err, authstore.ErrUnreadable) || !strings.Contains(err.Error(), `registry "registry.example"`) {
		t.Fatalf("error = %v, want the unreadable registry", err)
	}
	if !maps.Equal(ciphertexts(t, database), before) {
		t.Fatal("failed replacement changed values")
	}
}
