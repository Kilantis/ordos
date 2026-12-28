//go:build integration

package main

import (
	"context"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

type standbyRuntime struct {
	started []string
	stopped []string
	graces  []time.Duration
}

func (r *standbyRuntime) Start(_ context.Context, id string, _ workflow.JobRunSpec[definitions.Job]) error {
	r.started = append(r.started, id)
	return nil
}

func (r *standbyRuntime) Stop(_ context.Context, id string, grace time.Duration) (string, error) {
	r.stopped = append(r.stopped, id)
	r.graces = append(r.graces, grace)
	return "", nil
}

func TestStandby_ForceStopsActiveJobsWithoutCancellingRuns(t *testing.T) {
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	name, files, err := workflowSchema()
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(t.Context(), name, files); err != nil {
		t.Fatal(err)
	}
	runs, err := workflowstore.New[definitions.Job](database, workflowTablePrefix, workflow.QueuePolicy{})
	if err != nil {
		t.Fatal(err)
	}
	definition := workflow.Spec[definitions.Job]{Steps: []workflow.Step[definitions.Job]{
		{Name: "build", Jobs: []workflow.Job[definitions.Job]{
			{Name: "compile", Spec: definitions.Job{Image: "busybox"}},
		}},
	}}
	if err := runs.CreateWorkflow(t.Context(), "build", definition); err != nil {
		t.Fatal(err)
	}
	runtime := &standbyRuntime{}
	const grace = 7 * time.Second
	engine := workflow.New[definitions.Job](runtime, runs, workflow.Config{MaxConcurrentJobs: 3, StopGracePeriod: workflow.Duration(grace)})
	port := projectPort{server: &server{engine: engine}}
	ids := make(map[workflow.RunState]string)
	for _, state := range []workflow.RunState{workflow.RunRunning, workflow.RunPaused} {
		run, err := engine.CreateRun(t.Context(), workflow.RunRequest{
			WorkflowID: "build", Element: workflow.Element{Type: "branch", ID: string(state)},
		})
		if err != nil {
			t.Fatal(err)
		}
		ids[state] = run.ID
	}
	trial, err := engine.CreateTrial(t.Context(), "unpublished", definition, nil, workflow.Trial{Element: workflow.Element{Type: "issue", ID: "one"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.RunScheduler(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(runtime.started) != 3 {
		t.Fatalf("started attempts = %v, want three active jobs", runtime.started)
	}
	for _, id := range runtime.started {
		if err := engine.SetJobRunState(t.Context(), id, workflow.JobRunRunning); err != nil {
			t.Fatal(err)
		}
	}
	if err := engine.PauseRun(t.Context(), ids[workflow.RunPaused]); err != nil {
		t.Fatal(err)
	}
	if err := port.Standby(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if len(runtime.stopped) != 0 {
		t.Fatalf("plain standby stopped jobs: %v", runtime.stopped)
	}
	status, err := engine.GetStatus(t.Context())
	if err != nil || !status.Paused || status.JobsRunning != 3 {
		t.Fatalf("plain standby = %+v, %v; want admission paused with three active jobs", status, err)
	}
	if err := port.Standby(t.Context(), true); err != nil {
		t.Fatalf("forced standby: %v", err)
	}
	if len(runtime.stopped) != 3 {
		t.Fatalf("forced standby stopped %v, want all active jobs", runtime.stopped)
	}
	for _, got := range runtime.graces {
		if got != grace {
			t.Errorf("stop grace = %s, want project grace %s", got, grace)
		}
	}
	status, err = engine.GetStatus(t.Context())
	if err != nil || !status.Paused || status.JobsRunning != 0 {
		t.Fatalf("project after forced standby = %+v, %v", status, err)
	}
	for state, id := range ids {
		run, err := engine.GetRun(t.Context(), id)
		if err != nil || run.Status.State != state || run.Status.Step != "build" {
			t.Fatalf("forced standby changed run %s: %+v, %v", id, run.Status, err)
		}
	}
	for _, id := range runtime.started {
		attempt, err := engine.GetJobRun(t.Context(), id)
		if err != nil || attempt.Status.State != workflow.JobRunInterrupted {
			t.Fatalf("attempt after forced standby = %+v, %v", attempt.Status, err)
		}
	}
	if err := port.Resume(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := engine.ResumeRun(t.Context(), ids[workflow.RunPaused]); err != nil {
		t.Fatal(err)
	}
	if err := engine.RunScheduler(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{ids[workflow.RunRunning], ids[workflow.RunPaused], trial.ID} {
		run, err := engine.GetRun(t.Context(), id)
		if err != nil || run.Status.State != workflow.RunRunning {
			t.Fatalf("resumed interrupted step did not restart: %+v, %v", run.Status, err)
		}
	}
	if len(runtime.started) != 6 {
		t.Fatalf("resumed jobs = %v, want three new attempts", runtime.started)
	}
	for _, id := range runtime.started[3:] {
		if err := engine.EndJobRun(t.Context(), id, workflow.JobRunSucceeded, workflow.Result{}); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{ids[workflow.RunRunning], ids[workflow.RunPaused], trial.ID} {
		run, err := engine.GetRun(t.Context(), id)
		if err != nil || run.Status.State != workflow.RunSucceeded {
			t.Fatalf("resumed run = %+v, %v; want success", run.Status, err)
		}
		attempts, err := engine.ListJobRuns(t.Context(), workflow.JobRunQuery{RunID: id, Limit: 10})
		if err != nil || len(attempts.Items) != 2 || attempts.Items[0].Status.State != workflow.JobRunInterrupted || attempts.Items[1].Spec.Attempt != 2 {
			t.Fatalf("attempt history = %+v, %v", attempts, err)
		}
	}
}
