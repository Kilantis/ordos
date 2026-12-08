//go:build integration

package store_test

import (
	"path/filepath"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/workflow"
)

func TestStore_RunTimingSurvivesPauseAndReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordos.db")
	store := openStore(t, path)
	if err := store.CreateWorkflow(t.Context(), "build", workflowSpec("ci")); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateRun(t.Context(), queuedRun("run", "build", "one", 0), workflowSpec("ci")); err != nil {
		t.Fatal(err)
	}
	if err := store.StartRun(t.Context(), "run", began); err != nil {
		t.Fatal(err)
	}
	if err := store.EnterStep(t.Context(), workflow.StepStart[job]{RunID: "run", Step: "compile", At: began,
		JobRuns: []workflow.JobRun[job]{attempt("one", "run"), attempt("two", "run")}}); err != nil {
		t.Fatal(err)
	}
	update := func(id string, expected, state workflow.JobRunState, after time.Duration) {
		t.Helper()
		at := began.Add(after)
		u := workflow.JobRunUpdate{State: &state, StateSince: &at}
		if state == workflow.JobRunRunning {
			u.StartedAt = &at
		} else if state.IsTerminal() {
			u.EndedAt = &at
		}
		if err := store.UpdateJobRun(t.Context(), id, expected, u); err != nil {
			t.Fatal(err)
		}
	}
	update("one", workflow.JobRunQueued, workflow.JobRunRunning, time.Minute)
	update("two", workflow.JobRunQueued, workflow.JobRunRunning, time.Minute)
	if err := store.ChangeRunState(t.Context(), "run", workflow.RunRunning, workflow.RunPaused, began.Add(70*time.Second)); err != nil {
		t.Fatal(err)
	}
	update("one", workflow.JobRunRunning, workflow.JobRunSucceeded, 80*time.Second)
	if err := store.SetPaused(t.Context(), true, began.Add(85*time.Second)); err != nil {
		t.Fatal(err)
	}
	update("two", workflow.JobRunRunning, workflow.JobRunFailed, 90*time.Second)
	store = openStore(t, path)
	assert := func(at time.Time, run, step time.Duration) {
		t.Helper()
		got, err := store.GetRunTiming(t.Context(), "run", at)
		if err != nil || got.RunElapsed != run || got.StepElapsed != step {
			t.Fatalf("timing = %+v, %v; want run %s step %s", got, err, run, step)
		}
	}
	assert(began.Add(time.Hour), 30*time.Second, 30*time.Second)
	if err := store.ChangeRunState(t.Context(), "run", workflow.RunPaused, workflow.RunRunning, began.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	assert(began.Add(2*time.Hour), 30*time.Second, 30*time.Second)
	if err := store.SetPaused(t.Context(), false, began.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	retry := attempt("retry", "run")
	retry.Spec.JobName, retry.Spec.Attempt = "two", 2
	retry.Status.StateSince = began.Add(2 * time.Hour)
	retry.Status.StartNotBefore = retry.Status.StateSince.Add(20 * time.Second)
	if err := store.CreateJobRuns(t.Context(), []workflow.JobRun[job]{retry}); err != nil {
		t.Fatal(err)
	}
	store = openStore(t, path)
	assert(began.Add(3*time.Hour), 50*time.Second, 50*time.Second)
	update("retry", workflow.JobRunQueued, workflow.JobRunRunning, 3*time.Hour)
	update("retry", workflow.JobRunRunning, workflow.JobRunSucceeded, 3*time.Hour+6*time.Second)
	if err := store.EnterStep(t.Context(), workflow.StepStart[job]{RunID: "run", ExpectedEntry: 1, Step: "publish", At: began.Add(4 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	assert(began.Add(5*time.Hour), 56*time.Second, 0)
	run, err := store.GetRun(t.Context(), "run")
	if err != nil || !run.Status.StartTime.Equal(began) {
		t.Fatalf("timing changed historical start: %+v, %v", run.Status, err)
	}
}

func TestStore_ReservedRetryBudgetIgnoresOnlyProjectPause(t *testing.T) {
	for _, reserved := range []bool{false, true} {
		name := "ordinary"
		if reserved {
			name = "reserved"
		}
		t.Run(name, func(t *testing.T) {
			store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
			spec := workflowSpec("ci")
			var err error
			if reserved {
				err = store.PutReservedWorkflow(t.Context(), "build", spec)
			} else {
				err = store.CreateWorkflow(t.Context(), "build", spec)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := store.CreateRun(t.Context(), queuedRun("run", "build", "one", 0), spec); err != nil {
				t.Fatal(err)
			}
			if err := store.StartRun(t.Context(), "run", began); err != nil {
				t.Fatal(err)
			}
			retry := attempt("retry", "run")
			retry.Spec.Attempt = 2
			retry.Status.StartNotBefore = began.Add(time.Minute)
			if err := store.EnterStep(t.Context(), workflow.StepStart[job]{RunID: "run", Step: "compile", At: began, JobRuns: []workflow.JobRun[job]{retry}}); err != nil {
				t.Fatal(err)
			}
			if err := store.SetPaused(t.Context(), true, began.Add(10*time.Second)); err != nil {
				t.Fatal(err)
			}
			assertBudget := func(at time.Time, want time.Duration) {
				t.Helper()
				timing, err := store.GetRunTiming(t.Context(), "run", at)
				if err != nil || timing.RunElapsed != want || timing.StepElapsed != want {
					t.Fatalf("timing = %+v, error = %v; want run and step elapsed %s", timing, err, want)
				}
			}
			want := 10 * time.Second
			if reserved {
				want = 20 * time.Second
			}
			assertBudget(began.Add(20*time.Second), want)
			if err := store.SetWorkflowPaused(t.Context(), "build", true, began.Add(20*time.Second)); err != nil {
				t.Fatal(err)
			}
			assertBudget(began.Add(30*time.Second), want)
			if err := store.SetWorkflowPaused(t.Context(), "build", false, began.Add(30*time.Second)); err != nil {
				t.Fatal(err)
			}
			if reserved {
				want = 50 * time.Second
			}
			// Retry time stops accruing at eligibility, even if capacity stays busy.
			assertBudget(began.Add(time.Hour), want)
		})
	}
}
