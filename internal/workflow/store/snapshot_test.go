//go:build integration

package store_test

import (
	"errors"
	"path/filepath"
	"testing"

	"code.kilantis.com/ordos/internal/workflow"
)

func TestStore_RunDefinitionSurvivesPublicationAndReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordos.db")
	store := openStore(t, path)
	original := workflowSpec("original")
	if err := store.CreateWorkflow(t.Context(), "build", original); err != nil {
		t.Fatal(err)
	}
	run := queuedRun("old", "build", "482", 0)
	run.Spec.WorkflowRevision = 1
	if err := store.CreateRun(t.Context(), run, original); err != nil {
		t.Fatal(err)
	}
	replacement := workflowSpec("replacement")
	replacement.Steps[0].Name = "publish"
	if err := store.UpdateWorkflow(t.Context(), "build", 1, replacement); err != nil {
		t.Fatal(err)
	}
	if err := store.SetWorkflowPaused(t.Context(), "build", true, began); err != nil {
		t.Fatal(err)
	}
	reopened := openStore(t, path)
	definition, err := reopened.GetRunWorkflow(t.Context(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if definition.Revision != 1 || definition.Spec.ConcurrencyGroup != "original" || definition.Spec.Steps[0].Name != "compile" || !definition.Status.Paused {
		t.Fatalf("snapshot or live pause changed: %+v", definition)
	}
	current, err := reopened.GetWorkflow(t.Context(), "build")
	if err != nil {
		t.Fatal(err)
	}
	if current.Revision != 2 || current.Spec.Steps[0].Name != "publish" {
		t.Fatalf("current definition = %+v", current)
	}
	if err := reopened.SetWorkflowPaused(t.Context(), "build", false, began); err != nil {
		t.Fatal(err)
	}
	newRun := queuedRun("new", "build", "482", 0)
	newRun.Spec.WorkflowRevision = 2
	if err := reopened.CreateRun(t.Context(), newRun, replacement); err != nil {
		t.Fatal(err)
	}
	if err := reopened.StartRun(t.Context(), run.ID, began); err != nil {
		t.Fatal(err)
	}
	if err := reopened.StartRun(t.Context(), newRun.ID, began); err != nil {
		t.Fatalf("different captured groups conflicted: %v", err)
	}
	page, err := reopened.ListRuns(t.Context(), workflow.RunQuery{WorkflowID: "build", WorkflowRevision: 1, Limit: 10})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != run.ID {
		t.Fatalf("revision filter = %+v, %v", page, err)
	}
}

func TestStore_WorkflowWritesAreConditional(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	if err := store.CreateWorkflow(t.Context(), "build", workflowSpec("original")); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateWorkflow(t.Context(), "build", workflowSpec("duplicate")); !errors.Is(err, workflow.ErrWorkflowExists) {
		t.Fatalf("duplicate create: %v", err)
	}
	if err := store.UpdateWorkflow(t.Context(), "build", 1, workflowSpec("winner")); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateWorkflow(t.Context(), "build", 1, workflowSpec("stale")); !errors.Is(err, workflow.ErrWorkflowChanged) {
		t.Fatalf("stale update: %v", err)
	}
	stored, err := store.GetWorkflow(t.Context(), "build")
	if err != nil || stored.Revision != 2 || stored.Spec.ConcurrencyGroup != "winner" {
		t.Fatalf("rejected writes changed definition: %+v, %v", stored, err)
	}
	if err := store.UpdateWorkflow(t.Context(), "missing", 1, workflowSpec("missing")); !errors.Is(err, workflow.ErrNoWorkflow) {
		t.Fatalf("update created missing workflow: %v", err)
	}
}
