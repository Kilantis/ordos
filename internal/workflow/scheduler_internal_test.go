package workflow

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// threeJobs creates a step larger than the capacity used by these tests.
func threeJobs() Spec[string] {
	return Spec[string]{Steps: []Step[string]{{
		Name: "compile",
		Jobs: []Job[string]{job("one"), job("other"), job("third")},
	}}}
}

func TestRunScheduler_CapacityLimit(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 2})
	f.declare(t, "build", threeJobs())
	run := f.start(t, "build", "one")
	f.round(t)

	taken, err := f.store.ListTakenSlots(t.Context())
	if err != nil {
		t.Fatalf("reading occupied slots: %v", err)
	}
	slices.Sort(taken)
	if !slices.Equal(taken, []int{1, 2}) {
		t.Errorf("occupied slots = %v, want [1 2]", taken)
	}
	waiting := 0
	for _, name := range []string{"one", "other", "third"} {
		if f.attempt(t, run.ID, name).Status.State == JobRunQueued {
			waiting++
		}
	}
	if waiting != 1 {
		t.Errorf("queued jobs = %d, want 1 beyond capacity", waiting)
	}
}

func TestRunScheduler_ActiveRunsFirst(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 2})
	f.declare(t, "build", threeJobs())
	active := f.start(t, "build", "one")
	f.round(t)
	waiting := f.start(t, "build", "two")

	// The active run's queued job gets the newly released slot.
	f.end(t, active.ID, "one", JobRunSucceeded, Result{})
	f.round(t)

	if state := f.run(t, waiting.ID).Status.State; state != RunQueued {
		t.Errorf("waiting run state = %s, want queued", state)
	}
	for _, name := range []string{"other", "third"} {
		if state := f.attempt(t, active.ID, name).Status.State; state != JobRunCreating {
			t.Errorf("active run job %s state = %s, want creating", name, state)
		}
	}
}

func TestRunScheduler_GroupConflict(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 2})
	f.declare(t, "build", oneStep("compile", "one"))
	run := f.start(t, "build", "one")
	f.store.refuseStart[run.ID] = ErrGroupTaken

	f.round(t)
	if state := f.run(t, run.ID).Status.State; state != RunQueued {
		t.Errorf("want the run to stay in the queue, got %s", state)
	}

	delete(f.store.refuseStart, run.ID)
	f.round(t)
	if state := f.run(t, run.ID).Status.State; state != RunRunning {
		t.Errorf("want the run to start once the group is free, got %s", state)
	}
}

func TestRunScheduler_JobTimeout(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1, Limits: Limits{MaxJobDuration: Duration(time.Hour)}})
	spec := oneStep("compile", "one")
	spec.Steps[0].Jobs[0].Timeout = Duration(5 * time.Minute)
	f.declare(t, "build", spec)
	run := f.start(t, "build", "one")
	f.round(t)
	attempt := f.attempt(t, run.ID, "one")
	if err := f.engine.SetJobRunState(t.Context(), attempt.ID, JobRunRunning); err != nil {
		t.Fatalf("setting the attempt running: %v", err)
	}

	f.tick(6 * time.Minute)
	f.round(t)
	ended := f.attempt(t, run.ID, "one")
	if ended.Status.State != JobRunFailed || ended.Status.Result.Failure.Kind != FailureTimeout {
		t.Errorf("attempt after execution timeout = %+v, want failed with timeout", ended.Status)
	}
	if !slices.Contains(f.runtime.stopped, attempt.ID) {
		t.Errorf("runtime stop calls = %v, want attempt %s", f.runtime.stopped, attempt.ID)
	}
	if state := f.run(t, run.ID).Status.State; state != RunFailed {
		t.Errorf("want the run failed, got %s", state)
	}
}

func TestRunScheduler_CreationTimeout(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1, Limits: Limits{Creating: Duration(time.Minute)}})
	f.declare(t, "build", oneStep("compile", "one"))
	run := f.start(t, "build", "one")
	f.round(t)

	f.tick(30 * time.Second)
	f.round(t)
	if state := f.attempt(t, run.ID, "one").Status.State; state != JobRunCreating {
		t.Fatalf("attempt before creation timeout = %s, want creating", state)
	}
	f.tick(time.Minute)
	f.round(t)
	if state := f.attempt(t, run.ID, "one").Status.State; state != JobRunFailed {
		t.Errorf("attempt after creation timeout = %s, want failed", state)
	}
}

func TestRunScheduler_TimeoutKeepsRuntimeDiagnostic(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1, Limits: Limits{Creating: Duration(time.Second)}})
	f.declare(t, "build", oneStep("compile", "one"))
	run := f.start(t, "build", "one")
	f.round(t)
	f.runtime.stopDiagnostic = "ImagePullBackOff: registry unavailable"
	f.tick(2 * time.Second)
	f.round(t)
	result := f.attempt(t, run.ID, "one").Status.Result
	if result.Failure.Kind != FailureCreate || !strings.Contains(result.Detail, "exceeded") || !strings.Contains(result.Detail, f.runtime.stopDiagnostic) {
		t.Fatalf("timeout lost runtime cause: %+v", result)
	}
	entries := f.history(t, run.ID, HistoryTimeoutHit)
	if len(entries) != 1 || entries[0].Detail != result.Detail {
		t.Fatalf("timeout history = %+v, want final diagnostic", entries)
	}
}

func TestRunScheduler_RunTimeout(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1, Limits: Limits{Run: Duration(time.Hour)}})
	spec := oneStep("compile", "one")
	spec.Timeout = Duration(10 * time.Minute)
	f.declare(t, "build", spec)
	run := f.start(t, "build", "one")
	f.round(t)
	attempt := f.attempt(t, run.ID, "one")
	if err := f.engine.SetJobRunState(t.Context(), attempt.ID, JobRunRunning); err != nil {
		t.Fatal(err)
	}

	f.tick(11 * time.Minute)
	f.round(t)
	ended := f.run(t, run.ID)
	if ended.Status.State != RunFailed || ended.Status.Result.Failure.Kind != FailureTimeout {
		t.Errorf("run after timeout = %+v, want failed with timeout", ended.Status)
	}
	if !slices.Contains(f.runtime.stopped, attempt.ID) {
		t.Errorf("runtime stop calls = %v, want attempt %s", f.runtime.stopped, attempt.ID)
	}
}

func TestRunScheduler_PausedWorkflow(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 2})
	f.declare(t, "build", threeJobs())
	active := f.start(t, "build", "one")
	f.round(t)
	waiting := f.start(t, "build", "two")

	if err := f.engine.PauseWorkflow(t.Context(), "build"); err != nil {
		t.Fatalf("pausing the workflow: %v", err)
	}
	f.end(t, active.ID, "one", JobRunSucceeded, Result{})
	f.round(t)

	if state := f.run(t, waiting.ID).Status.State; state != RunQueued {
		t.Errorf("want no run of a paused workflow to start, got %s", state)
	}
	if state := f.attempt(t, active.ID, "third").Status.State; state != JobRunQueued {
		t.Errorf("job in paused workflow = %s, want queued", state)
	}

	if err := f.engine.ResumeWorkflow(t.Context(), "build"); err != nil {
		t.Fatalf("resuming the workflow: %v", err)
	}
	f.round(t)
	if state := f.attempt(t, active.ID, "third").Status.State; state != JobRunCreating {
		t.Errorf("job after workflow resume = %s, want creating", state)
	}
}

// Creation failure releases capacity and follows normal retry policy.
func TestRunScheduler_CreationFailure(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	spec := oneStep("compile", "one")
	f.retry(RetryPolicy{Attempts: 2})
	f.declare(t, "build", spec)
	run := f.start(t, "build", "one")
	f.runtime.refuse = errors.New("no such image")

	f.round(t)
	attempts := f.attempts(t, run.ID, "one")
	if len(attempts) != 2 {
		t.Fatalf("attempt count after creation failure = %d, want 2", len(attempts))
	}
	if attempts[0].Status.Result.Failure.Kind != FailureCreate {
		t.Errorf("first attempt result = %+v, want creation failure", attempts[0].Status.Result)
	}
	taken, err := f.store.ListTakenSlots(t.Context())
	if err != nil {
		t.Fatalf("reading occupied slots: %v", err)
	}
	if len(taken) != 0 {
		t.Errorf("occupied slots after creation failure = %v, want none", taken)
	}
}

func TestRunScheduler_EmptyStep(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "build", Spec[string]{Steps: []Step[string]{
		{Name: "open"},
		{Name: "compile", Jobs: []Job[string]{job("one")}},
	}})
	run := f.start(t, "build", "one")
	f.round(t)

	if step := f.run(t, run.ID).Status.Step; step != "compile" {
		t.Fatalf("step after empty step = %s, want compile", step)
	}
	if state := f.attempt(t, run.ID, "one").Status.State; state != JobRunCreating {
		t.Errorf("job after empty step = %s, want creating", state)
	}
}

func TestRunScheduler_RecoversCompletedStep(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "build", Spec[string]{Steps: []Step[string]{
		{Name: "compile", Jobs: []Job[string]{job("one")}},
		{Name: "publish", Jobs: []Job[string]{job("other")}},
	}})
	run := f.start(t, "build", "one")
	f.round(t)

	// Simulate a crash after recording completion but before advancing the run.
	attempt := f.attempt(t, run.ID, "one")
	state, at := JobRunSucceeded, f.at
	if err := f.store.UpdateJobRun(t.Context(), attempt.ID, attempt.Status.State, JobRunUpdate{State: &state, StateSince: &at, EndedAt: &at}); err != nil {
		t.Fatalf("record attempt completion directly in store: %v", err)
	}

	f.round(t)
	if step := f.run(t, run.ID).Status.Step; step != "publish" {
		t.Errorf("step after recovery round = %s, want publish", step)
	}
}

func TestRunScheduler_RetriesDoNotResetStepTimeout(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	spec := oneStep("compile", "one")
	spec.Steps[0].Timeout = Duration(10 * time.Minute)
	f.retry(RetryPolicy{Attempts: 5})
	f.declare(t, "build", spec)
	run := f.start(t, "build", "one")
	f.round(t)

	// Each attempt is younger than the step timeout, but total time exceeds it.
	for range 3 {
		if err := f.engine.SetJobRunState(t.Context(), f.attempt(t, run.ID, "one").ID, JobRunRunning); err != nil {
			t.Fatal(err)
		}
		f.tick(4 * time.Minute)
		f.end(t, run.ID, "one", JobRunFailed, Result{Failure: Failure{Kind: FailureWorkerLost, ExitCode: 1}})
		f.round(t)
	}

	completed := f.run(t, run.ID)
	if completed.Status.State != RunFailed || completed.Status.Result.Failure.Kind != FailureTimeout {
		t.Errorf("run after step timeout = %+v, want failed with timeout", completed.Status)
	}
}

func TestRunScheduler_SkipsConcurrentClaims(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 2})
	f.declare(t, "build", Spec[string]{Steps: []Step[string]{{
		Name: "compile",
		Jobs: []Job[string]{job("one"), job("other"), job("third"), job("fourth")},
	}}})
	first := f.start(t, "build", "one")
	second := f.start(t, "build", "two")
	// Simulate another server starting the first run after the queue read.
	f.store.refuseStart[first.ID] = ErrRunLeftQueue

	f.round(t)
	if state := f.run(t, second.ID).Status.State; state != RunRunning {
		t.Fatalf("next run state after lost claim = %s, want running", state)
	}

	// Repeat for attempts: a lost claim must leave capacity for the next job.
	f.end(t, second.ID, "one", JobRunSucceeded, Result{})
	f.end(t, second.ID, "other", JobRunSucceeded, Result{})
	f.store.refuseSlot[f.attempt(t, second.ID, "third").ID] = ErrJobRunLeftQueue

	f.round(t)
	if state := f.attempt(t, second.ID, "fourth").Status.State; state != JobRunCreating {
		t.Errorf("next attempt state after lost claim = %s, want creating", state)
	}
	if state := f.attempt(t, second.ID, "third").Status.State; state != JobRunQueued {
		t.Errorf("attempt state after lost claim = %s, want queued", state)
	}
}

func TestRunScheduler_ContinuesAfterRunError(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 2})
	f.declare(t, "build", oneStep("compile", "one"))
	broken := f.start(t, "build", "one")
	f.round(t)

	// A failed snapshot read must not block unrelated runs.
	f.store.refuseDefinition[broken.ID] = errors.New("snapshot unavailable")
	healthy := f.start(t, "build", "two")

	err := f.engine.RunScheduler(t.Context())
	if err == nil {
		t.Fatal("scheduler omitted the invalid run error")
	}
	if !strings.Contains(err.Error(), broken.ID) {
		t.Errorf("scheduler error %q omits affected run ID", err.Error())
	}
	if state := f.run(t, healthy.ID).Status.State; state != RunRunning {
		t.Errorf("unaffected run state = %s, want running", state)
	}
	if state := f.attempt(t, healthy.ID, "one").Status.State; state != JobRunCreating {
		t.Errorf("unaffected job state after scheduling = %s, want creating", state)
	}
}

// Eligibility filtering must happen before the slot-sized query limit.
func TestRunScheduler_PausedWorkflowDoesNotBlockOthers(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "paused", Spec[string]{Steps: []Step[string]{{
		Name: "compile",
		Jobs: []Job[string]{job("one"), job("other")},
	}}})
	f.declare(t, "later", oneStep("compile", "third"))
	pausedRun := f.start(t, "paused", "one")
	f.round(t)

	if err := f.engine.PauseWorkflow(t.Context(), "paused"); err != nil {
		t.Fatalf("pausing the workflow: %v", err)
	}
	activeRun := f.start(t, "later", "two")
	// Release a slot while the paused workflow still has an older queued job.
	f.end(t, pausedRun.ID, "one", JobRunSucceeded, Result{})
	f.round(t)
	f.round(t)

	if state := f.run(t, activeRun.ID).Status.State; state != RunRunning {
		t.Fatalf("unpaused workflow run state = %s, want running", state)
	}
	if state := f.attempt(t, activeRun.ID, "third").Status.State; state != JobRunCreating {
		t.Errorf("job state after slot release = %s, want creating", state)
	}
	if state := f.attempt(t, pausedRun.ID, "other").Status.State; state != JobRunQueued {
		t.Errorf("paused workflow attempt state = %s, want queued", state)
	}
}

// Occupied slot numbers above a reduced capacity still count toward occupancy.
func TestRunScheduler_ReducedCapacity(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 2})
	f.declare(t, "build", threeJobs())
	run := f.start(t, "build", "one")
	f.round(t)
	// Free slot one while slot two remains occupied.
	f.end(t, run.ID, "one", JobRunSucceeded, Result{})

	// Reduce capacity to one without restarting the active job.
	smaller := New[string](f.runtime, f.store, Config{MaxConcurrentJobs: 1})
	smaller.now = func() time.Time { return f.at }
	if err := smaller.RunScheduler(t.Context()); err != nil {
		t.Fatalf("schedule with reduced capacity: %v", err)
	}

	if state := f.attempt(t, run.ID, "third").Status.State; state != JobRunQueued {
		t.Errorf("job state at reduced capacity = %s, want queued", state)
	}
	taken, err := f.store.ListTakenSlots(t.Context())
	if err != nil {
		t.Fatalf("reading occupied slots: %v", err)
	}
	if len(taken) != 1 {
		t.Errorf("occupied slots after capacity reduction = %v, want one slot", taken)
	}
}

// Success reported during shutdown must not be overwritten or logged as timeout.
func TestRunScheduler_SuccessDuringStop(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1, Limits: Limits{MaxJobDuration: Duration(time.Hour)}})
	spec := oneStep("compile", "one")
	spec.Steps[0].Jobs[0].Timeout = Duration(5 * time.Minute)
	f.declare(t, "build", spec)
	run := f.start(t, "build", "one")
	f.round(t)
	attempt := f.attempt(t, run.ID, "one")
	if err := f.engine.SetJobRunState(t.Context(), attempt.ID, JobRunRunning); err != nil {
		t.Fatalf("setting the attempt running: %v", err)
	}
	// Inject completion before the runtime's Stop call returns.
	f.runtime.stopping = func(id string) {
		if err := f.engine.EndJobRun(t.Context(), id, JobRunSucceeded, Result{}); err != nil {
			t.Errorf("ending the attempt while it was being stopped: %v", err)
		}
	}

	f.tick(6 * time.Minute)
	f.round(t)

	if state := f.attempt(t, run.ID, "one").Status.State; state != JobRunSucceeded {
		t.Errorf("attempt state after concurrent completion and stop = %s, want succeeded", state)
	}
	if state := f.run(t, run.ID).Status.State; state != RunSucceeded {
		t.Errorf("run state after concurrent completion and stop = %s, want succeeded", state)
	}
	if lines := f.history(t, run.ID, HistoryTimeoutHit); len(lines) != 0 {
		t.Errorf("timeout history after success = %v, want none", lines)
	}
}

// A missing-container Stop error is harmless after a recorded terminal outcome.
func TestRunScheduler_CompletionDuringFailedStop(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1, Limits: Limits{MaxJobDuration: Duration(time.Hour)}})
	spec := oneStep("compile", "one")
	spec.Steps[0].Jobs[0].Timeout = Duration(5 * time.Minute)
	f.declare(t, "build", spec)
	run := f.start(t, "build", "one")
	f.round(t)
	attempt := f.attempt(t, run.ID, "one")
	if err := f.engine.SetJobRunState(t.Context(), attempt.ID, JobRunRunning); err != nil {
		t.Fatalf("setting the attempt running: %v", err)
	}
	f.runtime.refuseStop = errors.New("container not found and no launch in progress")
	f.runtime.stopping = func(id string) {
		failed, at := JobRunFailed, f.at
		if err := f.store.UpdateJobRun(t.Context(), id, JobRunRunning, JobRunUpdate{
			State: &failed, StateSince: &at, EndedAt: &at,
		}); err != nil {
			t.Errorf("ending the attempt while it was being stopped: %v", err)
		}
	}

	f.tick(6 * time.Minute)
	if err := f.engine.RunScheduler(t.Context()); err != nil {
		t.Fatalf("scheduler reported stop failure after concurrent completion: %v", err)
	}
	if state := f.attempt(t, run.ID, "one").Status.State; state != JobRunFailed {
		t.Errorf("concurrently completed attempt state = %s, want failed", state)
	}
	if lines := f.history(t, run.ID, HistoryTimeoutHit); len(lines) != 0 {
		t.Errorf("timeout history after concurrent completion = %v, want none", lines)
	}
}

func TestRunScheduler_TimeoutHistoryOrder(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1, Limits: Limits{MaxJobDuration: Duration(time.Hour)}})
	spec := oneStep("compile", "one")
	spec.Steps[0].Jobs[0].Timeout = Duration(5 * time.Minute)
	f.declare(t, "build", spec)
	run := f.start(t, "build", "one")
	f.round(t)
	if err := f.engine.SetJobRunState(t.Context(), f.attempt(t, run.ID, "one").ID, JobRunRunning); err != nil {
		t.Fatalf("setting the attempt running: %v", err)
	}
	f.tick(6 * time.Minute)
	f.round(t)

	kinds := f.kinds(t, run.ID)
	hit, ended := slices.Index(kinds, HistoryTimeoutHit), slices.Index(kinds, HistoryJobRunEnded)
	if hit < 0 || ended < 0 || hit > ended {
		t.Errorf("job history = %v, want timeout before attempt ending", kinds)
	}

	// Run timeouts use the same cause-before-ending history order.
	g := newProject(Config{MaxConcurrentJobs: 1, Limits: Limits{Run: Duration(time.Hour)}})
	runSpec := oneStep("compile", "one")
	runSpec.Timeout = Duration(10 * time.Minute)
	g.declare(t, "build", runSpec)
	other := g.start(t, "build", "one")
	g.round(t)
	if err := g.engine.SetJobRunState(t.Context(), g.attempt(t, other.ID, "one").ID, JobRunRunning); err != nil {
		t.Fatal(err)
	}
	g.tick(11 * time.Minute)
	g.round(t)

	kinds = g.kinds(t, other.ID)
	hit, ended = slices.Index(kinds, HistoryTimeoutHit), slices.Index(kinds, HistoryRunEnded)
	if hit < 0 || ended < 0 || hit > ended {
		t.Errorf("run history = %v, want timeout before run ending", kinds)
	}
}
