//go:build integration

package store_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/execution"
	"code.kilantis.com/ordos/internal/execution/protocol"
	executionstore "code.kilantis.com/ordos/internal/execution/store"
)

// Concurrent uploads can finish in either order. Neither may replace the log
// with rows emptied by the other's cleanup, and both must use the frozen data.
func TestArchive_ConcurrentUploadAfterCleanupPreservesRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordos.db")
	first := openLog(t, openTestDatabase(t, path), "attempt-one")
	second := openLog(t, openTestDatabase(t, path), "attempt-one")
	if _, err := first.Add(t.Context(), logBatch(1, 1, "original output")); err != nil {
		t.Fatal(err)
	}
	store := &archiveSink{started: make(chan struct{}), release: make(chan struct{}, 1)}
	defer close(store.release)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	firstDone := make(chan error, 1)
	go func() { firstDone <- execution.Archive(ctx, first, store) }()
	select {
	case <-store.started:
	case <-ctx.Done():
		t.Fatal("first archive upload did not start")
	}
	if _, err := second.Add(ctx, logBatch(1, 2, "late output")); !errors.Is(err, execution.ErrLogClosed) {
		t.Fatalf("late batch = %v, want ErrLogClosed", err)
	}
	if _, err := second.Add(ctx, logBatch(1, 1, "retry")); err != nil {
		t.Fatalf("duplicate before cleanup: %v", err)
	}
	if err := execution.Archive(ctx, second, store); err != nil {
		t.Fatal(err)
	}
	store.release <- struct{}{}
	if err := <-firstDone; err != nil {
		t.Fatalf("delayed archive after concurrent cleanup: %v", err)
	}
	for index, content := range store.uploads {
		var record protocol.Record
		if err := json.Unmarshal([]byte(content), &record); err != nil || record.Text != "original output" {
			t.Errorf("upload %d = %q (%v), want original output", index, content, err)
		}
	}
	if len(store.uploads) != 2 {
		t.Fatalf("uploads = %d, want two concurrent snapshots", len(store.uploads))
	}
	if err := execution.Archive(ctx, first, store); err != nil {
		t.Fatal(err)
	}
	if len(store.uploads) != 2 {
		t.Fatal("completed archive was uploaded again")
	}
	if _, err := first.Add(ctx, logBatch(1, 1, "retry after cleanup")); !errors.Is(err, execution.ErrLogClosed) {
		t.Fatalf("batch after cleanup = %v, want ErrLogClosed", err)
	}
}

type archiveSink struct {
	mu      sync.Mutex
	started chan struct{}
	release chan struct{}
	calls   int
	uploads []string
}

func (s *archiveSink) Archive(ctx context.Context, content io.Reader, size int64) error {
	if size != -1 {
		return errors.New("archive upload must stream with unknown size")
	}
	s.mu.Lock()
	s.calls++
	first := s.calls == 1 && s.started != nil
	s.mu.Unlock()
	if first {
		close(s.started)
		select {
		case <-s.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	data, err := io.ReadAll(content)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.uploads = append(s.uploads, string(data))
	s.mu.Unlock()
	return nil
}

type failingArchive struct{}

func (failingArchive) Archive(context.Context, io.Reader, int64) error {
	return errors.New("storage unavailable")
}

// An upload rejected before reading must release the encoder transaction.
// Restart retains the closed log and can retry uploading its original records.
func TestArchive_FailedUploadRetainsFrozenLogAcrossRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordos.db")
	database := openTestDatabase(t, path)
	log := openLog(t, database, "attempt-one")
	if _, err := log.Add(t.Context(), logBatch(1, 1, "original output")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := execution.Archive(ctx, log, failingArchive{}); err == nil || !strings.Contains(err.Error(), "storage unavailable") {
		t.Fatalf("upload error = %v", err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	log = openLog(t, openTestDatabase(t, path), "attempt-one")
	if _, err := log.Add(ctx, logBatch(1, 2, "late output")); !errors.Is(err, execution.ErrLogClosed) {
		t.Fatalf("late batch after restart = %v, want ErrLogClosed", err)
	}
	store := &archiveSink{}
	if err := execution.Archive(ctx, log, store); err != nil {
		t.Fatal(err)
	}
	if len(store.uploads) != 1 || !strings.Contains(store.uploads[0], "original output") {
		t.Fatalf("retried archive = %q, want original output", store.uploads)
	}
}

// The first batch is available before later batches are decoded. A corrupt
// later row must become a stream error, never a successful truncated archive.
func TestOpenArchive_StreamsBeforeLaterBatchError(t *testing.T) {
	database := openTestDatabase(t, filepath.Join(t.TempDir(), "ordos.db"))
	log := openLog(t, database, "attempt-one")
	if _, err := log.Add(t.Context(), logBatch(1, 1, "first batch")); err != nil {
		t.Fatal(err)
	}
	if err := database.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), "INSERT INTO job_log (job_run, number, records) VALUES (?, ?, ?)", "attempt-one", 2, "invalid JSON")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	stream, err := log.OpenArchive(t.Context())
	if err != nil {
		t.Fatalf("opening before later batch is decoded: %v", err)
	}
	defer stream.Close()
	decoder := json.NewDecoder(stream)
	var record protocol.Record
	if err := decoder.Decode(&record); err != nil || record.Text != "first batch" {
		t.Fatalf("first streamed record = %+v, %v", record, err)
	}
	if err := decoder.Decode(&record); err == nil || errors.Is(err, io.EOF) || !strings.Contains(err.Error(), "decode attempt") {
		t.Fatalf("later batch = %v, want stored batch decoding error", err)
	}
}

func TestOpenArchive_CancellationReleasesBlockedEncoder(t *testing.T) {
	log := newTestLog(t, "attempt-one")
	if _, err := log.Add(t.Context(), logBatch(1, 1, "unread output")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stream, err := log.OpenArchive(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	done := make(chan error, 1)
	go func() { done <- stream.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("closing the canceled archive did not release its encoder")
	}
}

func TestArchiveRefusesIncompleteBoundLog(t *testing.T) {
	db := openTestDatabase(t, filepath.Join(t.TempDir(), "logs.db"))
	logs, err := executionstore.New(db, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := logs.BindRun(t.Context(), "attempt", "run", 1<<20); err != nil {
		t.Fatal(err)
	}
	log := logs.Log("attempt")
	for number := 1; number <= 2; number++ {
		if _, err := log.Add(t.Context(), logBatch(1, number, "keep")); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), "DELETE FROM job_log WHERE number=2")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	sink := &archiveSink{}
	if err := execution.Archive(t.Context(), log, sink); err == nil || len(sink.uploads) != 0 {
		t.Errorf("incomplete archive published: %v, %v", sink.uploads, err)
	}
	page, err := log.ReadPage(t.Context(), 0, 1)
	if err != nil || page.LogArchived || len(page.Records) != 1 || page.Records[0].Text != "keep" {
		t.Fatalf("missing live records: %+v, %v", page, err)
	}
}
