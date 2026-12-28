//go:build integration

package store_test

import (
	"fmt"
	"slices"
	"testing"

	"code.kilantis.com/ordos/internal/execution/protocol"
)

func TestReadPage_RecordOffsetsAcrossBatches(t *testing.T) {
	log := newTestLog(t, "attempt-one")
	// Insert batches out of order and cross the single-digit array-index boundary.
	for _, number := range []int{2, 1} {
		batch := protocol.Batch{Attempt: 1, Number: number}
		for index := range 12 {
			batch.Records = append(batch.Records, protocol.Record{Type: protocol.OutputRecord, Stream: protocol.Out, Text: fmt.Sprint((number-1)*12 + index)})
		}
		if _, err := log.Add(t.Context(), batch); err != nil {
			t.Fatal(err)
		}
	}
	page, err := log.ReadPage(t.Context(), 9, 5)
	if err != nil {
		t.Fatal(err)
	}
	if page.LogArchived || !slices.Equal(texts(page.Records), []string{"9", "10", "11", "12", "13"}) {
		t.Fatalf("page across batches = %+v", page)
	}
	page, err = log.ReadPage(t.Context(), 22, 5)
	if err != nil || !slices.Equal(texts(page.Records), []string{"22", "23"}) {
		t.Fatalf("last page = %+v, %v", page, err)
	}
	page, err = log.ReadPage(t.Context(), 24, 5)
	if err != nil || len(page.Records) != 0 || page.LogArchived {
		t.Fatalf("EOF page = %+v, %v", page, err)
	}
	page, err = log.ReadPage(t.Context(), 100, 5)
	if err != nil || len(page.Records) != 0 {
		t.Fatalf("beyond EOF page = %+v, %v", page, err)
	}
}

func TestReadPage_ArchiveSelectionAndAttemptIsolation(t *testing.T) {
	database := openTestDatabase(t, t.TempDir()+"/logs.db")
	first, second := openLog(t, database, "first"), openLog(t, database, "second")
	if _, err := first.Add(t.Context(), logBatch(1, 1, "first")); err != nil {
		t.Fatal(err)
	}
	if _, err := second.Add(t.Context(), logBatch(1, 1, "second")); err != nil {
		t.Fatal(err)
	}
	if err := first.MarkArchived(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Live rows may still exist while cleanup is pending; the marker wins.
	page, err := first.ReadPage(t.Context(), 0, 10)
	if err != nil || !page.LogArchived || len(page.Records) != 0 {
		t.Fatalf("archived page = %+v, %v", page, err)
	}
	if err := first.DeleteRecords(t.Context()); err != nil {
		t.Fatal(err)
	}
	page, err = first.ReadPage(t.Context(), 0, 10)
	if err != nil || !page.LogArchived {
		t.Fatalf("page after cleanup = %+v, %v", page, err)
	}
	page, err = second.ReadPage(t.Context(), 0, 10)
	if err != nil || page.LogArchived || !slices.Equal(texts(page.Records), []string{"second"}) {
		t.Fatalf("other attempt page = %+v, %v", page, err)
	}
}

func TestReadPage_RejectsInvalidBounds(t *testing.T) {
	log := newTestLog(t, "attempt-one")
	for _, bounds := range [][2]int{{-1, 1}, {0, 0}, {0, 201}} {
		if _, err := log.ReadPage(t.Context(), bounds[0], bounds[1]); err == nil {
			t.Errorf("accepted offset/limit %v", bounds)
		}
	}
}
