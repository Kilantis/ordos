//go:build integration

package store_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

type guardedRuntime struct {
	started   []string
	stopError error
}

func (r *guardedRuntime) Start(_ context.Context, id string, _ workflow.JobRunSpec[job]) error {
	r.started = append(r.started, id)
	return nil
}
func (r *guardedRuntime) Stop(context.Context, string, time.Duration) (string, error) {
	return "", r.stopError
}

type interleavedStore struct {
	*workflowstore.Store[job]
	selected  func()
	beforeEnd func()
}

func (s *interleavedStore) ListStartableJobRuns(ctx context.Context, at time.Time, limit int) ([]workflow.JobRun[job], error) {
	rows, err := s.Store.ListStartableJobRuns(ctx, at, limit)
	if err == nil && len(rows) > 0 && s.selected != nil {
		f := s.selected
		s.selected = nil
		f()
	}
	return rows, err
}
func (s *interleavedStore) EndRun(ctx context.Context, id string, state workflow.RunState, result workflow.Result, at time.Time) error {
	if s.beforeEnd != nil {
		f := s.beforeEnd
		s.beforeEnd = nil
		f()
	}
	return s.Store.EndRun(ctx, id, state, result, at)
}
func TestEngineSQL_PauseAfterSelection(t *testing.T) {
	for _, scope := range []string{"run", "workflow", "engine"} {
		t.Run(scope, func(t *testing.T) {
			store := &interleavedStore{Store: openStore(t, filepath.Join(t.TempDir(), "ordos.db"))}
			runtime := &guardedRuntime{}
			engine := workflow.New[job](runtime, store, workflow.Config{MaxConcurrentJobs: 1})
			if err := engine.AddWorkflow(t.Context(), "build", workflowSpec("ci")); err != nil {
				t.Fatal(err)
			}
			run, err := engine.CreateRun(t.Context(), workflow.RunRequest{WorkflowID: "build", Element: workflow.Element{Type: "issue", ID: "one"}})
			if err != nil {
				t.Fatal(err)
			}
			store.selected = func() {
				var err error
				switch scope {
				case "run":
					err = engine.PauseRun(t.Context(), run.ID)
				case "workflow":
					err = store.SetWorkflowPaused(t.Context(), "build", true, time.Now())
				case "engine":
					err = engine.Pause(t.Context())
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			if err := engine.RunScheduler(t.Context()); err != nil {
				t.Fatal(err)
			}
			if store.selected != nil {
				t.Fatal("test did not pause after selecting an eligible attempt")
			}
			if len(runtime.started) != 0 {
				t.Fatalf("started after pause: %v", runtime.started)
			}
			slots, err := store.ListTakenSlots(t.Context())
			if err != nil || len(slots) != 0 {
				t.Fatalf("slots=%v err=%v", slots, err)
			}
		})
	}
}
func TestEngineSQL_CancellationBlocksNextStep(t *testing.T) {
	store := &interleavedStore{Store: openStore(t, filepath.Join(t.TempDir(), "ordos.db"))}
	runtime := &guardedRuntime{}
	engine := workflow.New[job](runtime, store, workflow.Config{MaxConcurrentJobs: 1})
	spec := workflowSpec("ci")
	spec.Steps = append(spec.Steps, workflow.Step[job]{Name: "publish", Jobs: []workflow.Job[job]{{Name: "two", Spec: job{Image: "alpine"}}}})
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
	first, err := store.GetJobRun(t.Context(), runtime.started[0])
	if err != nil {
		t.Fatal(err)
	}
	state, at := workflow.JobRunSucceeded, time.Now()
	if err := store.UpdateJobRun(t.Context(), first.ID, first.Status.State, workflow.JobRunUpdate{State: &state, StateSince: &at, EndedAt: &at}); err != nil {
		t.Fatal(err)
	}
	store.beforeEnd = func() {
		if err := engine.RunScheduler(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if err := engine.CancelRun(t.Context(), run.ID); err != nil {
		t.Fatal(err)
	}
	if store.beforeEnd != nil {
		t.Fatal("test did not schedule between cancellation and its terminal write")
	}
	current, err := store.GetRun(t.Context(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Status.State != workflow.RunCancelled || current.Status.Step != "compile" || len(runtime.started) != 1 {
		t.Fatalf("run=%+v starts=%v", current.Status, runtime.started)
	}
	if err := store.CreateJobRuns(t.Context(), []workflow.JobRun[job]{attempt("late", run.ID)}); !errors.Is(err, workflow.ErrRunMoved) {
		t.Fatalf("late retry=%v", err)
	}
	slots, err := store.ListTakenSlots(t.Context())
	if err != nil || len(slots) != 0 {
		t.Fatalf("slots=%v err=%v", slots, err)
	}
}
func TestEngineSQL_CancellationResumesAfterReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordos.db")
	store := openStore(t, path)
	runtime := &guardedRuntime{}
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
	if err := engine.CancelRun(t.Context(), run.ID); err == nil {
		t.Fatal("stop failure ignored")
	}
	reopened := openStore(t, path)
	restarted := workflow.New[job](&guardedRuntime{}, reopened, workflow.Config{MaxConcurrentJobs: 1})
	if err := restarted.RunScheduler(t.Context()); err != nil {
		t.Fatal(err)
	}
	current, err := reopened.GetRun(t.Context(), run.ID)
	if err != nil || current.Status.State != workflow.RunCancelled {
		t.Fatalf("resumed=%+v err=%v", current.Status, err)
	}
}

func TestEngineSQL_CancellationPreservesRequestedSuccess(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	runtime := &guardedRuntime{}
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
	first, err := store.GetJobRun(t.Context(), runtime.started[0])
	if err != nil {
		t.Fatal(err)
	}
	state, at := workflow.JobRunSucceeded, time.Now()
	if err := store.UpdateJobRun(t.Context(), first.ID, first.Status.State, workflow.JobRunUpdate{State: &state, StateSince: &at, EndedAt: &at}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RequestRunEnd(t.Context(), run.ID, 1, workflow.RunEnding{State: workflow.RunSucceeded}); err != nil {
		t.Fatal(err)
	}
	var refusal *workflow.Refusal
	if err := engine.CancelRun(t.Context(), run.ID); !errors.As(err, &refusal) {
		t.Fatalf("cancelling already requested success: %v", err)
	}
	current, err := store.GetRun(t.Context(), run.ID)
	if err != nil || current.Status.State != workflow.RunSucceeded {
		t.Fatalf("current=%+v err=%v", current.Status, err)
	}
}
