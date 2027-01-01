//go:build integration

package store

import (
	"database/sql"
	"path/filepath"
	"testing"

	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/execution/protocol"
)

// Once a reader observes the live branch, committed archival and deletion must
// not remove that reader's page. A second read transaction sees the archive.
func TestReadLivePage_ArchiveCleanupPreservesSnapshot(t *testing.T) {
	database, err := db.Open(t.Context(), db.Settings{Path: filepath.Join(t.TempDir(), "logs.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	name, schema, err := Schema("test_")
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(t.Context(), name, schema); err != nil {
		t.Fatal(err)
	}
	store, err := New(database, "test_")
	if err != nil {
		t.Fatal(err)
	}
	log := store.Log("attempt")
	if _, err := log.Add(t.Context(), protocol.Batch{Attempt: 1, Number: 1, Records: []protocol.Record{{Type: protocol.OutputRecord, Stream: protocol.Out, Text: "retained"}}}); err != nil {
		t.Fatal(err)
	}
	err = database.Read(t.Context(), func(tx *sql.Tx) error {
		// The absent progress row still establishes the transaction snapshot,
		// just as ReadPage's first query does for a worker that has only sent logs.
		var archived bool
		if err := tx.QueryRowContext(t.Context(), "SELECT log_archived FROM test_job_progress WHERE job_run = ?", "attempt").Scan(&archived); err != sql.ErrNoRows {
			t.Fatalf("expected absent progress before archival, got %v", err)
		}
		if err := log.MarkArchived(t.Context()); err != nil {
			return err
		}
		if err := log.DeleteRecords(t.Context()); err != nil {
			return err
		}
		records, err := log.readLivePage(t.Context(), tx, 0, 10)
		if err != nil {
			return err
		}
		if len(records) != 1 || records[0].Text != "retained" {
			t.Errorf("snapshot lost live page after cleanup: %+v", records)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	page, err := log.ReadPage(t.Context(), 0, 10)
	if err != nil || !page.LogArchived || len(page.Records) != 0 {
		t.Fatalf("fresh reader did not select archive: %+v, %v", page, err)
	}
}
