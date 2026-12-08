//go:build integration

package store_test

import (
	"errors"
	"path/filepath"
	"testing"

	"code.kilantis.com/ordos/internal/execution"
	"code.kilantis.com/ordos/internal/execution/protocol"
	executionstore "code.kilantis.com/ordos/internal/execution/store"
)

func TestRecordAction_PersistsLatestAcceptedValue(t *testing.T) {
	for _, action := range []protocol.Action{{}, {Name: "publish", ElementID: "release", Body: "version: 1.2"}} {
		t.Run(action.Name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "ordos.db")
			database := openTestDatabase(t, path)
			log := openLog(t, database, "attempt-one")
			if err := log.RecordAction(t.Context(), action); err != nil {
				t.Fatal(err)
			}
			if err := database.Close(); err != nil {
				t.Fatal(err)
			}
			log = openLog(t, openTestDatabase(t, path), "attempt-one")
			if err := log.RecordAction(t.Context(), action); err != nil {
				t.Fatalf("identical retry after restart: %v", err)
			}
			action = protocol.Action{Name: "different"}
			if err := log.RecordAction(t.Context(), action); err != nil {
				t.Fatalf("replace action: %v", err)
			}
			progress, err := log.Progress(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if progress.Action == nil || *progress.Action != action {
				t.Fatalf("persisted action = %+v, want %+v", progress.Action, action)
			}
		})
	}
}

func TestRecordAction_ConcurrentServersAcceptBoth(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordos.db")
	logs := []*executionstore.Log{
		openLog(t, openTestDatabase(t, path), "attempt-one"),
		openLog(t, openTestDatabase(t, path), "attempt-one"),
	}
	actions := []protocol.Action{{Name: "first"}, {Name: "second"}}
	start := make(chan struct{})
	results := make(chan error, 2)
	for index, log := range logs {
		go func() {
			<-start
			results <- log.RecordAction(t.Context(), actions[index])
		}()
	}
	close(start)
	for range logs {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	last := protocol.Action{Name: "last"}
	if err := logs[0].RecordAction(t.Context(), last); err != nil {
		t.Fatal(err)
	}
	for _, log := range logs {
		progress, err := log.Progress(t.Context())
		if err != nil || progress.Action == nil || *progress.Action != last {
			t.Fatalf("stored action = %+v, %v; want last", progress.Action, err)
		}
	}
}

func TestRecordAction_ClosedByOutcomeOrCompletion(t *testing.T) {
	for _, closeWith := range []string{"outcome", "completion"} {
		t.Run(closeWith, func(t *testing.T) {
			log := openLog(t, openTestDatabase(t, filepath.Join(t.TempDir(), "ordos.db")), "attempt")
			action := protocol.Action{Name: "publish"}
			if err := log.RecordAction(t.Context(), action); err != nil {
				t.Fatal(err)
			}
			if closeWith == "outcome" {
				status := 0
				if err := log.RecordOutcome(t.Context(), protocol.Outcome{Status: &status}); err != nil {
					t.Fatal(err)
				}
			} else {
				got, err := log.CloseActions(t.Context())
				if err != nil || got == nil || *got != action {
					t.Fatalf("closed action = %+v, %v", got, err)
				}
			}
			if err := log.RecordAction(t.Context(), protocol.Action{Name: "late"}); !errors.Is(err, execution.ErrActionsClosed) {
				t.Fatalf("late action: %v", err)
			}
			progress, err := log.Progress(t.Context())
			if err != nil || progress.Action == nil || *progress.Action != action {
				t.Fatalf("action changed after completion: %+v, %v", progress.Action, err)
			}
		})
	}
}

func TestCloseActions_ConcurrentReplacementMatchesFinalSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordos.db")
	writer := openLog(t, openTestDatabase(t, path), "attempt")
	finisher := openLog(t, openTestDatabase(t, path), "attempt")
	first, next := protocol.Action{Name: "first"}, protocol.Action{Name: "next"}
	if err := writer.RecordAction(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	written := make(chan error, 1)
	go func() {
		<-start
		written <- writer.RecordAction(t.Context(), next)
	}()
	close(start)
	frozen, err := finisher.CloseActions(t.Context())
	if err != nil || frozen == nil {
		t.Fatalf("final action = %+v, %v", frozen, err)
	}
	want := first
	if err := <-written; err == nil {
		want = next
	} else if !errors.Is(err, execution.ErrActionsClosed) {
		t.Fatal(err)
	}
	if *frozen != want {
		t.Fatalf("final action = %+v, want accepted action %+v", *frozen, want)
	}
	progress, err := writer.Progress(t.Context())
	if err != nil || progress.Action == nil || *progress.Action != *frozen {
		t.Fatalf("action changed after final snapshot: %+v, %v", progress.Action, err)
	}
}
