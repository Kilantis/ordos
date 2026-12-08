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
)

func TestStore_WorkflowDependenciesProtectPublishedAndCapturedReferences(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	target, source := workflowSpec("deploy"), workflowSpec("build")
	source.Steps[0].Transitions = []workflow.Transition{{On: "ship", Workflow: "deploy", Step: "compile"}}
	if err := store.CreateWorkflow(t.Context(), "deploy", target); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateWorkflow(t.Context(), "build", source); err != nil {
		t.Fatal(err)
	}
	var refusal *workflow.Refusal
	if err := store.DeleteWorkflow(t.Context(), "deploy", 1); !errors.As(err, &refusal) {
		t.Fatalf("delete referenced workflow: %v", err)
	}
	changed := workflowSpec("deploy")
	changed.Steps[0].Name = "release"
	if err := store.UpdateWorkflow(t.Context(), "deploy", 1, changed); !errors.As(err, &refusal) {
		t.Fatalf("remove referenced step: %v", err)
	}
	run := queuedRun("source-run", "build", "482", 0)
	run.Spec.WorkflowRevision = 1
	if err := store.CreateRun(t.Context(), run, source); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateWorkflow(t.Context(), "build", 1, workflowSpec("build")); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteWorkflow(t.Context(), "deploy", 1); !errors.As(err, &refusal) {
		t.Fatalf("delete captured destination: %v", err)
	}
	if err := store.UpdateWorkflow(t.Context(), "deploy", 1, changed); !errors.As(err, &refusal) {
		t.Fatalf("remove captured target step: %v", err)
	}
	if err := store.EndRun(t.Context(), run.ID, workflow.RunSucceeded, workflow.Result{}, began); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateWorkflow(t.Context(), "deploy", 1, changed); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteWorkflow(t.Context(), "deploy", 1); !errors.Is(err, workflow.ErrWorkflowChanged) {
		t.Fatalf("stale deletion: %v", err)
	}
	if err := store.DeleteWorkflow(t.Context(), "deploy", 2); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateWorkflow(t.Context(), "build", 2, source); !errors.As(err, &refusal) {
		t.Fatalf("publication restored deleted reference: %v", err)
	}
	if err := store.CreateWorkflow(t.Context(), "another", source); !errors.As(err, &refusal) {
		t.Fatalf("creation accepted deleted reference: %v", err)
	}
	run.ID = "late-run"
	if err := store.CreateRun(t.Context(), run, source); !errors.As(err, &refusal) {
		t.Fatalf("run accepted deleted reference: %v", err)
	}
	if _, err := store.GetRun(t.Context(), run.ID); !errors.Is(err, workflow.ErrNoRun) {
		t.Fatalf("failed run creation left record: %v", err)
	}
}

func TestStore_DefinitionsValidatorSeesMutationAndRollsItBack(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	if err := store.CreateWorkflow(t.Context(), "build", workflowSpec("build")); err != nil {
		t.Fatal(err)
	}
	rejected := errors.New("dependent hook has an invalid starting step")
	seen := false
	store.SetDefinitionsValidator(func(ctx context.Context, tx *sql.Tx) error {
		var revision int64
		if err := tx.QueryRowContext(ctx, "SELECT revision FROM workflows WHERE id = 'build'").Scan(&revision); err != nil {
			return err
		}
		seen = revision == 2
		return rejected
	})
	if err := store.UpdateWorkflow(t.Context(), "build", 1, workflowSpec("new")); !errors.Is(err, rejected) {
		t.Fatalf("validator error: %v", err)
	}
	stored, err := store.GetWorkflow(t.Context(), "build")
	if err != nil || !seen || stored.Revision != 1 || stored.Spec.ConcurrencyGroup != "build" {
		t.Fatalf("validation did not see and roll back publication: seen=%t, %+v, %v", seen, stored, err)
	}
}

func TestStore_ForeignKeyDependencyBlocksDeletion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordos.db")
	store := openStore(t, path)
	if err := store.CreateWorkflow(t.Context(), "build", workflowSpec("build")); err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(t.Context(), db.Settings{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	if err := database.Write(t.Context(), func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(t.Context(), "CREATE TABLE external_dependencies (workflow TEXT REFERENCES workflows(id) ON DELETE RESTRICT)"); err != nil {
			return err
		}
		_, err := tx.ExecContext(t.Context(), "INSERT INTO external_dependencies VALUES ('build')")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var refusal *workflow.Refusal
	if err := store.DeleteWorkflow(t.Context(), "build", 1); !errors.As(err, &refusal) {
		t.Fatalf("foreign-key dependency needs domain error: %v", err)
	}
	if _, err := store.GetWorkflow(t.Context(), "build"); err != nil {
		t.Fatalf("rejected deletion removed workflow: %v", err)
	}
}

func TestStore_ConcurrentPublicationAndDestinationDeletion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordos.db")
	first, second := openStore(t, path), openStore(t, path)
	if err := first.CreateWorkflow(t.Context(), "deploy", workflowSpec("deploy")); err != nil {
		t.Fatal(err)
	}
	source := workflowSpec("build")
	source.Steps[0].Transitions = []workflow.Transition{{On: "ship", Workflow: "deploy"}}
	start := make(chan struct{})
	created, deleted := make(chan error, 1), make(chan error, 1)
	go func() { <-start; created <- first.CreateWorkflow(t.Context(), "build", source) }()
	go func() { <-start; deleted <- second.DeleteWorkflow(t.Context(), "deploy", 1) }()
	close(start)
	createErr, deleteErr := <-created, <-deleted
	if (createErr == nil) == (deleteErr == nil) {
		t.Fatalf("one competing write must succeed: create=%v, delete=%v", createErr, deleteErr)
	}
	var refusal *workflow.Refusal
	if createErr != nil && !errors.As(createErr, &refusal) {
		t.Fatalf("publication failed outside reference check: %v", createErr)
	}
	if deleteErr != nil && !errors.As(deleteErr, &refusal) {
		t.Fatalf("deletion failed outside reference check: %v", deleteErr)
	}
	_, targetErr := first.GetWorkflow(t.Context(), "deploy")
	_, sourceErr := first.GetWorkflow(t.Context(), "build")
	if createErr == nil {
		if sourceErr != nil || targetErr != nil {
			t.Fatalf("published reference was orphaned: source=%v, target=%v", sourceErr, targetErr)
		}
	} else if !errors.Is(sourceErr, workflow.ErrNoWorkflow) || !errors.Is(targetErr, workflow.ErrNoWorkflow) {
		t.Fatalf("rejected publication or deleted target persisted: source=%v, target=%v", sourceErr, targetErr)
	}
}
