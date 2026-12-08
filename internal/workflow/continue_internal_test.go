package workflow

import (
	"reflect"
	"testing"
)

func TestTransition_SourceMayEndOrContinueWithoutWaitingForDestination(t *testing.T) {
	for _, continues := range []bool{false, true} {
		t.Run(map[bool]string{false: "end", true: "continue"}[continues], func(t *testing.T) {
			f := newProject(Config{MaxConcurrentJobs: 2})
			f.declare(t, "deploy", oneStep("deploy", "deploy"))
			output := job("build")
			output.SetsOutput = true
			f.declare(t, "build", Spec[string]{Steps: []Step[string]{
				{Name: "build", Jobs: []Job[string]{output}, Transitions: []Transition{{On: "ship", Workflow: "deploy", Continue: continues}}},
				{Name: "next", Jobs: []Job[string]{job("next")}},
			}})
			run, err := f.engine.CreateRun(t.Context(), RunRequest{WorkflowID: "build", Element: Element{Type: "branch", ID: "main"}, Events: []Event{{Name: "push", Content: "original"}}})
			if err != nil {
				t.Fatal(err)
			}
			f.round(t)
			f.end(t, run.ID, "build", JobRunSucceeded, Result{Action: "ship", OutputContent: "build-result", OutputKey: "payload/build"})
			current := f.run(t, run.ID)
			if !reflect.DeepEqual(current.Spec.Events, run.Spec.Events) {
				t.Fatalf("source input changed: %+v", current.Spec.Events)
			}
			destinations, err := f.engine.ListRuns(t.Context(), RunQuery{WorkflowID: "deploy", Limit: maxPage})
			if err != nil || len(destinations.Items) != 1 {
				t.Fatalf("destinations: %+v, %v", destinations, err)
			}
			destination := destinations.Items[0]
			if destination.Status.State != RunQueued || len(destination.Spec.Events) != 1 || destination.Spec.Events[0].Content != "build-result" || destination.Spec.Events[0].Key != "payload/build" {
				t.Fatalf("destination input or state: %+v", destination)
			}
			if continues {
				if current.Status.State != RunRunning || current.Status.Step != "next" {
					t.Fatalf("source did not continue: %+v", current.Status)
				}
				if input := f.attempt(t, run.ID, "next").Spec.Events; !reflect.DeepEqual(input, run.Spec.Events) {
					t.Fatalf("next job input changed: %+v", input)
				}
				if len(current.Status.Followed) != 1 {
					t.Fatalf("source lost traversal count: %+v", current.Status.Followed)
				}
			} else if current.Status.State != RunSucceeded || len(f.attempts(t, run.ID, "next")) != 0 {
				t.Fatalf("source should end successfully: %+v", current.Status)
			}
		})
	}
}

func TestTransition_ContinuedSourceRecoversAfterDestinationCreation(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 3})
	f.declare(t, "deploy", oneStep("deploy", "deploy"))
	output := job("build")
	output.SetsOutput = true
	f.declare(t, "build", Spec[string]{Steps: []Step[string]{
		{Name: "build", Jobs: []Job[string]{output}, Transitions: []Transition{{On: "ship", Workflow: "deploy", Continue: true}}},
		{Name: "next", Jobs: []Job[string]{job("next")}},
	}})
	run := f.start(t, "build", "item")
	f.round(t)
	attempt := f.attempt(t, run.ID, "build")
	succeeded := JobRunSucceeded
	if err := f.store.UpdateJobRun(t.Context(), attempt.ID, attempt.Status.State, JobRunUpdate{State: &succeeded, StateSince: &f.at, EndedAt: &f.at, Result: &Result{Action: "ship"}}); err != nil {
		t.Fatal(err)
	}
	// Only the destination committed before the server stopped.
	if err := f.store.CreateRun(t.Context(), Run{ID: "destination", Spec: RunSpec{WorkflowID: "deploy", Element: run.Spec.Element,
		Handover: &Handover{RunID: run.ID, Step: "build", StepEntry: 1}},
		Status: RunStatus{State: RunQueued, Step: "deploy", CreationTime: f.at}}, oneStep("deploy", "deploy")); err != nil {
		t.Fatal(err)
	}
	f.round(t)
	f.round(t)
	destinations, err := f.engine.ListRuns(t.Context(), RunQuery{WorkflowID: "deploy", Limit: maxPage})
	if err != nil || len(destinations.Items) != 1 || destinations.Items[0].ID != "destination" {
		t.Fatalf("duplicated destination: %+v, %v", destinations, err)
	}
	current := f.run(t, run.ID)
	if current.Status.Step != "next" || current.Status.State != RunRunning || len(current.Status.Followed) != 1 || len(f.attempts(t, run.ID, "next")) != 1 {
		t.Fatalf("source not resumed exactly once: %+v", current.Status)
	}
}

func TestTransition_ContinuedSourceRetainsLoopLimit(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 3})
	f.declare(t, "deploy", oneStep("deploy", "deploy"))
	output, again := job("build"), job("again")
	output.SetsOutput, again.SetsOutput = true, true
	f.declare(t, "build", Spec[string]{Steps: []Step[string]{
		{Name: "build", Jobs: []Job[string]{output}, Transitions: []Transition{{On: "ship", Workflow: "deploy", Continue: true}}},
		{Name: "again", Jobs: []Job[string]{again}, Transitions: []Transition{{On: "again", Step: "build"}}},
	}})
	run := f.start(t, "build", "item")
	f.round(t)
	f.end(t, run.ID, "build", JobRunSucceeded, Result{Action: "ship"})
	f.round(t)
	f.end(t, run.ID, "again", JobRunSucceeded, Result{Action: "again"})
	f.round(t)
	f.end(t, run.ID, "build", JobRunSucceeded, Result{Action: "ship"})
	if current := f.run(t, run.ID); current.Status.State != RunFailed {
		t.Fatalf("repeated transition exceeded limit: %+v", current.Status)
	}
	destinations, err := f.engine.ListRuns(t.Context(), RunQuery{WorkflowID: "deploy", Limit: maxPage})
	if err != nil || len(destinations.Items) != 1 {
		t.Fatalf("loop created another destination: %+v, %v", destinations, err)
	}
}

func TestCheckWorkflow_ContinueRequiresAnotherWorkflow(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	spec := oneStep("build", "one")
	spec.Steps[0].Transitions = []Transition{{On: "again", Step: "build", Continue: true}}
	if fields := refusedFields(t, f.engine.CheckWorkflow(t.Context(), "build", spec)); len(fields) != 1 || fields[0] != "steps.build.transitions[0].continue" {
		t.Fatalf("validation fields = %v, want continue", fields)
	}
}
