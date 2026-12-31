//go:build integration

package store_test

import (
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/workflow"
)

func admission(id, key string) workflow.RunAdmission[job] {
	run := queuedRun(id, "build", "482", 0)
	run.Spec.WorkflowRevision = 1
	run.Spec.StartStep = ""
	run.Spec.Events = []workflow.Event{{Name: "push", Key: "payload/" + key, At: began.UTC(), Source: workflow.EventSource{Kind: "hook", ID: key}}}
	return workflow.RunAdmission[job]{Run: run, Definition: workflowSpec("build"), Identity: &workflow.Admission{Key: key, Fingerprint: "digest-" + key}, Aggregate: true, MaxContent: 1024}
}

func TestStore_AggregationSkipsExplicitStepAndHandover(t *testing.T) {
	for _, kind := range []string{"explicit step", "handover"} {
		t.Run(kind, func(t *testing.T) {
			store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
			if err := store.CreateWorkflow(t.Context(), "build", workflowSpec("build")); err != nil {
				t.Fatal(err)
			}
			reserved := admission("reserved", "original").Run
			if kind == "explicit step" {
				reserved.Spec.StartStep = "compile"
			} else {
				source := queuedRun("upstream", "build", "source", 0)
				source.Status.State, source.Status.StepEntry, source.Status.StartTime = workflow.RunRunning, 1, began
				if err := store.CreateRun(t.Context(), source, workflowSpec("build")); err != nil {
					t.Fatal(err)
				}
				reserved.Spec.Handover = &workflow.Handover{RunID: "upstream", Step: "compile", StepEntry: 1}
			}
			if err := store.CreateRun(t.Context(), reserved, workflowSpec("build")); err != nil {
				t.Fatal(err)
			}
			ordinary, err := store.AdmitRun(t.Context(), admission("ordinary", "new"))
			if err != nil || ordinary.ID != "ordinary" {
				t.Fatalf("ordinary admission reused reserved run: %+v, %v", ordinary, err)
			}
			joined, err := store.AdmitRun(t.Context(), admission("unused", "next"))
			if err != nil || joined.ID != ordinary.ID || len(joined.Spec.Events) != 2 {
				t.Fatalf("ordinary aggregation stopped working: %+v, %v", joined, err)
			}
			stored, err := store.GetRun(t.Context(), reserved.ID)
			if err != nil || !reflect.DeepEqual(stored.Spec.Events, reserved.Spec.Events) {
				t.Fatalf("reserved inputs changed: %+v, %v", stored.Spec.Events, err)
			}
		})
	}
}

func TestEngine_ExplicitStartingStepDoesNotAggregate(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	definition := workflowSpec("build")
	definition.Aggregate = true
	if err := store.CreateWorkflow(t.Context(), "build", definition); err != nil {
		t.Fatal(err)
	}
	engine := workflow.New[job](nil, store, workflow.Config{})
	request := workflow.RunRequest{WorkflowID: "build", Element: workflow.Element{Type: "issue", ID: "482"}, Events: []workflow.Event{{Name: "push", Content: "original"}}}
	ordinary, err := engine.CreateRun(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	before, err := store.GetRun(t.Context(), ordinary.ID)
	if err != nil {
		t.Fatal(err)
	}
	request.StartStep = "compile"
	request.Events = []workflow.Event{{Name: "push", Content: "explicit"}}
	explicit, err := engine.CreateRun(t.Context(), request)
	if err != nil || explicit.ID == ordinary.ID || explicit.Spec.StartStep != "compile" {
		t.Fatalf("explicit request aggregated: %+v, %v", explicit, err)
	}
	stored, err := store.GetRun(t.Context(), ordinary.ID)
	if err != nil || !reflect.DeepEqual(stored.Spec.Events, before.Spec.Events) {
		t.Fatalf("ordinary inputs changed: %+v, %v", stored.Spec.Events, err)
	}
}

func TestStore_AdmissionSerializesAggregationAndDuplicateDeliveries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordos.db")
	first, second := openStore(t, path), openStore(t, path)
	if err := first.CreateWorkflow(t.Context(), "build", workflowSpec("build")); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	type outcome struct {
		run workflow.Run
		err error
	}
	results := make(chan outcome, 2)
	go func() {
		<-start
		run, err := first.AdmitRun(t.Context(), admission("first", "a"))
		results <- outcome{run, err}
	}()
	go func() {
		<-start
		run, err := second.AdmitRun(t.Context(), admission("second", "b"))
		results <- outcome{run, err}
	}()
	close(start)
	one, two := <-results, <-results
	if one.err != nil || two.err != nil || one.run.ID != two.run.ID {
		t.Fatalf("concurrent admission: %+v / %+v", one, two)
	}
	stored, err := first.GetRun(t.Context(), one.run.ID)
	if err != nil || len(stored.Spec.Events) != 2 {
		t.Fatalf("inputs after aggregation: %+v, %v", stored, err)
	}
	before := append([]workflow.Event(nil), stored.Spec.Events...)
	// Both retries must reuse the committed identity, even if the proposed IDs differ.
	start = make(chan struct{})
	go func() {
		<-start
		run, err := first.AdmitRun(t.Context(), admission("retry-one", "a"))
		results <- outcome{run, err}
	}()
	go func() {
		<-start
		run, err := second.AdmitRun(t.Context(), admission("retry-two", "a"))
		results <- outcome{run, err}
	}()
	close(start)
	one, two = <-results, <-results
	if one.err != nil || two.err != nil || one.run.ID != stored.ID || two.run.ID != stored.ID {
		t.Fatalf("duplicate delivery: %+v / %+v", one, two)
	}
	stored, err = first.GetRun(t.Context(), stored.ID)
	if err != nil || !reflect.DeepEqual(stored.Spec.Events, before) {
		t.Fatalf("retry changed inputs: %+v, %v", stored.Spec.Events, err)
	}
	conflict := admission("conflict", "a")
	conflict.Identity.Fingerprint = "different-payload"
	if _, err := first.AdmitRun(t.Context(), conflict); !errors.Is(err, workflow.ErrAdmissionConflict) {
		t.Fatalf("identity mismatch: %v", err)
	}
	if err := first.StartRun(t.Context(), stored.ID, began); err != nil {
		t.Fatal(err)
	}
	later, err := first.AdmitRun(t.Context(), admission("after-start", "c"))
	if err != nil || later.ID == stored.ID {
		t.Fatalf("external input joined started run: %+v, %v", later, err)
	}
}

func TestStore_AdmissionFailureRollsBackRunAndCanRetryAfterReopen(t *testing.T) {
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
		_, err := tx.ExecContext(t.Context(), "CREATE TRIGGER reject_admission BEFORE INSERT ON run_admissions BEGIN SELECT RAISE(ABORT, 'injected admission failure'); END")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	request := admission("new-run", "delivery")
	if _, err := store.AdmitRun(t.Context(), request); err == nil || !strings.Contains(err.Error(), "injected admission failure") {
		t.Fatalf("expected admission insert failure, got %v", err)
	}
	if _, err := store.GetRun(t.Context(), "new-run"); !errors.Is(err, workflow.ErrNoRun) {
		t.Fatalf("failed admission published run: %v", err)
	}
	if _, err := store.GetAdmission(t.Context(), *request.Identity); !errors.Is(err, workflow.ErrNoAdmission) {
		t.Fatalf("failed admission left identity: %v", err)
	}
	if err := database.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), "DROP TRIGGER reject_admission")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	reopened := openStore(t, path)
	run, err := reopened.AdmitRun(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if err := reopened.EndRun(t.Context(), run.ID, workflow.RunSucceeded, workflow.Result{}, began); err != nil {
		t.Fatal(err)
	}
	if err := reopened.DeleteWorkflow(t.Context(), "build", 1); err != nil {
		t.Fatal(err)
	}
	// A committed retry does not depend on today's definitions or a new run proposal.
	request.Run.ID = "must-not-be-created"
	retried, err := reopened.AdmitRun(t.Context(), request)
	if err != nil || retried.ID != run.ID {
		t.Fatalf("retry after deletion: %+v, %v", retried, err)
	}
}

func TestStore_AllStepsKeepAcceptedInputs(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	if err := store.CreateWorkflow(t.Context(), "build", workflowSpec("build")); err != nil {
		t.Fatal(err)
	}
	run, err := store.AdmitRun(t.Context(), admission("run", "a"))
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a scheduler reading the run before a final queued input arrives.
	stale := run.Spec.Events
	if _, err := store.AdmitRun(t.Context(), admission("unused", "b")); err != nil {
		t.Fatal(err)
	}
	if err := store.StartRun(t.Context(), run.ID, began); err != nil {
		t.Fatal(err)
	}
	start := workflow.StepStart[job]{RunID: run.ID, Step: "compile", At: began,
		JobRuns: []workflow.JobRun[job]{{ID: "job-one", Spec: workflow.JobRunSpec[job]{RunID: run.ID, StepName: "compile", StepEntry: 1, JobName: "compile", Attempt: 1, Events: stale}, Status: workflow.JobRunStatus{State: workflow.JobRunQueued}}}}
	if err := store.EnterStep(t.Context(), start); err != nil {
		t.Fatal(err)
	}
	attempt, err := store.GetJobRun(t.Context(), "job-one")
	if err != nil || len(attempt.Spec.Events) != 2 {
		t.Fatalf("stale admission snapshot reached job: %+v, %v", attempt.Spec.Events, err)
	}
	next := workflow.StepStart[job]{RunID: run.ID, Step: "publish", ExpectedEntry: 1, At: began,
		Followed: []workflow.FollowedTransition{{Workflow: "build", Step: "compile", Action: "ship"}},
		JobRuns:  []workflow.JobRun[job]{{ID: "job-two", Spec: workflow.JobRunSpec[job]{RunID: run.ID, StepName: "publish", StepEntry: 2, JobName: "publish", Attempt: 1}, Status: workflow.JobRunStatus{State: workflow.JobRunQueued}}}}
	if err := store.EnterStep(t.Context(), next); err != nil {
		t.Fatal(err)
	}
	if err := store.EnterStep(t.Context(), next); !errors.Is(err, workflow.ErrRunMoved) {
		t.Fatalf("duplicate transition: %v", err)
	}
	attempt, err = store.GetJobRun(t.Context(), "job-two")
	if err != nil || len(attempt.Spec.Events) != 2 {
		t.Fatalf("second step inputs: %+v, %v", attempt.Spec.Events, err)
	}
	first, err := store.GetJobRun(t.Context(), "job-one")
	if err != nil || len(first.Spec.Events) != 2 {
		t.Fatalf("earlier attempt changed: %+v, %v", first.Spec.Events, err)
	}
	if !reflect.DeepEqual(attempt.Spec.Events, first.Spec.Events) {
		t.Fatalf("steps received different inputs: %+v / %+v", first.Spec.Events, attempt.Spec.Events)
	}
	if err := store.EndRun(t.Context(), run.ID, workflow.RunSucceeded, workflow.Result{}, began); err != nil {
		t.Fatal(err)
	}
	if err := store.EndRun(t.Context(), run.ID, workflow.RunSucceeded, workflow.Result{}, began); !errors.Is(err, workflow.ErrRunEnded) {
		t.Fatalf("duplicate completion: %v", err)
	}
	completed, err := store.GetRun(t.Context(), run.ID)
	if err != nil || !reflect.DeepEqual(completed.Spec.Events, first.Spec.Events) || !reflect.DeepEqual(completed.Status.Followed, next.Followed) {
		t.Fatalf("completion changed inputs or lost traversal counts: %+v, %v", completed, err)
	}
}
