package execution_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/execution"
	"code.kilantis.com/ordos/internal/execution/protocol"
)

// testLog records persistence call order to verify archive-before-delete behavior.
type testLog struct {
	records  []protocol.Record
	archived bool
	// operationErrors injects failures by operation name.
	operationErrors map[string]error
	// calls includes both log and store operations in order.
	calls []string
}

func (k *testLog) call(operation string) error {
	k.calls = append(k.calls, operation)
	return k.operationErrors[operation]
}

func (k *testLog) OpenArchive(context.Context) (io.ReadCloser, error) {
	if err := k.call("open archive"); err != nil {
		return nil, err
	}
	if k.archived {
		return nil, nil
	}
	var archive bytes.Buffer
	encoder := json.NewEncoder(&archive)
	for _, record := range k.records {
		if err := encoder.Encode(record); err != nil {
			return nil, err
		}
	}
	return io.NopCloser(bytes.NewReader(archive.Bytes())), nil
}

func (k *testLog) DeleteRecords(context.Context) error { return k.call("delete records") }

func (k *testLog) MarkArchived(context.Context) error {
	if err := k.call("mark archived"); err != nil {
		return err
	}
	k.archived = true
	return nil
}

// testStore stores archived log content in memory.
type testStore struct {
	log     *testLog
	archive []byte
	err     error
}

func (l *testStore) Archive(_ context.Context, content io.Reader, size int64) error {
	if err := l.log.call("put"); err != nil {
		return err
	}
	if l.err != nil {
		return l.err
	}
	data, err := io.ReadAll(content)
	if err != nil {
		return err
	}
	if size >= 0 && int64(len(data)) != size {
		return fmt.Errorf("archive contains %d bytes, declared size %d", len(data), size)
	}
	l.archive = data
	return nil
}

// newArchiveFixture creates a log and store sharing a persistence call history.
func newArchiveFixture(records ...protocol.Record) (*testLog, *testStore) {
	log := &testLog{records: records, operationErrors: map[string]error{}}
	return log, &testStore{log: log}
}

// oneRecord provides a nonempty log for archive tests.
var oneRecord = protocol.Record{Type: protocol.OutputRecord, Stream: protocol.Out, Text: "one"}

// Deleting rows before uploading would lose the log on an upload failure.
func TestArchive_UploadBeforeDeletingRows(t *testing.T) {
	log, store := newArchiveFixture(oneRecord)

	if err := execution.Archive(t.Context(), log, store); err != nil {
		t.Fatalf("Archive: %v", err)
	}

	if uploaded, deleted := slices.Index(log.calls, "put"), slices.Index(log.calls, "delete records"); uploaded < 0 || deleted < 0 || uploaded > deleted {
		t.Errorf("operations = %v, want upload before row deletion", log.calls)
	}
}

func TestArchive_UploadFailurePreservesRows(t *testing.T) {
	log, store := newArchiveFixture(oneRecord)
	store.err = errors.New("the bucket is full")

	err := execution.Archive(t.Context(), log, store)

	if err == nil {
		t.Fatal("Archive returned nil after upload failure")
	}
	if !strings.Contains(err.Error(), "the bucket is full") {
		t.Errorf("Archive error does not include storage failure: %v", err)
	}
	if slices.Contains(log.calls, "delete records") {
		t.Errorf("rows deleted after upload failure: operations %v", log.calls)
	}
	if slices.Contains(log.calls, "mark archived") {
		t.Errorf("log marked archived after upload failure: operations %v", log.calls)
	}
}

// The archived flag must not suppress a retry of failed row cleanup.
func TestArchive_RetriesRowDeletionWithoutUpload(t *testing.T) {
	log, store := newArchiveFixture(oneRecord)
	log.operationErrors["delete records"] = errors.New("database unavailable")

	if err := execution.Archive(t.Context(), log, store); err == nil {
		t.Fatal("Archive returned nil after row deletion failed")
	}

	log.operationErrors = map[string]error{}
	log.calls = nil
	if err := execution.Archive(t.Context(), log, store); err != nil {
		t.Fatalf("retrying archive cleanup: %v", err)
	}
	if !slices.Contains(log.calls, "delete records") {
		t.Errorf("retry skipped row deletion: operations %v", log.calls)
	}
	if slices.Contains(log.calls, "put") {
		t.Errorf("cleanup retry reuploaded existing archive: operations %v", log.calls)
	}
}

// Preserve rows if marking the archive fails, so retrying can upload them again.
func TestArchive_MarkFailurePreservesRows(t *testing.T) {
	log, store := newArchiveFixture(oneRecord)
	log.operationErrors["mark archived"] = errors.New("database unavailable")

	err := execution.Archive(t.Context(), log, store)

	if err == nil {
		t.Fatal("Archive returned nil after recording archival failed")
	}
	if !strings.Contains(err.Error(), "recording successful log archival") {
		t.Errorf("error does not identify the failed operation: %v", err)
	}
	if slices.Contains(log.calls, "delete records") {
		t.Errorf("rows deleted before archival was recorded: operations %v", log.calls)
	}
}

func TestArchive_NewlineDelimitedJSON(t *testing.T) {
	records := []protocol.Record{
		{Type: protocol.JobRecord, Attempt: 1, Commands: []string{"go build ./..."}},
		{Type: protocol.CommandRecord, Command: 0},
		{Type: protocol.OutputRecord, Command: 0, Stream: protocol.Out, Text: "one"},
	}
	log, store := newArchiveFixture(records...)

	if err := execution.Archive(t.Context(), log, store); err != nil {
		t.Fatalf("Archive: %v", err)
	}

	lines := strings.Split(strings.TrimSuffix(string(store.archive), "\n"), "\n")
	if len(lines) != len(records) {
		t.Fatalf("archive has %d lines, want %d records", len(lines), len(records))
	}
	for index, line := range lines {
		var record protocol.Record
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("decoding archive line %d: %v", index, err)
		}
		if record.Type != records[index].Type || record.Text != records[index].Text {
			t.Errorf("archive record %d = %+v, want %+v", index, record, records[index])
		}
	}
}
