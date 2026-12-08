//go:build integration

package store_test

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/workflow"
	"code.kilantis.com/ordos/internal/workflow/store"
)

func TestStore_PrefixIsolation(t *testing.T) {
	database, err := db.Open(t.Context(), db.Settings{Path: filepath.Join(t.TempDir(), "shared.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	open := func(prefix string) *store.Store[job] {
		t.Helper()
		name, schema, err := store.Schema(prefix)
		if err != nil {
			t.Fatal(err)
		}
		if err := database.Migrate(t.Context(), name, schema); err != nil {
			t.Fatalf("migrating %s: %v", prefix, err)
		}
		result, err := store.New[job](database, prefix, workflow.QueuePolicy{PriorityInterval: time.Minute})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	first, second := open("first_"), open("second_")
	for _, instance := range []*store.Store[job]{first, second} {
		if err := instance.CreateWorkflow(t.Context(), "build", workflowSpec("ci")); err != nil {
			t.Fatal(err)
		}
		if err := instance.CreateRun(t.Context(), queuedRun("same-run", "build", "482", 0), workflowSpec("ci")); err != nil {
			t.Fatal(err)
		}
		if err := instance.StartRun(t.Context(), "same-run", began); err != nil {
			t.Fatalf("same group/element in separate store: %v", err)
		}
		if err := instance.CreateJobRuns(t.Context(), []workflow.JobRun[job]{attempt("same-attempt", "same-run")}); err != nil {
			t.Fatal(err)
		}
		if err := instance.TakeSlot(t.Context(), "same-attempt", 1, began); err != nil {
			t.Fatalf("same slot in separate store: %v", err)
		}
	}
	if err := first.SetPaused(t.Context(), true, began); err != nil {
		t.Fatal(err)
	}
	if paused, err := second.IsPaused(t.Context()); err != nil || paused {
		t.Fatalf("pause leaked to second store: %t, %v", paused, err)
	}
	if err := first.AppendHistory(t.Context(), "same-run", workflow.HistoryEntry{At: began, Kind: workflow.HistoryKind("run-created")}); err != nil {
		t.Fatal(err)
	}
	if page, err := second.ListHistory(t.Context(), "same-run", workflow.HistoryQuery{Limit: 10}); err != nil || len(page.Items) != 0 {
		t.Fatalf("history leaked to second store: %+v, %v", page, err)
	}
	if err := first.EndRun(t.Context(), "same-run", workflow.RunSucceeded, workflow.Result{}, began); err != nil {
		t.Fatal(err)
	}
	if err := first.DeleteWorkflow(t.Context(), "build", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := second.GetWorkflow(t.Context(), "build"); err != nil {
		t.Fatalf("deleting first definition affected second: %v", err)
	}
	// Migration names and contents remain stable when reopening either prefix.
	if paused, err := open("first_").IsPaused(t.Context()); err != nil || !paused {
		t.Fatalf("first store lost persisted pause on reopen: %t, %v", paused, err)
	}
	if _, err := open("first_").GetWorkflow(t.Context(), "build"); !errors.Is(err, workflow.ErrNoWorkflow) {
		t.Fatalf("deleted first definition reappeared: %v", err)
	}
	open("second_")
}
