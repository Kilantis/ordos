package workflow

import (
	"errors"
	"reflect"
	"testing"
)

func TestCreateRun_RetrySurvivesWorkflowDeletion(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "build", oneStep("compile", "one"))
	request := RunRequest{WorkflowID: "build", Element: Element{Type: "branch", ID: "main"},
		Admission: &Admission{Key: "delivery", Fingerprint: "same-request"},
		Events:    []Event{{Source: EventSource{Kind: "hook"}, Key: "input/body"}}}
	run, err := f.engine.CreateRun(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.engine.CancelRun(t.Context(), run.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.engine.DeleteWorkflow(t.Context(), "build", 1); err != nil {
		t.Fatal(err)
	}
	retried, err := f.engine.CreateRun(t.Context(), request)
	if err != nil || retried.ID != run.ID || len(retried.Spec.Events) != 1 {
		t.Fatalf("retry after deletion: %+v, %v", retried, err)
	}
	request.Admission.Fingerprint = "another-request"
	if _, err := f.engine.CreateRun(t.Context(), request); !errors.Is(err, ErrAdmissionConflict) {
		t.Fatalf("conflicting delivery: %v", err)
	}
}

func TestTransitions_KeepOriginalInputsAcrossStepsRetriesAndCompletion(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	producer := job("produce")
	producer.SetsOutput = true
	publish := job("publish")
	f.retry(RetryPolicy{Attempts: 2})
	f.declare(t, "build", Spec[string]{Steps: []Step[string]{
		{Name: "compile", Jobs: []Job[string]{producer}},
		{Name: "publish", Jobs: []Job[string]{publish}},
	}})
	run, err := f.engine.CreateRun(t.Context(), RunRequest{WorkflowID: "build", Element: Element{Type: "branch", ID: "main"}, Events: []Event{{Name: "push", Content: "original"}}})
	if err != nil {
		t.Fatal(err)
	}
	f.round(t)
	f.end(t, run.ID, "produce", JobRunSucceeded, Result{Action: "built", OutputContent: "compiled"})
	current := f.run(t, run.ID)
	if !reflect.DeepEqual(current.Spec.Events, run.Spec.Events) {
		t.Fatalf("step output changed run inputs: %+v", current.Spec.Events)
	}
	page, err := f.engine.ListJobRuns(t.Context(), JobRunQuery{RunID: run.ID, Limit: maxPage})
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("attempts: %+v, %v", page, err)
	}
	for _, attempt := range page.Items {
		if !reflect.DeepEqual(attempt.Spec.Events, run.Spec.Events) {
			t.Fatalf("attempt received different inputs: %+v", attempt.Spec.Events)
		}
	}
	f.round(t)
	f.end(t, run.ID, "publish", JobRunFailed, Result{Failure: Failure{Kind: FailureWorkerLost}, OutputContent: "failed output"})
	f.round(t)
	if retry := f.attempt(t, run.ID, "publish"); retry.Spec.Attempt != 2 || !reflect.DeepEqual(retry.Spec.Events, run.Spec.Events) {
		t.Fatalf("retry changed input: %+v", retry.Spec)
	}
	f.end(t, run.ID, "publish", JobRunSucceeded, Result{})
	completed := f.run(t, run.ID)
	if !reflect.DeepEqual(completed.Spec.Events, run.Spec.Events) {
		t.Fatalf("completion changed inputs: %+v", completed.Spec.Events)
	}
	f.round(t)
	if events := f.run(t, run.ID).Spec.Events; !reflect.DeepEqual(events, run.Spec.Events) {
		t.Fatalf("scheduler repeated completion: %+v", events)
	}
}
