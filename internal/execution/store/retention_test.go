//go:build integration

package store_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"code.kilantis.com/ordos/internal/execution"
	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/execution/store"
)

func recordBytes(t *testing.T, batch protocol.Batch) int64 {
	t.Helper()
	var size int64
	for _, record := range batch.Records {
		data, err := json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		size += int64(len(data) + 1)
	}
	return size
}

func TestRetention_RunBudgetConcurrentAttempts(t *testing.T) {
	database := openTestDatabase(t, filepath.Join(t.TempDir(), "logs.db"))
	logs, err := store.New(database, "")
	if err != nil {
		t.Fatal(err)
	}
	limit := 3 * recordBytes(t, logBatch(1, 1, "abc"))
	for _, id := range []string{"first", "retry"} {
		if err := logs.BindRun(t.Context(), id, "run", limit); err != nil {
			t.Fatal(err)
		}
	}
	start, done := make(chan struct{}), make(chan error, 2)
	for _, id := range []string{"first", "retry"} {
		go func() {
			<-start
			for number := 1; number <= 20; number++ {
				if _, err := logs.Log(id).Add(t.Context(), logBatch(1, number, "abc")); err != nil {
					done <- err
					return
				}
			}
			done <- nil
		}()
	}
	close(start)
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	var total, rows int64
	if err := database.Read(t.Context(), func(tx *sql.Tx) error {
		return tx.QueryRowContext(t.Context(), "SELECT COALESCE(SUM(length(CAST(records AS BLOB))-1),0), COUNT(*) FROM job_log").Scan(&total, &rows)
	}); err != nil {
		t.Fatal(err)
	}
	if total != limit || rows != 3 {
		t.Fatalf("retained bytes=%d rows=%d, want %d/3", total, rows, limit)
	}
	for _, id := range []string{"first", "retry"} {
		page, err := logs.Log(id).ReadPage(t.Context(), 0, 200)
		if err != nil || page.Next != 20 || page.First+len(page.Records) != 20 {
			t.Fatalf("offsets %s=%+v, %v", id, page, err)
		}
	}
}

func TestRetention_PartialBatchReplayRestartAndClosure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logs.db")
	database := openTestDatabase(t, path)
	logs, err := store.New(database, "")
	if err != nil {
		t.Fatal(err)
	}
	batch := logBatch(1, 1, "one")
	batch.Records = append(batch.Records, logBatch(1, 1, "two").Records[0], logBatch(1, 1, "end").Records[0])
	limit := recordBytes(t, logBatch(1, 1, "end"))
	if err := logs.BindRun(t.Context(), "first", "run", limit); err != nil {
		t.Fatal(err)
	}
	if _, err := logs.Log("first").Add(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	page, err := logs.Log("first").ReadPage(t.Context(), 0, 10)
	if err != nil || page.First != 2 || page.Next != 3 || !slices.Equal(texts(page.Records), []string{"end"}) {
		t.Fatalf("partial batch page=%+v %v", page, err)
	}
	if err := logs.Log("first").Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := logs.BindRun(t.Context(), "first", "run", 1); err != nil {
		t.Fatal(err)
	}
	page, err = logs.Log("first").ReadPage(t.Context(), 0, 10)
	if err != nil || page.First != 2 || len(page.Records) != 1 {
		t.Fatalf("closed rebind trimmed archive source: %+v %v", page, err)
	}
	if err := logs.BindRun(t.Context(), "second", "run", limit); err != nil {
		t.Fatal(err)
	}
	if _, err := logs.Log("second").Add(t.Context(), logBatch(1, 1, "new")); err != nil {
		t.Fatal(err)
	}
	// The closed attempt is evicted by another job; restarting and replaying
	// its original batch must not resurrect the old payload.
	reopened, err := store.New(openTestDatabase(t, path), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := reopened.BindRun(t.Context(), "first", "run", limit); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.Log("first").Add(t.Context(), batch); err != nil {
		t.Fatalf("replay after close: %v", err)
	}
	page, err = reopened.Log("first").ReadPage(t.Context(), 0, 10)
	if err != nil || page.First != 3 || page.Next != 3 || len(page.Records) != 0 || !page.Closed {
		t.Fatalf("evicted page=%+v %v", page, err)
	}
	if _, err := reopened.Log("first").Add(t.Context(), logBatch(1, 2, "bad")); !errors.Is(err, execution.ErrLogClosed) {
		t.Fatalf("closed new batch=%v", err)
	}
	if _, err := reopened.Log("second").Add(t.Context(), logBatch(1, 3, "gap")); !errors.Is(err, store.ErrBatchOrder) {
		t.Fatalf("batch gap=%v", err)
	}
	if closed, err := reopened.Log("first").IsClosed(t.Context()); err != nil || !closed {
		t.Fatalf("closure=%v %v", closed, err)
	}
	if runs, err := reopened.PendingArchiveRuns(t.Context(), "", 1); err != nil || !slices.Equal(runs, []string{"run"}) {
		t.Fatalf("pending=%v %v", runs, err)
	}
	if runs, err := reopened.PendingArchiveRuns(t.Context(), "run", 1); err != nil || len(runs) != 0 {
		t.Fatalf("pending cursor=%v %v", runs, err)
	}
}

func TestRetention_EncodedUTF8BudgetAndLegacyBinding(t *testing.T) {
	database := openTestDatabase(t, filepath.Join(t.TempDir(), "logs.db"))
	logs, err := store.New(database, "")
	if err != nil {
		t.Fatal(err)
	}
	batch := logBatch(1, 1, "été <>&")
	limit := recordBytes(t, batch)
	if _, err := logs.Log("first").Add(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	if err := logs.BindRun(t.Context(), "first", "run", limit); err != nil {
		t.Fatal(err)
	}
	if _, err := logs.Log("first").Add(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	for number := 2; number <= 4; number++ {
		batch.Number = number
		if _, err := logs.Log("first").Add(t.Context(), batch); err != nil {
			t.Fatal(err)
		}
	}
	page, err := logs.Log("first").ReadPage(t.Context(), 1, 10)
	if err != nil || page.First != 3 || page.Next != 4 || len(page.Records) != 1 {
		t.Fatalf("encoded-byte budget=%+v %v", page, err)
	}
	if err := logs.BindRun(t.Context(), "first", "run", limit-1); err != nil {
		t.Fatal(err)
	}
	page, err = logs.Log("first").ReadPage(t.Context(), 0, 10)
	if err != nil || page.First != 4 || page.Next != 4 || len(page.Records) != 0 {
		t.Fatalf("oversize record retained=%+v %v", page, err)
	}
	if err := logs.BindRun(t.Context(), "first", "another", limit); err == nil {
		t.Fatal("accepted run reassignment")
	}
}

func TestRetention_ArchivePreservesFirstOffset(t *testing.T) {
	database := openTestDatabase(t, filepath.Join(t.TempDir(), "logs.db"))
	logs, err := store.New(database, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := logs.BindRun(t.Context(), "first", "run", recordBytes(t, logBatch(1, 1, "1"))); err != nil {
		t.Fatal(err)
	}
	for number := 1; number <= 3; number++ {
		if _, err := logs.Log("first").Add(t.Context(), logBatch(1, number, fmt.Sprint(number))); err != nil {
			t.Fatal(err)
		}
	}
	if err := logs.Log("first").MarkArchived(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := logs.Log("first").Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if runs, err := logs.PendingArchiveRuns(t.Context(), "", 10); err != nil || !slices.Equal(runs, []string{"run"}) {
		t.Fatalf("archived rows need cleanup: %v %v", runs, err)
	}
	if err := logs.Log("first").DeleteRecords(t.Context()); err != nil {
		t.Fatal(err)
	}
	if runs, err := logs.PendingArchiveRuns(t.Context(), "", 10); err != nil || len(runs) != 0 {
		t.Fatalf("clean archive remained pending: %v %v", runs, err)
	}
	page, err := logs.Log("first").ReadPage(t.Context(), 0, 10)
	if err != nil || !page.LogArchived || page.First != 2 || page.Next != 2 {
		t.Fatalf("archived offsets=%+v %v", page, err)
	}
}
