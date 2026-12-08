//go:build integration

package store_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	authstore "code.kilantis.com/ordos/internal/access/store"
	"code.kilantis.com/ordos/internal/db"
)

func testVault(t *testing.T) (*authstore.Vault, *db.Database) {
	t.Helper()
	_, database := authStore(t)
	vault, err := authstore.NewVault(database, "test_", bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return vault, database
}

func TestVariablesStorePlainTextAndRefuseInvalidValues(t *testing.T) {
	vault, database := testVault(t)
	ctx := t.Context()
	if err := vault.PutVariable(ctx, "region", "eu-west\nsecond line", "alice", true); err != nil {
		t.Fatal(err)
	}
	// An empty value is a legitimate configuration choice.
	if err := vault.PutVariable(ctx, "suffix", "", "alice", true); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, value string }{
		{"", "value"},
		{" padded ", "value"},
		{strings.Repeat("n", 201), "value"},
		{"binary", "has\x00nul"},
		{"large", strings.Repeat("x", (64<<10)+1)},
	} {
		if err := vault.PutVariable(ctx, tc.name, tc.value, "alice", true); !errors.Is(err, access.ErrInvalidVariable) {
			t.Fatalf("accepted %q: %v", tc.name, err)
		}
	}
	if err := database.Read(ctx, func(tx *sql.Tx) error {
		var value string
		if err := tx.QueryRowContext(ctx, "SELECT value FROM test_auth_variables WHERE name='region'").Scan(&value); err != nil {
			return err
		}
		if value != "eu-west\nsecond line" {
			t.Fatalf("stored value=%q", value)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	variable, err := vault.GetVariable(ctx, "region")
	if err != nil || variable.Value != "eu-west\nsecond line" || variable.UpdatedAt.IsZero() {
		t.Fatalf("read=%+v %v", variable, err)
	}
	if _, err := vault.GetVariable(ctx, "absent"); !errors.Is(err, access.ErrNoVariable) {
		t.Fatalf("missing variable=%v", err)
	}
	// The filter matches a literal substring, not a pattern.
	items, err := vault.ListVariables(ctx, access.CredentialQuery{Limit: 50, Filter: "gio"})
	if err != nil || len(items) != 1 || items[0].Name != "region" {
		t.Fatalf("filtered=%v %v", items, err)
	}
	if items, err = vault.ListVariables(ctx, access.CredentialQuery{Limit: 50, Filter: "%"}); err != nil || len(items) != 0 {
		t.Fatalf("wildcard filter=%v %v", items, err)
	}
	vault.SetVariableDeleteCheck(func(context.Context, *sql.Tx, string) error { return access.ErrVariableInUse })
	if err := vault.DeleteVariable(ctx, "region", "alice"); !errors.Is(err, access.ErrVariableInUse) {
		t.Fatalf("referenced delete=%v", err)
	}
	vault.SetVariableDeleteCheck(nil)
	if err := vault.DeleteVariable(ctx, "region", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := vault.DeleteVariable(ctx, "region", "alice"); !errors.Is(err, access.ErrNoVariable) {
		t.Fatalf("second delete=%v", err)
	}
	// Variable changes stay out of the secret audit trail.
	audit, err := vault.ListAudit(ctx, access.AuditQuery{Limit: 10})
	if err != nil || len(audit) != 0 {
		t.Fatalf("audit=%v %v", audit, err)
	}
}

func TestVariables_AllowMissing(t *testing.T) {
	vault, _ := testVault(t)
	ctx := t.Context()
	if err := vault.PutVariable(ctx, "new-variable", "value", "alice", false); !errors.Is(err, access.ErrNoVariable) {
		t.Fatalf("put without allowMissing = %v, want ErrNoVariable", err)
	}
	if err := vault.PutVariable(ctx, "new-variable", "value", "alice", true); err != nil {
		t.Fatalf("put with allowMissing: %v", err)
	}
	if err := vault.PutVariable(ctx, "new-variable", "rotated", "alice", false); err != nil {
		t.Fatalf("put to an existing variable without allowMissing: %v", err)
	}
}

func TestAttemptCaptureIsAtomicAcrossSecretsAndVariables(t *testing.T) {
	vault, database := testVault(t)
	ctx := t.Context()
	if err := vault.PutSecret(ctx, "deploy", "original-secret", "alice", true); err != nil {
		t.Fatal(err)
	}
	if err := vault.PutVariable(ctx, "region", "original-region", "alice", true); err != nil {
		t.Fatal(err)
	}
	// A missing variable must leave no half-captured attempt behind.
	if _, err := vault.CaptureAttemptValues(ctx, "attempt", []string{"deploy"}, []string{"absent"}); err == nil {
		t.Fatal("capture accepted a missing variable")
	}
	if err := database.Read(ctx, func(tx *sql.Tx) error {
		var rows int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM test_auth_attempt_secrets WHERE execution_id='attempt'").Scan(&rows); err != nil {
			return err
		}
		if rows != 0 {
			t.Fatal("failed capture left a secret snapshot")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	captured, err := vault.CaptureAttemptValues(ctx, "attempt", []string{"deploy"}, []string{"region"})
	if err != nil || captured.Secrets["deploy"] != "original-secret" || captured.Variables["region"] != "original-region" {
		t.Fatalf("capture=%+v %v", captured, err)
	}
	if err := vault.PutVariable(ctx, "region", "rotated-region", "alice", false); err != nil {
		t.Fatal(err)
	}
	replayed, err := vault.CaptureAttemptValues(ctx, "attempt", []string{"deploy"}, []string{"region"})
	if err != nil || replayed.Variables["region"] != "original-region" {
		t.Fatalf("relaunch=%+v %v", replayed, err)
	}
	next, err := vault.CaptureAttemptValues(ctx, "later-attempt", nil, []string{"region"})
	if err != nil || next.Variables["region"] != "rotated-region" {
		t.Fatalf("later attempt=%+v %v", next, err)
	}
	if err := vault.DeleteAttemptValues(ctx, []string{"attempt", "later-attempt", "never-captured"}); err != nil {
		t.Fatal(err)
	}
	if err := database.Read(ctx, func(tx *sql.Tx) error {
		var rows int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM test_auth_attempt_variables").Scan(&rows); err != nil {
			return err
		}
		if rows != 0 {
			t.Fatalf("cleanup left %d captured variable rows", rows)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
