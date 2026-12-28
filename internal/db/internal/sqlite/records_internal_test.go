//go:build integration

package sqlite

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "code.kilantis.com/ordos/internal/db/driver"
)

// Duplicate records must not make a migration appear to have run twice.
func TestRecords_DuplicateMigration(t *testing.T) {
	writing := openMigrationDatabase(t)
	record := Record{Name: "0001-runs.sql", Digest: "a-digest"}

	commitTransaction(t, writing, func(tx *sql.Tx) error { return Write(t.Context(), tx, "runs", record, time.Now()) })

	err := transact(t, writing, func(tx *sql.Tx) error { return Write(t.Context(), tx, "runs", record, time.Now()) })
	if err == nil {
		t.Fatalf("duplicate migration record %s accepted", record.Name)
	}
	if !strings.Contains(err.Error(), record.Name) {
		t.Errorf("duplicate migration error = %v, want name %s included", err, record.Name)
	}
}

// Validation needs application order, which may differ from filename order.
func TestRecords_ApplicationOrder(t *testing.T) {
	writing := openMigrationDatabase(t)
	written := []Record{
		{Name: "0002-steps.sql", Digest: "the second"},
		{Name: "0001-runs.sql", Digest: "the first"},
		{Name: "0003-jobs.sql", Digest: "the third"},
	}
	commitTransaction(t, writing, func(tx *sql.Tx) error {
		for _, record := range written {
			if err := Write(t.Context(), tx, "runs", record, time.Now()); err != nil {
				return err
			}
		}
		return nil
	})

	var read []Record
	commitTransaction(t, writing, func(tx *sql.Tx) error {
		var err error
		read, err = Recorded(t.Context(), tx, "runs")
		return err
	})

	var named []string
	for _, record := range read {
		named = append(named, record.Name+" "+record.Digest)
	}
	want := "0002-steps.sql the second, 0001-runs.sql the first, 0003-jobs.sql the third"
	if got := strings.Join(named, ", "); got != want {
		t.Errorf("application order = %s, want %s", got, want)
	}
}

// openMigrationDatabase creates migration tracking and returns the writer pool.
func openMigrationDatabase(t *testing.T) *sql.DB {
	t.Helper()
	writing, reading, err := SQLite.Open(t.Context(), filepath.Join(t.TempDir(), "ordos.db"), 2, 5*time.Second)
	if err != nil {
		t.Fatalf("opening database: %v", err)
	}
	t.Cleanup(func() {
		if err := reading.Close(); err != nil {
			t.Errorf("closing the reading pool: %v", err)
		}
		if err := writing.Close(); err != nil {
			t.Errorf("closing the writing pool: %v", err)
		}
	})
	commitTransaction(t, writing, func(tx *sql.Tx) error { return Prepare(t.Context(), tx) })
	return writing
}

// commitTransaction fails the test if the transaction cannot commit.
func commitTransaction(t *testing.T, writing *sql.DB, do func(*sql.Tx) error) {
	t.Helper()
	if err := transact(t, writing, do); err != nil {
		t.Fatalf("running transaction: %v", err)
	}
}

// transact runs do in a transaction and commits only on success.
func transact(t *testing.T, writing *sql.DB, do func(*sql.Tx) error) error {
	t.Helper()
	tx, err := writing.BeginTx(t.Context(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := do(tx); err != nil {
		return err
	}
	return tx.Commit()
}
