//go:build integration

package store_test

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/execution"
	"code.kilantis.com/ordos/internal/execution/protocol"
	executionstore "code.kilantis.com/ordos/internal/execution/store"
)

// began includes a non-UTC offset to exercise timestamp normalization.
var began = time.Date(2026, 8, 30, 14, 5, 6, 123456789, time.FixedZone("elsewhere", 2*60*60))

// openTestDatabase opens and migrates a database. Reopening simulates another server.
func openTestDatabase(t *testing.T, path string) *db.Database {
	t.Helper()
	database, err := db.Open(t.Context(), db.Settings{Path: path})
	if err != nil {
		t.Fatalf("open database %s: %v", path, err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("close database %s: %v", path, err)
		}
	})
	name, schema, err := executionstore.Schema("")
	if err != nil {
		t.Fatalf("read log schema: %v", err)
	}
	if err := database.Migrate(t.Context(), name, schema); err != nil {
		t.Fatalf("migrate database %s: %v", path, err)
	}
	return database
}

// newTestLog creates an attempt log in an isolated database.
func newTestLog(t *testing.T, jobRun string) *executionstore.Log {
	t.Helper()
	return openLog(t, openTestDatabase(t, filepath.Join(t.TempDir(), "ordos.db")), jobRun)
}

func openLog(t *testing.T, database *db.Database, jobRun string) *executionstore.Log {
	t.Helper()
	store, err := executionstore.New(database, "")
	if err != nil {
		t.Fatal(err)
	}
	return store.Log(jobRun)
}

// logBatch creates a numbered batch with one stdout record.
func logBatch(attempt, number int, text string) protocol.Batch {
	return protocol.Batch{
		Attempt: attempt,
		Number:  number,
		Records: []protocol.Record{{
			Type:    protocol.OutputRecord,
			Command: 1,
			Stream:  protocol.Out,
			Text:    text,
		}},
	}
}

func TestAdd_DuplicateBatch(t *testing.T) {
	log := newTestLog(t, "attempt-one")
	batch := logBatch(1, 1, "building")
	for range 2 {
		if _, err := log.Add(t.Context(), batch); err != nil {
			t.Fatalf("add log batch: %v", err)
		}
	}
	records, err := log.Records(t.Context())
	if err != nil {
		t.Fatalf("read attempt records: %v", err)
	}
	if !reflect.DeepEqual(records, batch.Records) {
		t.Errorf("want the records %+v, got %+v", batch.Records, records)
	}
}

func TestRecords_BatchOrder(t *testing.T) {
	log := newTestLog(t, "attempt-one")
	for _, batch := range []protocol.Batch{logBatch(1, 2, "second"), logBatch(1, 1, "first"), logBatch(1, 3, "third")} {
		if _, err := log.Add(t.Context(), batch); err != nil {
			t.Fatalf("add log batch %d: %v", batch.Number, err)
		}
	}
	records, err := log.Records(t.Context())
	if err != nil {
		t.Fatalf("read attempt records: %v", err)
	}
	want := []string{"first", "second", "third"}
	if got := texts(records); !reflect.DeepEqual(got, want) {
		t.Errorf("want the lines %v, got %v", want, got)
	}
}

func TestRecords_IsolatesAttempts(t *testing.T) {
	database := openTestDatabase(t, filepath.Join(t.TempDir(), "ordos.db"))
	firstLog, secondLog := openLog(t, database, "attempt-one"), openLog(t, database, "attempt-two")
	if _, err := firstLog.Add(t.Context(), logBatch(1, 1, "mine")); err != nil {
		t.Fatalf("add first attempt batch: %v", err)
	}
	if _, err := secondLog.Add(t.Context(), logBatch(2, 1, "another")); err != nil {
		t.Fatalf("add second attempt batch: %v", err)
	}
	records, err := firstLog.Records(t.Context())
	if err != nil {
		t.Fatalf("read first attempt records: %v", err)
	}
	if want := []string{"mine"}; !reflect.DeepEqual(texts(records), want) {
		t.Errorf("want the lines %v, got %v", want, texts(records))
	}
}

func TestRecords_SharedDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordos.db")
	if _, err := openLog(t, openTestDatabase(t, path), "attempt-one").Add(t.Context(), logBatch(1, 1, "building")); err != nil {
		t.Fatalf("add log batch: %v", err)
	}
	records, err := openLog(t, openTestDatabase(t, path), "attempt-one").Records(t.Context())
	if err != nil {
		t.Fatalf("read records through second database connection: %v", err)
	}
	if want := []string{"building"}; !reflect.DeepEqual(texts(records), want) {
		t.Errorf("want the lines %v, got %v", want, texts(records))
	}
}

// Repeated contact must not reset the startup timeout's origin.
func TestRecordContact_PreservesFirstTimestamp(t *testing.T) {
	log := newTestLog(t, "attempt-one")
	if err := log.RecordContact(t.Context(), began); err != nil {
		t.Fatalf("record first contact: %v", err)
	}
	if err := log.RecordContact(t.Context(), began.Add(time.Minute)); err != nil {
		t.Fatalf("record repeated contact: %v", err)
	}
	got, err := log.Progress(t.Context())
	if err != nil {
		t.Fatalf("read progress after contact: %v", err)
	}
	if !got.FirstContactAt.Equal(began) {
		t.Errorf("first contact time = %s, want %s", got.FirstContactAt, began.UTC())
	}
}

// Preserve explicit success status separately from an absent status.
func TestRecordOutcome_OutcomeRoundTrip(t *testing.T) {
	log := newTestLog(t, "attempt-one")
	status := 0
	outcome := protocol.Outcome{Status: &status}
	if err := log.RecordOutcome(t.Context(), outcome); err != nil {
		t.Fatalf("record outcome: %v", err)
	}
	got, err := log.Progress(t.Context())
	if err != nil {
		t.Fatalf("read progress after outcome: %v", err)
	}
	if got.Outcome == nil {
		t.Fatal("progress lacks the recorded outcome")
	}
	if !reflect.DeepEqual(*got.Outcome, outcome) {
		t.Errorf("recorded outcome = %+v, want %+v", *got.Outcome, outcome)
	}
}

func TestRecordOutcome_RejectsSecondOutcome(t *testing.T) {
	log := newTestLog(t, "attempt-one")
	first, second := 0, 1
	outcome := protocol.Outcome{Status: &first}
	if err := log.RecordOutcome(t.Context(), outcome); err != nil {
		t.Fatalf("record first outcome: %v", err)
	}
	if err := log.RecordOutcome(t.Context(), protocol.Outcome{Status: &second}); !errors.Is(err, execution.ErrOutcomeRecorded) {
		t.Fatalf("record second outcome: got %v, want ErrOutcomeRecorded", err)
	}
	got, err := log.Progress(t.Context())
	if err != nil {
		t.Fatalf("read progress after rejected outcome: %v", err)
	}
	if got.Outcome == nil || !reflect.DeepEqual(*got.Outcome, outcome) {
		t.Errorf("recorded outcome: got %+v, want original %+v", got.Outcome, outcome)
	}
}

func TestRecordArtifactError_LatestError(t *testing.T) {
	log := newTestLog(t, "attempt-one")
	for _, message := range []string{"store unavailable", "artifact upload rejected"} {
		if err := log.RecordArtifactError(t.Context(), message); err != nil {
			t.Fatalf("record storage error: %v", err)
		}
	}
	got, err := log.Progress(t.Context())
	if err != nil {
		t.Fatalf("read progress after storage errors: %v", err)
	}
	if want := "artifact upload rejected"; got.ArtifactError != want {
		t.Errorf("latest storage error: got %q, want %q", got.ArtifactError, want)
	}
}

func TestDeleteRecords_Idempotent(t *testing.T) {
	log := newTestLog(t, "attempt-one")
	if _, err := log.Add(t.Context(), logBatch(1, 1, "building")); err != nil {
		t.Fatalf("add log batch: %v", err)
	}
	for range 2 {
		if err := log.DeleteRecords(t.Context()); err != nil {
			t.Fatalf("delete live records: %v", err)
		}
	}
	records, err := log.Records(t.Context())
	if err != nil {
		t.Fatalf("read records after deletion: %v", err)
	}
	if len(records) != 0 {
		t.Errorf("records after deletion: got %+v, want empty", records)
	}
}

// Readers need the archived marker after live records are deleted.
func TestMarkArchived_SurvivesRecordDeletion(t *testing.T) {
	log := newTestLog(t, "attempt-one")
	if _, err := log.Add(t.Context(), logBatch(1, 1, "building")); err != nil {
		t.Fatalf("add log batch: %v", err)
	}
	if err := log.MarkArchived(t.Context()); err != nil {
		t.Fatalf("mark log archived: %v", err)
	}
	if err := log.DeleteRecords(t.Context()); err != nil {
		t.Fatalf("delete live records: %v", err)
	}
	got, err := log.Progress(t.Context())
	if err != nil {
		t.Fatalf("read progress after archival and deletion: %v", err)
	}
	if !got.LogArchived {
		t.Error("deleting live records cleared the archived flag")
	}
}

func TestProgress_MissingAttempt(t *testing.T) {
	got, err := newTestLog(t, "attempt-one").Progress(t.Context())
	if err != nil {
		t.Fatalf("read progress for missing attempt: %v", err)
	}
	if !reflect.DeepEqual(got, execution.Progress{}) {
		t.Errorf("missing attempt progress: got %+v, want zero value", got)
	}
}

// texts extracts record text in input order.
func texts(records []protocol.Record) []string {
	lines := make([]string, 0, len(records))
	for _, record := range records {
		lines = append(lines, record.Text)
	}
	return lines
}
