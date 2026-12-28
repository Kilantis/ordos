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

func TestParametersStorePlainTextAndRefuseInvalidValues(t *testing.T) {
	vault, database := testVault(t)
	ctx := t.Context()
	if err := vault.PutParameter(ctx, "region", "eu-west\nsecond line", "alice", true); err != nil {
		t.Fatal(err)
	}
	// An empty value is a legitimate configuration choice.
	if err := vault.PutParameter(ctx, "suffix", "", "alice", true); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, value string }{
		{"", "value"},
		{" padded ", "value"},
		{strings.Repeat("n", 201), "value"},
		{"binary", "has\x00nul"},
		{"large", strings.Repeat("x", (64<<10)+1)},
	} {
		if err := vault.PutParameter(ctx, tc.name, tc.value, "alice", true); !errors.Is(err, access.ErrInvalidParameter) {
			t.Fatalf("accepted %q: %v", tc.name, err)
		}
	}
	if err := database.Read(ctx, func(tx *sql.Tx) error {
		var value string
		if err := tx.QueryRowContext(ctx, "SELECT value FROM test_auth_parameters WHERE name='region'").Scan(&value); err != nil {
			return err
		}
		if value != "eu-west\nsecond line" {
			t.Fatalf("stored value=%q", value)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	parameter, err := vault.GetParameter(ctx, "region")
	if err != nil || parameter.Value != "eu-west\nsecond line" || parameter.UpdatedAt.IsZero() {
		t.Fatalf("read=%+v %v", parameter, err)
	}
	if _, err := vault.GetParameter(ctx, "absent"); !errors.Is(err, access.ErrNoParameter) {
		t.Fatalf("missing parameter=%v", err)
	}
	// The filter matches a literal substring, not a pattern.
	items, err := vault.ListParameters(ctx, access.CredentialQuery{Limit: 50, Filter: "gio"})
	if err != nil || len(items) != 1 || items[0].Name != "region" {
		t.Fatalf("filtered=%v %v", items, err)
	}
	if items, err = vault.ListParameters(ctx, access.CredentialQuery{Limit: 50, Filter: "%"}); err != nil || len(items) != 0 {
		t.Fatalf("wildcard filter=%v %v", items, err)
	}
	vault.SetParameterDeleteCheck(func(context.Context, *sql.Tx, string) error { return access.ErrParameterInUse })
	if err := vault.DeleteParameter(ctx, "region", "alice"); !errors.Is(err, access.ErrParameterInUse) {
		t.Fatalf("referenced delete=%v", err)
	}
	vault.SetParameterDeleteCheck(nil)
	if err := vault.DeleteParameter(ctx, "region", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := vault.DeleteParameter(ctx, "region", "alice"); !errors.Is(err, access.ErrNoParameter) {
		t.Fatalf("second delete=%v", err)
	}
	// Parameter changes stay out of the secret audit trail.
	audit, err := vault.ListAudit(ctx, access.AuditQuery{Limit: 10})
	if err != nil || len(audit) != 0 {
		t.Fatalf("audit=%v %v", audit, err)
	}
}

func TestParameters_AllowMissing(t *testing.T) {
	vault, _ := testVault(t)
	ctx := t.Context()
	if err := vault.PutParameter(ctx, "new-parameter", "value", "alice", false); !errors.Is(err, access.ErrNoParameter) {
		t.Fatalf("put without allowMissing = %v, want ErrNoParameter", err)
	}
	if err := vault.PutParameter(ctx, "new-parameter", "value", "alice", true); err != nil {
		t.Fatalf("put with allowMissing: %v", err)
	}
	if err := vault.PutParameter(ctx, "new-parameter", "rotated", "alice", false); err != nil {
		t.Fatalf("put to an existing parameter without allowMissing: %v", err)
	}
}

func TestAttemptCaptureIsAtomicAcrossSecretsAndParameters(t *testing.T) {
	vault, database := testVault(t)
	ctx := t.Context()
	if err := vault.PutSecret(ctx, "deploy", "original-secret", "alice", true); err != nil {
		t.Fatal(err)
	}
	if err := vault.PutParameter(ctx, "region", "original-region", "alice", true); err != nil {
		t.Fatal(err)
	}
	// A missing parameter must leave no half-captured attempt behind.
	if _, err := vault.CaptureAttemptValues(ctx, "attempt", []string{"deploy"}, []string{"absent"}); err == nil {
		t.Fatal("capture accepted a missing parameter")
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
	if err != nil || captured.Secrets["deploy"] != "original-secret" || captured.Parameters["region"] != "original-region" {
		t.Fatalf("capture=%+v %v", captured, err)
	}
	if err := vault.PutParameter(ctx, "region", "rotated-region", "alice", false); err != nil {
		t.Fatal(err)
	}
	replayed, err := vault.CaptureAttemptValues(ctx, "attempt", []string{"deploy"}, []string{"region"})
	if err != nil || replayed.Parameters["region"] != "original-region" {
		t.Fatalf("relaunch=%+v %v", replayed, err)
	}
	next, err := vault.CaptureAttemptValues(ctx, "later-attempt", nil, []string{"region"})
	if err != nil || next.Parameters["region"] != "rotated-region" {
		t.Fatalf("later attempt=%+v %v", next, err)
	}
	if err := vault.DeleteAttemptValues(ctx, []string{"attempt", "later-attempt", "never-captured"}); err != nil {
		t.Fatal(err)
	}
	if err := database.Read(ctx, func(tx *sql.Tx) error {
		var rows int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM test_auth_attempt_parameters").Scan(&rows); err != nil {
			return err
		}
		if rows != 0 {
			t.Fatalf("cleanup left %d captured parameter rows", rows)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
