//go:build integration

package store_test

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	executionstore "code.kilantis.com/ordos/internal/execution/store"
)

func TestUsage_LegacyModelReportsRemainReadableAndDeduplicated(t *testing.T) {
	database := openTestDatabase(t, filepath.Join(t.TempDir(), "ordos.db"))
	const report = `{"id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","model":"model-a","counts":{"input":9007199254740993,"cache-read":0}}`
	if err := database.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), "INSERT INTO job_usage(sequence,job_run,report_id,report) VALUES(7,'execution','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',?)", report)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	store, err := executionstore.New(database, "")
	if err != nil {
		t.Fatal(err)
	}
	items, next, err := store.ListUsage(t.Context(), "execution", 0, 10)
	if err != nil || len(items) != 1 || next != 7 {
		t.Fatalf("page=%+v next=%d err=%v", items, next, err)
	}
	item := items[0]
	if item.Counts != nil || item.Tokens == nil || item.Tokens.Model != "model-a" || item.Tokens.Counts["input"] != 9007199254740993 {
		t.Fatalf("historical report lost model or counts: %+v", item)
	}
	if value, ok := item.Tokens.Counts["cache-read"]; !ok || value != 0 {
		t.Fatal("historical category or explicit zero lost")
	}
	if err := store.RecordUsage(t.Context(), "execution", item, false, 16<<20); err != nil {
		t.Fatalf("identical replay after completion: %v", err)
	}
	item.Tokens.Counts["input"]++
	if err := store.RecordUsage(t.Context(), "execution", item, false, 16<<20); !errors.Is(err, executionstore.ErrUsageConflict) {
		t.Fatalf("changed replay: %v", err)
	}
	remaining, cursor, err := store.ListUsage(t.Context(), "execution", next, 10)
	if err != nil || len(remaining) != 0 || cursor != next {
		t.Fatalf("replay appended report: %+v %d %v", remaining, cursor, err)
	}
}
