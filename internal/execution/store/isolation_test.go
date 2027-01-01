//go:build integration

package store_test

import (
	"path/filepath"
	"testing"

	"code.kilantis.com/ordos/internal/db"
	_ "code.kilantis.com/ordos/internal/db/driver"
	"code.kilantis.com/ordos/internal/execution/protocol"
	executionstore "code.kilantis.com/ordos/internal/execution/store"
)

func TestStore_PrefixIsolation(t *testing.T) {
	database, err := db.Open(t.Context(), db.Settings{Path: filepath.Join(t.TempDir(), "logs.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	open := func(prefix string) *executionstore.Log {
		t.Helper()
		name, schema, err := executionstore.Schema(prefix)
		if err != nil {
			t.Fatal(err)
		}
		if err := database.Migrate(t.Context(), name, schema); err != nil {
			t.Fatal(err)
		}
		store, err := executionstore.New(database, prefix)
		if err != nil {
			t.Fatal(err)
		}
		return store.Log("same-attempt")
	}
	first, second := open("first_"), open("second_")
	for _, fixture := range []struct {
		log  *executionstore.Log
		text string
	}{{first, "first"}, {second, "second"}} {
		if _, err := fixture.log.Add(t.Context(), logBatch(1, 1, fixture.text)); err != nil {
			t.Fatal(err)
		}
	}
	status := 0
	if err := first.RecordOutcome(t.Context(), protocol.Outcome{Status: &status}); err != nil {
		t.Fatal(err)
	}
	if err := first.RecordContact(t.Context(), began); err != nil {
		t.Fatal(err)
	}
	if err := first.RecordArtifactError(t.Context(), "storage failure"); err != nil {
		t.Fatal(err)
	}
	if err := first.MarkArchived(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := first.DeleteRecords(t.Context()); err != nil {
		t.Fatal(err)
	}
	progress, err := second.Progress(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if progress.Outcome != nil || !progress.FirstContactAt.IsZero() || progress.ArtifactError != "" || progress.LogArchived {
		t.Errorf("progress leaked to second prefix: %+v", progress)
	}
	records, err := second.Records(t.Context())
	if err != nil || len(records) != 1 || records[0].Text != "second" {
		t.Fatalf("first cleanup affected second records: %+v, %v", records, err)
	}
	// Reapplying each prefix's migrations preserves independent progress and data.
	progress, err = open("first_").Progress(t.Context())
	if err != nil || progress.Outcome == nil || !progress.LogArchived {
		t.Fatalf("first progress lost on reopen: %+v, %v", progress, err)
	}
	records, err = open("second_").Records(t.Context())
	if err != nil || len(records) != 1 || records[0].Text != "second" {
		t.Fatalf("second records lost on reopen: %+v, %v", records, err)
	}
}
