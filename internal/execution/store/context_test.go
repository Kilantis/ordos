//go:build integration

package store_test

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"code.kilantis.com/ordos/internal/corpus"
	executionstore "code.kilantis.com/ordos/internal/execution/store"
)

func TestRunContextCapturedAtomically(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordos.db")
	database := openTestDatabase(t, path)
	s, err := executionstore.New(database, "")
	if err != nil {
		t.Fatal(err)
	}
	original := corpus.Languages{Exchange: "FR-fr", Documentation: "en", Additional: []string{"de"}}
	rollback := errors.New("rollback")
	err = database.Write(t.Context(), func(tx *sql.Tx) error {
		if err := s.CaptureRunContextTx(t.Context(), tx, "rolled-back", original); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	if _, err = s.RunLanguages(t.Context(), "rolled-back"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("context escaped transaction: %v", err)
	}
	if err = database.Write(t.Context(), func(tx *sql.Tx) error { return s.CaptureRunContextTx(t.Context(), tx, "run-one", original) }); err != nil {
		t.Fatal(err)
	}
	if err = database.Write(t.Context(), func(tx *sql.Tx) error {
		return s.CaptureRunContextTx(t.Context(), tx, "run-one", corpus.DefaultLanguages())
	}); err == nil {
		t.Fatal("snapshot overwritten")
	}
	reopened, err := executionstore.New(openTestDatabase(t, path), "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := reopened.RunLanguages(t.Context(), "run-one")
	if err != nil || got.Exchange != "fr-FR" || got.Documentation != "en" || len(got.Additional) != 1 || got.Additional[0] != "de" {
		t.Fatalf("context: %+v %v", got, err)
	}
}
