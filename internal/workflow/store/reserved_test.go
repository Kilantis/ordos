//go:build integration

package store_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

// openReservedStore opens a store and returns its database, so a test can
// publish definitions through the caller's transaction as the server does.
func openReservedStore(t *testing.T) (*workflowstore.Store[job], *db.Database) {
	t.Helper()
	database, err := db.Open(t.Context(), db.Settings{Path: filepath.Join(t.TempDir(), "ordos.db")})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("closing the database: %v", err)
		}
	})
	name, schema, err := workflowstore.Schema("")
	if err != nil {
		t.Fatalf("read workflow store schema: %v", err)
	}
	if err := database.Migrate(t.Context(), name, schema); err != nil {
		t.Fatalf("migrate database: %v", err)
	}
	return newStore[job](t, database), database
}

// publish applies a complete candidate the way the definitions draft does.
func publish(t *testing.T, database *db.Database, store *workflowstore.Store[job], definitions map[string]workflow.Spec[job]) error {
	t.Helper()
	return database.Write(t.Context(), func(tx *sql.Tx) error {
		return store.ReplaceDefinitionsTx(context.WithoutCancel(t.Context()), tx, definitions)
	})
}

// A publication replaces the operator's definitions without disturbing the
// server's own: a reserved workflow that no candidate names must survive, or a
// project would lose the ability to check itself whenever definitions change.
func TestReplaceDefinitions_KeepsReservedWorkflows(t *testing.T) {
	store, database := openReservedStore(t)
	if err := store.PutReservedWorkflow(t.Context(), "ordos-selftest", workflowSpec("reserved")); err != nil {
		t.Fatalf("publish the reserved workflow: %v", err)
	}
	if err := store.CreateWorkflow(t.Context(), "build", workflowSpec("ci")); err != nil {
		t.Fatalf("publish an operator workflow: %v", err)
	}

	if err := publish(t, database, store, map[string]workflow.Spec[job]{"release": workflowSpec("cd")}); err != nil {
		t.Fatalf("publish definitions: %v", err)
	}

	if _, err := store.GetWorkflow(t.Context(), "ordos-selftest"); err != nil {
		t.Errorf("reserved workflow after publication: %v", err)
	}
	if _, err := store.GetWorkflow(t.Context(), "build"); !errors.Is(err, workflow.ErrNoWorkflow) {
		t.Errorf("replaced operator workflow: got %v, want ErrNoWorkflow", err)
	}
}

// An operator cannot take over a reserved identifier: publishing one is refused
// as a validation fault, leaving the server's definition in place.
func TestReplaceDefinitions_RefusesReservedIdentifier(t *testing.T) {
	store, database := openReservedStore(t)
	if err := store.PutReservedWorkflow(t.Context(), "ordos-selftest", workflowSpec("reserved")); err != nil {
		t.Fatalf("publish the reserved workflow: %v", err)
	}

	err := publish(t, database, store, map[string]workflow.Spec[job]{"ordos-selftest": workflowSpec("ci")})
	var refusal *workflow.Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("publish a reserved identifier: got %v, want a refusal", err)
	}
	definition, err := store.GetWorkflow(t.Context(), "ordos-selftest")
	if err != nil {
		t.Fatalf("reserved workflow after a refused publication: %v", err)
	}
	if !definition.Reserved || definition.Spec.ConcurrencyGroup != "reserved" {
		t.Errorf("reserved workflow changed: reserved=%t group=%q", definition.Reserved, definition.Spec.ConcurrencyGroup)
	}
}

// A definition an operator already published is not converted: taking it over
// would replace work ordos is running.
func TestPutReservedWorkflow_RefusesOperatorIdentifier(t *testing.T) {
	store, _ := openReservedStore(t)
	if err := store.CreateWorkflow(t.Context(), "ordos-selftest", workflowSpec("ci")); err != nil {
		t.Fatalf("publish an operator workflow: %v", err)
	}
	if err := store.PutReservedWorkflow(t.Context(), "ordos-selftest", workflowSpec("reserved")); err == nil {
		t.Fatal("reserving an operator identifier: got no error, want a refusal")
	}
	definition, err := store.GetWorkflow(t.Context(), "ordos-selftest")
	if err != nil {
		t.Fatalf("read the workflow: %v", err)
	}
	if definition.Reserved {
		t.Error("an operator definition became reserved")
	}
}

// Republishing an unchanged reserved definition leaves its revision alone, so a
// restart does not invalidate anything that captured it.
func TestPutReservedWorkflow_KeepsRevisionWhenUnchanged(t *testing.T) {
	store, _ := openReservedStore(t)
	for range 2 {
		if err := store.PutReservedWorkflow(t.Context(), "ordos-selftest", workflowSpec("reserved")); err != nil {
			t.Fatalf("publish the reserved workflow: %v", err)
		}
	}
	definition, err := store.GetWorkflow(t.Context(), "ordos-selftest")
	if err != nil {
		t.Fatalf("read the reserved workflow: %v", err)
	}
	if definition.Revision != 1 {
		t.Errorf("revision after an unchanged republication: got %d, want 1", definition.Revision)
	}
}

// Deleting a finished run removes its attempts and history with it, so nothing
// is left behind.
func TestDeleteRun_RemovesAttemptsAndHistory(t *testing.T) {
	store, database := openReservedStore(t)
	spec := workflowSpec("reserved")
	if err := store.PutReservedWorkflow(t.Context(), "build", spec); err != nil {
		t.Fatalf("publish the reserved workflow: %v", err)
	}
	for id, element := range map[string]string{"run-one": "482", "run-two": "483"} {
		run := queuedRun(id, "build", element, 0)
		if err := store.CreateRun(t.Context(), run, spec); err != nil {
			t.Fatalf("create the run: %v", err)
		}
		if err := store.CreateJobRuns(t.Context(), []workflow.JobRun[job]{attempt("first-"+id, run.ID)}); err != nil {
			t.Fatalf("create the attempt: %v", err)
		}
		if err := store.AppendHistory(t.Context(), run.ID, workflow.HistoryEntry{At: began, Kind: workflow.HistoryRunCreated}); err != nil {
			t.Fatalf("append history: %v", err)
		}
		if err := store.EndRun(t.Context(), run.ID, workflow.RunSucceeded, workflow.Result{}, began); err != nil {
			t.Fatalf("end the run: %v", err)
		}
	}

	if err := deleteRun(t, store, database, "run-one"); err != nil {
		t.Fatalf("delete the run: %v", err)
	}

	if _, err := store.GetRun(t.Context(), "run-one"); !errors.Is(err, workflow.ErrNoRun) {
		t.Errorf("read a deleted run: got %v, want ErrNoRun", err)
	}
	if _, err := store.GetJobRun(t.Context(), "first-run-one"); !errors.Is(err, workflow.ErrNoJobRun) {
		t.Errorf("read a deleted attempt: got %v, want ErrNoJobRun", err)
	}
	for id, want := range map[string]int{"run-one": 0, "run-two": 1} {
		history, err := store.ListHistory(t.Context(), id, workflow.HistoryQuery{Limit: 10})
		if err != nil {
			t.Fatalf("read history: %v", err)
		}
		if len(history.Items) != want {
			t.Errorf("history of %s after the deletion: got %d entries, want %d", id, len(history.Items), want)
		}
	}
}

func TestDeleteRun_RefusesUnfinishedRuns(t *testing.T) {
	store, database := openReservedStore(t)
	if err := store.CreateWorkflow(t.Context(), "checks", workflowSpec("ci")); err != nil {
		t.Fatalf("publish the workflow: %v", err)
	}
	unfinished := queuedRun("unfinished", "checks", "483", 0)
	if err := store.CreateRun(t.Context(), unfinished, workflowSpec("ci")); err != nil {
		t.Fatalf("create the run: %v", err)
	}
	if err := deleteRun(t, store, database, unfinished.ID); err == nil {
		t.Error("deleting an unfinished run: got no error, want a refusal")
	}
	if _, err := store.GetRun(t.Context(), unfinished.ID); err != nil {
		t.Errorf("the unfinished run was removed: %v", err)
	}
}

func deleteRun(t *testing.T, store *workflowstore.Store[job], database *db.Database, id string) error {
	t.Helper()
	return database.Write(t.Context(), func(tx *sql.Tx) error { return store.DeleteRunTx(t.Context(), tx, id) })
}
