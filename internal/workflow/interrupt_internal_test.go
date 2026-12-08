package workflow

import (
	"errors"
	"fmt"
	"testing"
)

func TestInterruptRun_ResumePreservesCompletedJobsAndRetryBudget(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 2})
	spec := oneStep("compile", "one")
	f.retry(RetryPolicy{Attempts: 2})
	spec.Steps[0].Jobs = append(spec.Steps[0].Jobs, job("two"), job("three"))
	f.declare(t, "build", spec)
	run := f.start(t, "build", "one")
	f.round(t)
	f.end(t, run.ID, "two", JobRunSucceeded, Result{})
	if err := f.engine.Pause(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := f.engine.InterruptRun(t.Context(), run.ID); err != nil {
		t.Fatal(err)
	}
	if got := f.attempt(t, run.ID, "three").Status.State; got != JobRunQueued {
		t.Fatalf("unstarted job = %s, want queued", got)
	}
	if err := f.engine.Resume(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.round(t)
	if got := len(f.attempts(t, run.ID, "two")); got != 1 {
		t.Fatalf("completed job attempts = %d, want 1", got)
	}
	f.end(t, run.ID, "three", JobRunSucceeded, Result{})
	f.end(t, run.ID, "one", JobRunFailed, Result{Failure: Failure{Kind: FailureWorkerLost}})
	f.round(t)
	attempts := f.attempts(t, run.ID, "one")
	if len(attempts) != 3 || attempts[0].Status.State != JobRunInterrupted || attempts[1].Status.State != JobRunFailed {
		t.Fatalf("attempts = %+v, want interrupted, failed, retry", attempts)
	}
	f.end(t, run.ID, "one", JobRunFailed, Result{Failure: Failure{Kind: FailureWorkerLost}})
	if state := f.run(t, run.ID).Status.State; state != RunFailed {
		t.Fatalf("run = %s, want failure after two ordinary failed attempts", state)
	}
}

func TestInterruptRun_CompletionDuringStop(t *testing.T) {
	for _, outcome := range []JobRunState{JobRunSucceeded, JobRunFailed} {
		t.Run(string(outcome), func(t *testing.T) {
			f := newProject(Config{MaxConcurrentJobs: 1})
			f.declare(t, "build", oneStep("compile", "one"))
			run := f.start(t, "build", "one")
			f.round(t)
			if err := f.engine.Pause(t.Context()); err != nil {
				t.Fatal(err)
			}
			f.runtime.stopping = func(id string) {
				if err := f.engine.EndJobRun(t.Context(), id, outcome, Result{}); err != nil {
					t.Fatal(err)
				}
			}
			if err := f.engine.InterruptRun(t.Context(), run.ID); err != nil {
				t.Fatal(err)
			}
			want := outcome
			if outcome == JobRunFailed {
				want = JobRunInterrupted
			}
			if got := f.attempt(t, run.ID, "one").Status.State; got != want {
				t.Fatalf("completion during stop = %s, want %s", got, want)
			}
		})
	}
}

func TestInterruptRun_StopFailureRetainsCapacityAndRecovers(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "build", oneStep("compile", "one"))
	run := f.start(t, "build", "one")
	f.round(t)
	if err := f.engine.Pause(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.runtime.refuseStop = errors.New("runtime unavailable")
	if err := f.engine.InterruptRun(t.Context(), run.ID); err == nil {
		t.Fatal("interruption succeeded despite failed shutdown")
	}
	if got := f.attempt(t, run.ID, "one").Status.State; got != JobRunInterrupting {
		t.Fatalf("failed shutdown state = %s", got)
	}
	slots, err := f.store.ListTakenSlots(t.Context())
	if err != nil || len(slots) != 1 {
		t.Fatalf("slots during failed shutdown = %v, %v", slots, err)
	}
	f.runtime.refuseStop = nil
	// A fresh engine recovers the persisted request without another force call.
	f.engine = New[string](f.runtime, f.store, Config{MaxConcurrentJobs: 1})
	f.round(t)
	if got := f.attempt(t, run.ID, "one").Status.State; got != JobRunInterrupted {
		t.Fatalf("recovered shutdown state = %s", got)
	}
	if err := f.engine.Resume(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.round(t)
	if got := len(f.attempts(t, run.ID, "one")); got != 2 {
		t.Fatalf("attempts after resume = %d, want 2", got)
	}
}

func TestInterruptRun_StopsEveryPage(t *testing.T) {
	const count = 205
	f := newProject(Config{MaxConcurrentJobs: count})
	spec := oneStep("compile", "first")
	for i := 1; i < count; i++ {
		spec.Steps[0].Jobs = append(spec.Steps[0].Jobs, job(fmt.Sprintf("job-%d", i)))
	}
	f.declare(t, "build", spec)
	run := f.start(t, "build", "one")
	f.round(t)
	before, err := f.engine.listJobRuns(t.Context(), JobRunQuery{RunID: run.ID, Limit: maxPage})
	if err != nil || len(before) != count {
		t.Fatalf("attempts before interruption: %d %v", len(before), err)
	}
	for _, attempt := range before {
		if attempt.Status.State == JobRunQueued {
			t.Fatal("test did not launch every attempt")
		}
	}
	if err = f.engine.Pause(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = f.engine.InterruptRun(t.Context(), run.ID); err != nil {
		t.Fatal(err)
	}
	after, err := f.engine.listJobRuns(t.Context(), JobRunQuery{RunID: run.ID, Limit: maxPage})
	if err != nil || len(after) != count {
		t.Fatalf("attempts after interruption: %d %v", len(after), err)
	}
	for _, attempt := range after {
		if attempt.Status.State != JobRunInterrupted {
			t.Fatalf("attempt %s left in %s", attempt.ID, attempt.Status.State)
		}
	}
	slots, err := f.store.ListTakenSlots(t.Context())
	if err != nil || len(slots) != 0 {
		t.Fatalf("slots still occupied: %v %v", slots, err)
	}
}
