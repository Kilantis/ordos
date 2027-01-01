//go:build integration

package store_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/workflow"
)

type completingStopRuntime struct {
	guardedRuntime
	stopping func(string, time.Duration)
}

func (r *completingStopRuntime) Stop(_ context.Context, id string, grace time.Duration) (string, error) {
	if r.stopping != nil {
		r.stopping(id, grace)
	}
	return "", r.stopError
}

func TestEngineSQL_StopStepBlocksCompletionRetry(t *testing.T) {
	for _, outcome := range []workflow.JobRunState{workflow.JobRunFailed, workflow.JobRunSucceeded} {
		t.Run(string(outcome), func(t *testing.T) {
			store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
			runtime := &completingStopRuntime{}
			engine := workflow.New[job](runtime, store, workflow.Config{MaxConcurrentJobs: 1, TechnicalRetry: workflow.RetryPolicy{Attempts: 2}})
			spec := workflowSpec("ci")
			spec.Steps = append(spec.Steps, workflow.Step[job]{Name: "after", Jobs: spec.Steps[0].Jobs})
			if err := engine.AddWorkflow(t.Context(), "build", spec); err != nil {
				t.Fatal(err)
			}
			run, err := engine.CreateRun(t.Context(), workflow.RunRequest{WorkflowID: "build", Element: workflow.Element{Type: "issue", ID: "one"}})
			if err != nil {
				t.Fatal(err)
			}
			if err := engine.RunScheduler(t.Context()); err != nil {
				t.Fatal(err)
			}
			runtime.stopping = func(id string, _ time.Duration) {
				// Deliver the actual runtime result before Stop returns to its caller.
				result := workflow.Result{Detail: "runtime outcome"}
				if outcome == workflow.JobRunFailed {
					result.Failure.Kind = workflow.FailureWorkerLost
				}
				if err := engine.EndJobRun(t.Context(), id, outcome, result); err != nil {
					t.Fatal(err)
				}
			}
			if err := engine.StopStep(t.Context(), run.ID, "compile", nil); err != nil {
				t.Fatal(err)
			}
			if err := engine.RunScheduler(t.Context()); err != nil {
				t.Fatal(err)
			}
			current, err := store.GetRun(t.Context(), run.ID)
			if err != nil || current.Status.State != workflow.RunFailed || current.Status.Step != "compile" {
				t.Fatalf("run=%+v err=%v", current, err)
			}
			attempts, err := store.ListJobRuns(t.Context(), workflow.JobRunQuery{RunID: run.ID, Limit: 10})
			if err != nil || len(attempts.Items) != 1 || attempts.Items[0].Status.State != outcome || len(runtime.started) != 1 {
				t.Fatalf("attempts=%+v starts=%v err=%v", attempts, runtime.started, err)
			}
		})
	}
}

func TestEngineSQL_StopStepResumesWithRequestedGrace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordos.db")
	store := openStore(t, path)
	runtime := &completingStopRuntime{}
	engine := workflow.New[job](runtime, store, workflow.Config{MaxConcurrentJobs: 1})
	if err := engine.AddWorkflow(t.Context(), "build", workflowSpec("ci")); err != nil {
		t.Fatal(err)
	}
	run, err := engine.CreateRun(t.Context(), workflow.RunRequest{WorkflowID: "build", Element: workflow.Element{Type: "issue", ID: "one"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.RunScheduler(t.Context()); err != nil {
		t.Fatal(err)
	}
	runtime.stopError = errors.New("runtime unavailable")
	grace := 7 * time.Second
	if err := engine.StopStep(t.Context(), run.ID, "compile", &grace); err == nil {
		t.Fatal("stop failure ignored")
	}
	reopened := openStore(t, path)
	calls := 0
	nextRuntime := &completingStopRuntime{stopping: func(_ string, got time.Duration) {
		calls++
		if got != grace {
			t.Fatalf("grace=%s want %s", got, grace)
		}
	}}
	restarted := workflow.New[job](nextRuntime, reopened, workflow.Config{MaxConcurrentJobs: 1, StopGracePeriod: workflow.Duration(time.Minute)})
	if err := restarted.RunScheduler(t.Context()); err != nil {
		t.Fatal(err)
	}
	current, err := reopened.GetRun(t.Context(), run.ID)
	if err != nil || current.Status.State != workflow.RunFailed || calls != 1 || len(nextRuntime.started) != 0 {
		t.Fatalf("run=%+v calls=%d starts=%v err=%v", current, calls, nextRuntime.started, err)
	}
}
