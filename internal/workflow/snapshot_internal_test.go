package workflow

import (
	"errors"
	"testing"
	"time"
)

func TestUpdateWorkflow_PreservesQueuedAndRunningDefinitions(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 2})
	original := oneStep("compile", "one")
	original.Steps[0].Jobs[0].Timeout = Duration(5 * time.Minute)
	f.declare(t, "build", original)
	queued := f.start(t, "build", "queued")
	running := f.start(t, "build", "running")
	// Start one run before publication and leave the other in the queue.
	if err := f.engine.PauseRun(t.Context(), queued.ID); err != nil {
		t.Fatal(err)
	}
	f.round(t)
	attempt := f.attempt(t, running.ID, "one")
	if err := f.engine.SetJobRunState(t.Context(), attempt.ID, JobRunRunning); err != nil {
		t.Fatal(err)
	}
	if err := f.engine.UpdateWorkflow(t.Context(), "build", 1, oneStep("publish", "other")); err != nil {
		t.Fatal(err)
	}
	if err := f.engine.ResumeRun(t.Context(), queued.ID); err != nil {
		t.Fatal(err)
	}
	f.round(t)
	if got := f.attempt(t, queued.ID, "one"); got.Spec.StepName != "compile" || got.Spec.Job != "one" {
		t.Fatalf("queued run changed definition: %+v", got.Spec)
	}
	f.tick(6 * time.Minute)
	f.round(t)
	if got := f.attempt(t, running.ID, "one").Status.Result.Failure.Kind; got != FailureTimeout {
		t.Errorf("old execution timeout was lost: failure = %s", got)
	}
}

func TestCreateRun_AggregatesOnlyWithinRevision(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	spec := oneStep("compile", "one")
	spec.Aggregate = true
	f.declare(t, "build", spec)
	request := RunRequest{WorkflowID: "build", Element: Element{Type: "issue", ID: "one"}, Events: []Event{{Name: "push"}}}
	first, err := f.engine.CreateRun(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	spec.Steps[0].Jobs[0].Spec = "new command"
	if err := f.engine.UpdateWorkflow(t.Context(), "build", 1, spec); err != nil {
		t.Fatal(err)
	}
	second, err := f.engine.CreateRun(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	third, err := f.engine.CreateRun(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == second.ID || second.ID != third.ID {
		t.Fatalf("aggregation crossed revisions: %s, %s, %s", first.ID, second.ID, third.ID)
	}
	if first.Spec.WorkflowRevision != 1 || second.Spec.WorkflowRevision != 2 {
		t.Errorf("run revisions = %d, %d; want 1, 2", first.Spec.WorkflowRevision, second.Spec.WorkflowRevision)
	}
	old, err := f.engine.GetRunWorkflow(t.Context(), first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if old.Spec.Steps[0].Jobs[0].Spec != "one" {
		t.Fatal("caller mutation changed captured job")
	}
}

func TestHandover_CapturesDestinationAtCreation(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "deploy", oneStep("push", "old-target"))
	source := oneStep("compile", "one")
	source.Steps[0].Jobs[0].SetsOutput = true
	source.Steps[0].Transitions = []Transition{{On: "ship", Workflow: "deploy"}}
	f.declare(t, "build", source)
	run := f.start(t, "build", "one")
	f.round(t)
	if err := f.engine.UpdateWorkflow(t.Context(), "deploy", 1, oneStep("release", "new-target")); err != nil {
		t.Fatal(err)
	}
	// Removing the source transition from published definitions must not affect this run.
	if err := f.engine.UpdateWorkflow(t.Context(), "build", 1, oneStep("compile", "one")); err != nil {
		t.Fatal(err)
	}
	f.end(t, run.ID, "one", JobRunSucceeded, Result{Action: "ship"})
	page, err := f.engine.ListRuns(t.Context(), RunQuery{WorkflowID: "deploy", Limit: 10})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("destination runs = %+v, %v", page, err)
	}
	destination := page.Items[0]
	if destination.Spec.WorkflowRevision != 2 || destination.Status.Step != "release" {
		t.Fatalf("handover captured stale target: %+v", destination)
	}
	if err := f.engine.UpdateWorkflow(t.Context(), "deploy", 2, oneStep("changed", "later-target")); err != nil {
		t.Fatal(err)
	}
	f.round(t)
	if got := f.attempt(t, destination.ID, "new-target").Spec; got.StepName != "release" {
		t.Errorf("destination run changed after capture: %+v", got)
	}
}

func TestDeleteWorkflow_ProtectsCapturedTransitions(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "deploy", oneStep("push", "other"))
	source := oneStep("compile", "one")
	source.Steps[0].Transitions = []Transition{{On: "ship", Workflow: "deploy"}}
	f.declare(t, "build", source)
	run := f.start(t, "build", "one")
	if err := f.engine.UpdateWorkflow(t.Context(), "build", 1, oneStep("compile", "one")); err != nil {
		t.Fatal(err)
	}
	var refusal *Refusal
	if err := f.engine.DeleteWorkflow(t.Context(), "deploy", 1); !errors.As(err, &refusal) {
		t.Fatalf("delete captured destination: %v", err)
	}
	if err := f.engine.CancelRun(t.Context(), run.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.engine.DeleteWorkflow(t.Context(), "deploy", 1); err != nil {
		t.Fatalf("completed run still blocks deletion: %v", err)
	}
}
