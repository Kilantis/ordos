package workflow

import (
	"testing"
	"time"
)

func TestRunTiming_NestedPausesFreezeAfterLastJobFinishes(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 2})
	spec := threeJobs()
	spec.Steps[0].Timeout = Duration(10 * time.Second)
	f.declare(t, "build", spec)
	run := f.start(t, "build", "one")
	f.round(t)
	for _, name := range []string{"one", "other"} {
		if err := f.engine.SetJobRunState(t.Context(), f.attempt(t, run.ID, name).ID, JobRunRunning); err != nil {
			t.Fatal(err)
		}
	}
	f.tick(4 * time.Second)
	if err := f.engine.PauseRun(t.Context(), run.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.engine.PauseWorkflow(t.Context(), "build"); err != nil {
		t.Fatal(err)
	}
	f.end(t, run.ID, "one", JobRunSucceeded, Result{})
	f.tick(2 * time.Second)
	f.end(t, run.ID, "other", JobRunSucceeded, Result{})
	f.tick(time.Hour)
	f.round(t)
	assertElapsed(t, f, run.ID, 6*time.Second, 6*time.Second)
	if err := f.engine.ResumeRun(t.Context(), run.ID); err != nil {
		t.Fatal(err)
	}
	f.tick(time.Hour)
	f.round(t)
	assertElapsed(t, f, run.ID, 6*time.Second, 6*time.Second)
	if err := f.engine.ResumeWorkflow(t.Context(), "build"); err != nil {
		t.Fatal(err)
	}
	f.round(t)
	if err := f.engine.SetJobRunState(t.Context(), f.attempt(t, run.ID, "third").ID, JobRunRunning); err != nil {
		t.Fatal(err)
	}
	f.tick(5 * time.Second)
	f.round(t)
	if got := f.run(t, run.ID); got.Status.State != RunFailed || got.Status.Result.Failure.Kind != FailureTimeout {
		t.Fatalf("remaining step budget was reset on resume: %+v", got.Status)
	}
	if got := f.run(t, run.ID); !got.Status.StartTime.Equal(clockStart) || !got.Status.StepSince.Equal(clockStart) {
		t.Fatalf("pause changed historical timestamps: %+v", got.Status)
	}
}

func TestRunTiming_StarvationAndStartupDoNotConsumeRunBudget(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	spec := oneStep("compile", "one")
	spec.Timeout = Duration(10 * time.Second)
	spec.Steps[0].Jobs = append(spec.Steps[0].Jobs, job("two"))
	f.declare(t, "build", spec)
	run := f.start(t, "build", "one")
	f.round(t)
	if err := f.engine.SetJobRunState(t.Context(), f.attempt(t, run.ID, "one").ID, JobRunRunning); err != nil {
		t.Fatal(err)
	}
	f.tick(5 * time.Second)
	f.end(t, run.ID, "one", JobRunSucceeded, Result{})
	f.engine.cfg.MaxConcurrentJobs = 0
	f.tick(time.Hour)
	f.round(t)
	assertElapsed(t, f, run.ID, 5*time.Second, 5*time.Second)
	f.engine.cfg.MaxConcurrentJobs = 1
	f.round(t)
	f.tick(time.Hour)
	f.round(t)
	attempt := f.attempt(t, run.ID, "two")
	if err := f.engine.SetJobRunState(t.Context(), attempt.ID, JobRunStarting); err != nil {
		t.Fatal(err)
	}
	f.tick(time.Hour)
	f.round(t)
	assertElapsed(t, f, run.ID, 5*time.Second, 5*time.Second)
	if err := f.engine.SetJobRunState(t.Context(), attempt.ID, JobRunRunning); err != nil {
		t.Fatal(err)
	}
	f.tick(6 * time.Second)
	f.round(t)
	if got := f.run(t, run.ID); got.Status.State != RunFailed || got.Status.Result.Failure.Kind != FailureTimeout {
		t.Fatalf("run did not exhaust retained budget: %+v", got.Status)
	}
}

func TestRunTiming_RetryDelayCountsOnlyUntilEligible(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	spec := oneStep("compile", "one")
	spec.Timeout = Duration(30 * time.Second)
	f.retry(RetryPolicy{Attempts: 2, Delay: Duration(20 * time.Second)})
	f.declare(t, "build", spec)
	run := f.start(t, "build", "one")
	f.round(t)
	if err := f.engine.SetJobRunState(t.Context(), f.attempt(t, run.ID, "one").ID, JobRunRunning); err != nil {
		t.Fatal(err)
	}
	f.tick(5 * time.Second)
	f.end(t, run.ID, "one", JobRunFailed, Result{Failure: Failure{Kind: FailureWorkerLost}})
	f.engine.cfg.MaxConcurrentJobs = 0
	f.tick(time.Hour)
	f.round(t)
	assertElapsed(t, f, run.ID, 25*time.Second, 25*time.Second)
	f.engine.cfg.MaxConcurrentJobs = 1
	f.round(t)
	if err := f.engine.SetJobRunState(t.Context(), f.attempt(t, run.ID, "one").ID, JobRunRunning); err != nil {
		t.Fatal(err)
	}
	f.tick(6 * time.Second)
	f.round(t)
	if got := f.run(t, run.ID); got.Status.State != RunFailed || got.Status.Result.Failure.Kind != FailureTimeout {
		t.Fatalf("retry wait escaped run budget: %+v", got.Status)
	}
}

func TestRunTiming_ReservedRetryExhaustsBudgetWhileProjectPaused(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	spec := oneStep("probe", "probe")
	spec.Timeout = Duration(10 * time.Second)
	f.retry(RetryPolicy{Attempts: 2, Delay: Duration(time.Minute)})
	f.declareReserved(t, "ordos-selftest", spec)
	run := f.start(t, "ordos-selftest", "check")
	f.round(t)
	if err := f.engine.SetJobRunState(t.Context(), f.attempt(t, run.ID, "probe").ID, JobRunRunning); err != nil {
		t.Fatal(err)
	}
	f.end(t, run.ID, "probe", JobRunFailed, Result{Failure: Failure{Kind: FailureWorkerLost}})
	if err := f.engine.Pause(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.tick(11 * time.Second)
	f.round(t)
	if got := f.run(t, run.ID); got.Status.State != RunFailed || got.Status.Result.Failure.Kind != FailureTimeout {
		t.Fatalf("reserved retry escaped run budget during project pause: %+v", got.Status)
	}
}

func assertElapsed(t *testing.T, f *project, id string, run, step time.Duration) {
	t.Helper()
	timing, err := f.store.GetRunTiming(t.Context(), id, f.at)
	if err != nil || timing.RunElapsed != run || timing.StepElapsed != step {
		t.Fatalf("timing = %+v, %v; want run %s step %s", timing, err, run, step)
	}
}
