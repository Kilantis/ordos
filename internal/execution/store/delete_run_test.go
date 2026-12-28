//go:build integration

package store_test

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/execution/protocol"
	executionstore "code.kilantis.com/ordos/internal/execution/store"
)

func TestDeleteRun_RemovesBoundAttemptsMissingFromCaller(t *testing.T) {
	database := openTestDatabase(t, filepath.Join(t.TempDir(), "ordos.db"))
	store, err := executionstore.New(database, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, attempt := range []struct{ id, run string }{{"listed", "target"}, {"omitted", "target"}, {"unbound", ""}, {"preserved", "other"}} {
		if attempt.run != "" {
			if err := store.BindRun(t.Context(), attempt.id, attempt.run, 1<<20); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := store.Log(attempt.id).Add(t.Context(), logBatch(1, 1, "output")); err != nil {
			t.Fatal(err)
		}
		if _, err := store.IssueRefresh(t.Context(), attempt.id, began); err != nil {
			t.Fatal(err)
		}
		if _, err := store.CaptureWorkerSettings(t.Context(), attempt.id, executionstore.WorkerSettings{LogFlushInterval: time.Second, MaxRetryDelay: time.Second, CleanupTimeout: time.Second}); err != nil {
			t.Fatal(err)
		}
		report := protocol.UsageReport{ID: "0123456789abcdef0123456789abcdef", Usage: protocol.Usage{Tokens: &protocol.TokenUsage{Model: "model", Counts: map[string]int64{"input": 1}}}}
		if err := store.RecordUsage(t.Context(), attempt.id, report, true, 1<<20); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := database.Write(t.Context(), func(tx *sql.Tx) error {
			return store.DeleteRunTx(t.Context(), tx, "target", []string{"listed", "unbound"})
		}); err != nil {
			t.Fatal(err)
		}
		if err := database.Read(t.Context(), func(tx *sql.Tx) error {
			for _, table := range []string{"job_log", "job_progress", "job_usage", "job_refresh_tokens", "worker_settings"} {
				var count int
				if err := tx.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM "+table+" WHERE job_run != 'preserved'").Scan(&count); err != nil {
					return err
				}
				if count != 0 {
					t.Errorf("%s retains %d rows for deleted attempts", table, count)
				}
				if err := tx.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM "+table+" WHERE job_run = 'preserved'").Scan(&count); err != nil {
					return err
				}
				if count != 1 {
					t.Errorf("%s preserved rows = %d, want 1", table, count)
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}
