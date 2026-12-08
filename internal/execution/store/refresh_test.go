//go:build integration

package store_test

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	executionstore "code.kilantis.com/ordos/internal/execution/store"
)

func TestRefresh_PersistedScopedSlidingExpirationAndClosure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordos.db")
	database := openTestDatabase(t, path)
	store, err := executionstore.New(database, "")
	if err != nil {
		t.Fatal(err)
	}
	token, err := store.IssueRefresh(t.Context(), "attempt", began)
	if err != nil {
		t.Fatal(err)
	}
	replacement, err := store.IssueRefresh(t.Context(), "attempt", began)
	if err != nil {
		t.Fatal(err)
	}
	if token == replacement {
		t.Fatal("refresh credentials repeated")
	}
	if err := database.Read(t.Context(), func(tx *sql.Tx) error {
		var stored []byte
		hash := sha256.Sum256([]byte(token))
		if err := tx.QueryRowContext(t.Context(), "SELECT token_hash FROM job_refresh_tokens WHERE token_hash = ?", hash[:]).Scan(&stored); err != nil {
			return err
		}
		if !bytes.Equal(stored, hash[:]) {
			t.Fatal("credential hash differs")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	other, err := executionstore.New(openTestDatabase(t, path), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := other.RenewRefresh(t.Context(), "other-attempt", token, began); !errors.Is(err, executionstore.ErrRefreshRefused) {
		t.Fatalf("cross-attempt credential: %v", err)
	}
	if err := other.RenewRefresh(t.Context(), "attempt", token, began.Add(6*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := other.RenewRefresh(t.Context(), "attempt", token, began.Add(12*24*time.Hour)); err != nil {
		t.Fatalf("sliding expiration: %v", err)
	}
	if err := other.RenewRefresh(t.Context(), "attempt", replacement, began.Add(7*24*time.Hour)); !errors.Is(err, executionstore.ErrRefreshRefused) {
		t.Fatalf("inactive credential: %v", err)
	}
	if err := store.Log("attempt").Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := other.RenewRefresh(t.Context(), "attempt", token, began.Add(12*24*time.Hour)); !errors.Is(err, executionstore.ErrRefreshRefused) {
		t.Fatalf("closed log credential: %v", err)
	}
	if _, err := store.IssueRefresh(t.Context(), "attempt", began.Add(12*24*time.Hour)); !errors.Is(err, executionstore.ErrRefreshRefused) {
		t.Fatalf("issued after closure: %v", err)
	}
}
