package workflow

import (
	"errors"
	"testing"
	"time"
)

func TestSetJobRunState_ForwardOnly(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "build", oneStep("compile", "one"))
	run := f.start(t, "build", "one")
	f.round(t)
	attempt := f.attempt(t, run.ID, "one")

	// Missing intermediate runtime reports must not prevent forward progress.
	if err := f.engine.SetJobRunState(t.Context(), attempt.ID, JobRunRunning); err != nil {
		t.Fatalf("setting the attempt running: %v", err)
	}
	if err := f.engine.SetJobRunState(t.Context(), attempt.ID, JobRunStarting); err == nil {
		t.Error("backward state transition succeeded")
	}
	f.end(t, run.ID, "one", JobRunSucceeded, Result{})
	err := f.engine.SetJobRunState(t.Context(), attempt.ID, JobRunRunning)
	if fields := refusedFields(t, err); len(fields) != 1 || fields[0] != "state" {
		t.Errorf("validation fields = %v, want [state]", fields)
	}
}

func TestEndJobRun_RejectsLateReport(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "build", oneStep("compile", "one"))
	run := f.start(t, "build", "one")
	f.round(t)
	attempt := f.attempt(t, run.ID, "one")
	f.end(t, run.ID, "one", JobRunSucceeded, Result{})

	err := f.engine.EndJobRun(t.Context(), attempt.ID, JobRunFailed, Result{Failure: Failure{Kind: FailureRuntimeLost}})
	if fields := refusedFields(t, err); len(fields) != 1 || fields[0] != "state" {
		t.Errorf("validation fields = %v, want [state]", fields)
	}
	if state := f.attempt(t, run.ID, "one").Status.State; state != JobRunSucceeded {
		t.Errorf("state after late report = %s, want succeeded", state)
	}
}

// A retry is a new record with its own deadline; earlier outcomes remain intact.
func TestEndJobRun_RetryBackoff(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	spec := oneStep("compile", "one")
	f.retry(RetryPolicy{Attempts: 2, Delay: Duration(30 * time.Second)})
	f.declare(t, "build", spec)
	run := f.start(t, "build", "one")
	f.round(t)
	f.end(t, run.ID, "one", JobRunFailed, Result{Failure: Failure{Kind: FailureWorkerLost, ExitCode: 2}})

	attempts := f.attempts(t, run.ID, "one")
	if len(attempts) != 2 {
		t.Fatalf("want a row for each attempt, got %d", len(attempts))
	}
	if attempts[0].Status.State != JobRunFailed || attempts[0].Status.Result.Failure.ExitCode != 2 {
		t.Errorf("original attempt status = %+v, want failed with exit code 2", attempts[0].Status)
	}
	if attempts[1].Spec.Attempt != 2 || attempts[1].Status.State != JobRunQueued {
		t.Errorf("retry = %+v, want attempt 2 in queued state", attempts[1])
	}
	if want := clockStart.Add(30 * time.Second); !attempts[1].Status.StartNotBefore.Equal(want) {
		t.Errorf("retry start deadline = %s, want %s", attempts[1].Status.StartNotBefore, want)
	}

	// Retry becomes eligible on the first scheduler round after its deadline.
	f.round(t)
	if state := f.attempt(t, run.ID, "one").Status.State; state != JobRunQueued {
		t.Errorf("attempt state before retry deadline = %s, want queued", state)
	}
	f.tick(31 * time.Second)
	f.round(t)
	if state := f.attempt(t, run.ID, "one").Status.State; state != JobRunCreating {
		t.Errorf("attempt state after retry delay = %s, want creating", state)
	}
}

func TestEndJobRun_ExhaustedRetries(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	spec := oneStep("compile", "one")
	spec.Steps[0].Transitions = []Transition{{On: "again", Step: "compile"}}
	f.declare(t, "build", spec)
	run := f.start(t, "build", "one")
	f.round(t)
	f.end(t, run.ID, "one", JobRunFailed, Result{Failure: Failure{Kind: FailureExited, ExitCode: 1}})

	completed := f.run(t, run.ID)
	if completed.Status.State != RunFailed {
		t.Fatalf("want the run failed, got %s", completed.Status.State)
	}
	if completed.Status.Result.Failure.Kind != FailureExited {
		t.Errorf("run result = %+v, want failure kind exited", completed.Status.Result)
	}
	if len(f.attempts(t, run.ID, "one")) != 1 {
		t.Error("failed run created additional attempts")
	}
}

func TestEndJobRun_RetriesWhilePeerIsRunning(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 3})
	one, two := job("one"), job("two")
	f.retry(RetryPolicy{Attempts: 2, Delay: Duration(10 * time.Second)})
	f.declare(t, "build", Spec[string]{Steps: []Step[string]{{Name: "compile", Jobs: []Job[string]{one, two, job("peer")}}}})
	run := f.start(t, "build", "one")
	f.round(t)
	peer := f.attempt(t, run.ID, "peer")
	if err := f.engine.SetJobRunState(t.Context(), peer.ID, JobRunRunning); err != nil {
		t.Fatal(err)
	}
	f.end(t, run.ID, "one", JobRunFailed, Result{Failure: Failure{Kind: FailureWorkerLost}})
	f.tick(5 * time.Second)
	f.end(t, run.ID, "two", JobRunFailed, Result{Failure: Failure{Kind: FailureWorkerLost}})
	for _, name := range []string{"one", "two"} {
		if attempts := f.attempts(t, run.ID, name); len(attempts) != 2 || attempts[1].Status.State != JobRunQueued {
			t.Fatalf("%s attempts = %+v, want independent queued retry", name, attempts)
		}
	}
	f.tick(6 * time.Second)
	f.round(t)
	if f.attempt(t, run.ID, "one").Status.State != JobRunCreating || f.attempt(t, run.ID, "two").Status.State != JobRunQueued {
		t.Fatal("retry delays were not respected independently")
	}
	f.tick(10 * time.Second)
	f.round(t)
	if f.attempt(t, run.ID, "two").Status.State != JobRunCreating || f.attempt(t, run.ID, "peer").Status.State != JobRunRunning {
		t.Fatal("second retry did not start alongside its active peer")
	}
}

func TestEndJobRun_WaitsForOtherJobs(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 2})
	f.declare(t, "build", Spec[string]{Steps: []Step[string]{{
		Name: "compile",
		Jobs: []Job[string]{job("one"), job("other")},
	}}})
	run := f.start(t, "build", "one")
	f.round(t)

	f.end(t, run.ID, "one", JobRunFailed, Result{Failure: Failure{Kind: FailureExited, ExitCode: 1}})
	if state := f.run(t, run.ID).Status.State; state != RunRunning {
		t.Fatalf("run with an active peer job = %s, want running", state)
	}
	if len(f.runtime.stopped) != 0 {
		t.Errorf("stop calls after peer failure = %v, want none", f.runtime.stopped)
	}
	f.end(t, run.ID, "other", JobRunSucceeded, Result{})
	if state := f.run(t, run.ID).Status.State; state != RunFailed {
		t.Errorf("run state after all step jobs ended = %s, want failed", state)
	}
}

func TestEndJobRun_DefaultStepOrder(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "build", Spec[string]{Steps: []Step[string]{
		{Name: "compile", Jobs: []Job[string]{job("one")}},
		{Name: "publish", Jobs: []Job[string]{job("other")}},
	}})
	run := f.start(t, "build", "one")
	f.round(t)
	f.end(t, run.ID, "one", JobRunSucceeded, Result{})

	if step := f.run(t, run.ID).Status.Step; step != "publish" {
		t.Fatalf("next step = %s, want publish", step)
	}
	f.round(t)
	f.end(t, run.ID, "other", JobRunSucceeded, Result{})
	if state := f.run(t, run.ID).Status.State; state != RunSucceeded {
		t.Errorf("want the run to succeed at its last step, got %s", state)
	}
}

func TestEndJobRun_OutputJobSelectsTransition(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 2})
	outputJob := job("one")
	outputJob.SetsOutput = true
	f.declare(t, "build", Spec[string]{Steps: []Step[string]{
		{
			Name:        "compile",
			Jobs:        []Job[string]{outputJob, job("other")},
			Transitions: []Transition{{On: "review", Step: "review"}},
		},
		{Name: "publish", Jobs: []Job[string]{job("third")}},
		{Name: "review", Jobs: []Job[string]{job("fourth")}},
	}})
	run := f.start(t, "build", "one")
	f.round(t)

	f.end(t, run.ID, "other", JobRunSucceeded, Result{Action: "publish"})
	f.end(t, run.ID, "one", JobRunSucceeded, Result{Action: "review"})
	if step := f.run(t, run.ID).Status.Step; step != "review" {
		t.Errorf("step selected by output job = %s, want review", step)
	}
}

func TestEndJobRun_WorkflowHandover(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "deploy", oneStep("push", "other"))
	outputJob := job("one")
	outputJob.SetsOutput = true
	f.declare(t, "build", Spec[string]{Steps: []Step[string]{{
		Name:        "compile",
		Jobs:        []Job[string]{outputJob},
		Transitions: []Transition{{On: "ship", Workflow: "deploy"}},
	}}})
	run := f.start(t, "build", "one")
	f.round(t)
	f.end(t, run.ID, "one", JobRunSucceeded, Result{Action: "ship", OutputContent: "the tag"})

	if state := f.run(t, run.ID).Status.State; state != RunSucceeded {
		t.Fatalf("handover source state = %s, want succeeded", state)
	}
	page, err := f.engine.ListRuns(t.Context(), RunQuery{WorkflowID: "deploy", Limit: maxPage})
	if err != nil {
		t.Fatalf("reading the runs of deploy: %v", err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("destination run count = %d, want 1", len(page.Items))
	}
	destination := page.Items[0]
	if destination.Status.State != RunQueued || destination.Status.Step != "push" {
		t.Errorf("destination state/step = %s/%s, want queued/push", destination.Status.State, destination.Status.Step)
	}
	if destination.Spec.Element != run.Spec.Element {
		t.Errorf("destination element = %+v, want %+v", destination.Spec.Element, run.Spec.Element)
	}
	want := Event{Name: "ship", Content: "the tag", At: f.at,
		Source: EventSource{Kind: "transition", WorkflowID: "build", RunID: run.ID, Step: "compile", StepEntry: 1}}
	if len(destination.Spec.Events) != 1 || destination.Spec.Events[0] != want {
		t.Errorf("destination events = %+v, want [%+v]", destination.Spec.Events, want)
	}
	if len(destination.Status.Followed) != 1 || destination.Status.Followed[0].Workflow != "build" {
		t.Errorf("handover transition history = %+v, want source workflow build", destination.Status.Followed)
	}
}

// The transition maps a job action to the destination event name.
func TestEndJobRun_ExplicitEventName(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "deploy", oneStep("push", "other"))
	outputJob := job("one")
	outputJob.SetsOutput = true
	f.declare(t, "build", Spec[string]{Steps: []Step[string]{{
		Name:        "compile",
		Jobs:        []Job[string]{outputJob},
		Transitions: []Transition{{On: "ship", Workflow: "deploy", Emits: "shipped"}},
	}}})
	run := f.start(t, "build", "one")
	f.round(t)
	f.end(t, run.ID, "one", JobRunSucceeded, Result{Action: "ship", OutputContent: "the tag"})

	page, err := f.engine.ListRuns(t.Context(), RunQuery{WorkflowID: "deploy", Limit: maxPage})
	if err != nil {
		t.Fatalf("reading the runs of deploy: %v", err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("destination run count = %d, want 1", len(page.Items))
	}
	want := Event{Name: "shipped", Content: "the tag", At: f.at,
		Source: EventSource{Kind: "transition", WorkflowID: "build", RunID: run.ID, Step: "compile", StepEntry: 1}}
	if events := page.Items[0].Spec.Events; len(events) != 1 || events[0] != want {
		t.Errorf("destination events = %+v, want [%+v]", events, want)
	}
}

func TestEndJobRun_LocalLoopLimit(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	outputJob := job("one")
	outputJob.SetsOutput = true
	f.declare(t, "build", Spec[string]{Steps: []Step[string]{{
		Name:        "compile",
		Jobs:        []Job[string]{outputJob},
		Transitions: []Transition{{On: "again", Step: "compile"}},
	}}})
	run := f.start(t, "build", "one")
	f.round(t)

	// A zero repetition limit still permits the first traversal.
	f.end(t, run.ID, "one", JobRunSucceeded, Result{Action: "again"})
	if state := f.run(t, run.ID).Status.State; state != RunRunning {
		t.Fatalf("run state after first loop traversal = %s, want running", state)
	}
	if len(f.attempts(t, run.ID, "one")) != 2 {
		t.Fatalf("attempt count after step reentry = %d, want 2", len(f.attempts(t, run.ID, "one")))
	}
	f.round(t)
	f.end(t, run.ID, "one", JobRunSucceeded, Result{Action: "again"})
	completed := f.run(t, run.ID)
	if completed.Status.State != RunFailed {
		t.Errorf("run state after loop limit exceeded = %s, want failed", completed.Status.State)
	}
	if completed.Status.Result.Detail == "" {
		t.Error("loop-limit failure has no detail")
	}
}

// Wrap-up waits for the other jobs and consumes capacity like an ordinary job.
func TestEndJobRun_WrapUpRunsLast(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 2})
	wrap := job("wrap")
	f.declare(t, "build", Spec[string]{Steps: []Step[string]{{
		Name:      "compile",
		Jobs:      []Job[string]{job("one"), job("other")},
		WrapUpJob: &wrap,
	}}})
	run := f.start(t, "build", "one")
	f.round(t)
	if len(f.attempts(t, run.ID, "wrap")) != 0 {
		t.Fatal("wrap-up attempt created before all regular jobs ended")
	}

	f.end(t, run.ID, "one", JobRunSucceeded, Result{})
	f.end(t, run.ID, "other", JobRunSucceeded, Result{})
	if state := f.attempt(t, run.ID, "wrap").Status.State; state != JobRunQueued {
		t.Fatalf("wrap-up job state after regular jobs ended = %s, want queued", state)
	}
	f.round(t)
	if state := f.attempt(t, run.ID, "wrap").Status.State; state != JobRunCreating {
		t.Errorf("wrap-up job state after scheduling = %s, want creating", state)
	}
	f.end(t, run.ID, "wrap", JobRunSucceeded, Result{})
	if state := f.run(t, run.ID).Status.State; state != RunSucceeded {
		t.Errorf("want the run to succeed once the step is wrapped up, got %s", state)
	}
}

// A previous visit's retry number must not supersede a new visit's first attempt.
func TestEndJobRun_IsolatesLoopAttempts(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	outputJob := job("one")
	outputJob.SetsOutput = true
	f.retry(RetryPolicy{Attempts: 2})
	f.declare(t, "build", Spec[string]{Steps: []Step[string]{{
		Name:        "compile",
		Jobs:        []Job[string]{outputJob},
		Transitions: []Transition{{On: "again", Step: "compile", LoopLimit: 3}},
	}}})
	run := f.start(t, "build", "one")
	f.round(t)

	// Retry the first visit, then loop back after that retry succeeds.
	f.end(t, run.ID, "one", JobRunFailed, Result{Failure: Failure{Kind: FailureWorkerLost, ExitCode: 1}})
	f.round(t)
	f.end(t, run.ID, "one", JobRunSucceeded, Result{Action: "again"})

	attempts := f.attempts(t, run.ID, "one")
	if len(attempts) != 3 {
		t.Fatalf("attempt count after retry and loop = %d, want 3", len(attempts))
	}
	if state := attempts[2].Status.State; state != JobRunQueued {
		t.Errorf("attempt in new step entry = %s, want queued", state)
	}
	if state := f.run(t, run.ID).Status.State; state != RunRunning {
		t.Errorf("run after loop transition = %s, want running", state)
	}
}

func TestEndJobRun_HistoryDistinguishesStepEntries(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	outputJob := job("one")
	outputJob.SetsOutput = true
	f.declare(t, "build", Spec[string]{Steps: []Step[string]{{
		Name:        "compile",
		Jobs:        []Job[string]{outputJob},
		Transitions: []Transition{{On: "again", Step: "compile", LoopLimit: 3}},
	}}})
	run := f.start(t, "build", "one")
	f.round(t)
	f.end(t, run.ID, "one", JobRunSucceeded, Result{Action: "again"})

	entered := f.history(t, run.ID, HistoryStepEntered)
	if len(entered) != 2 {
		t.Fatalf("step-entered history count = %d, want 2", len(entered))
	}
	if entered[0].Step != "compile" || entered[1].Step != "compile" {
		t.Fatalf("history step names = %s and %s, want compile for both", entered[0].Step, entered[1].Step)
	}
	if entered[0].StepEntry != 1 || entered[1].StepEntry != 2 {
		t.Errorf("step entry numbers = %d and %d, want 1 and 2", entered[0].StepEntry, entered[1].StepEntry)
	}
	// Transition history belongs to the source entry.
	followed := f.history(t, run.ID, HistoryTransitionFollowed)
	if len(followed) != 1 || followed[0].StepEntry != 1 {
		t.Errorf("transition history = %+v, want source step entry 1", followed)
	}
	// Attempt creation history belongs to each attempt's own entry.
	created := f.history(t, run.ID, HistoryJobRunCreated)
	if len(created) != 2 || created[0].StepEntry != 1 || created[1].StepEntry != 2 {
		t.Errorf("attempt history = %+v, want step entries 1 and 2", created)
	}
}

// Loop enforcement uses run state, so lost best-effort history cannot weaken it.
func TestEndJobRun_LoopLimitSurvivesHistoryFailure(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	outputJob := job("one")
	outputJob.SetsOutput = true
	f.declare(t, "build", Spec[string]{Steps: []Step[string]{{
		Name:        "compile",
		Jobs:        []Job[string]{outputJob},
		Transitions: []Transition{{On: "again", Step: "compile"}},
	}}})
	run := f.start(t, "build", "one")
	f.round(t)
	f.store.refuseHistory = errors.New("the history could not be written")

	// A zero repetition limit still permits the first traversal.
	f.end(t, run.ID, "one", JobRunSucceeded, Result{Action: "again"})
	if state := f.run(t, run.ID).Status.State; state != RunRunning {
		t.Fatalf("run state after first loop traversal = %s, want running", state)
	}
	f.round(t)
	f.end(t, run.ID, "one", JobRunSucceeded, Result{Action: "again"})
	if state := f.run(t, run.ID).Status.State; state != RunFailed {
		t.Errorf("run state after loop limit exceeded = %s, want failed", state)
	}
}

func TestEndJobRun_PauseDefersAdvancement(t *testing.T) {
	tests := []struct {
		name   string
		pause  func(*Engine[string]) error
		resume func(*Engine[string]) error
	}{
		{
			name:   "project",
			pause:  func(e *Engine[string]) error { return e.Pause(t.Context()) },
			resume: func(e *Engine[string]) error { return e.Resume(t.Context()) },
		},
		{
			name:   "workflow",
			pause:  func(e *Engine[string]) error { return e.PauseWorkflow(t.Context(), "build") },
			resume: func(e *Engine[string]) error { return e.ResumeWorkflow(t.Context(), "build") },
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newProject(Config{MaxConcurrentJobs: 1})
			f.declare(t, "build", Spec[string]{Steps: []Step[string]{
				{Name: "compile", Jobs: []Job[string]{job("one")}},
				{Name: "publish", Jobs: []Job[string]{job("other")}},
			}})
			run := f.start(t, "build", "one")
			f.round(t)

			if err := tc.pause(f.engine); err != nil {
				t.Fatalf("pausing %s: %v", tc.name, err)
			}
			f.end(t, run.ID, "one", JobRunSucceeded, Result{})
			if step := f.run(t, run.ID).Status.Step; step != "compile" {
				t.Errorf("step while paused = %s, want compile", step)
			}
			if len(f.attempts(t, run.ID, "other")) != 0 {
				t.Error("next step received an attempt while paused")
			}

			if err := tc.resume(f.engine); err != nil {
				t.Fatalf("resuming %s: %v", tc.name, err)
			}
			f.round(t)
			if step := f.run(t, run.ID).Status.Step; step != "publish" {
				t.Errorf("step after resume = %s, want publish", step)
			}
		})
	}
}

// A completion handler and scheduler derive the same retry; uniqueness allows one.
func TestEndJobRun_ConcurrentRetry(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 2})
	spec := oneStep("compile", "one")
	f.retry(RetryPolicy{Attempts: 2})
	f.declare(t, "build", spec)
	run := f.start(t, "build", "one")
	f.round(t)

	// Inject the competing scheduler before the completion handler inserts retry two.
	swept := false
	f.store.beforeCreateJobRuns = func(attempts []JobRun[string]) {
		if swept || len(attempts) != 1 || attempts[0].Spec.Attempt != 2 {
			return
		}
		swept = true
		if err := f.engine.RunScheduler(t.Context()); err != nil {
			t.Errorf("scheduling concurrently with completion: %v", err)
		}
	}
	f.end(t, run.ID, "one", JobRunFailed, Result{Failure: Failure{Kind: FailureWorkerLost, ExitCode: 1}})

	if !swept {
		t.Fatal("competing scheduler did not run before retry creation")
	}
	attempts := f.attempts(t, run.ID, "one")
	if len(attempts) != 2 {
		t.Fatalf("want the two attempts the policy allows, got %d: %+v", len(attempts), attempts)
	}
	if attempts[1].Spec.Attempt != 2 {
		t.Errorf("retry attempt number = %d, want 2", attempts[1].Spec.Attempt)
	}
	if started := len(f.runtime.started); started != 2 {
		t.Errorf("want a container for each attempt, got %d for 2 attempts", started)
	}
}

func TestEndJobRun_ConcurrentStepEntry(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 2})
	output := job("one")
	output.SetsOutput = true
	f.declare(t, "build", Spec[string]{Steps: []Step[string]{
		{
			Name:        "compile",
			Jobs:        []Job[string]{output},
			Transitions: []Transition{{On: "publish", Step: "publish"}},
		},
		{Name: "publish", Jobs: []Job[string]{job("two")}},
	}})
	run := f.start(t, "build", "one")
	f.round(t)

	// Enter the next step from a competing round before the original entry write.
	swept := false
	f.store.beforeEnterStep = func(string) {
		if swept {
			return
		}
		swept = true
		if err := f.engine.RunScheduler(t.Context()); err != nil {
			t.Errorf("scheduling concurrently with completion: %v", err)
		}
	}
	f.end(t, run.ID, "one", JobRunSucceeded, Result{Action: "publish"})

	if !swept {
		t.Fatal("competing scheduler did not run before step entry")
	}
	if attempts := f.attempts(t, run.ID, "two"); len(attempts) != 1 {
		t.Errorf("publish job attempts = %d: %+v, want 1", len(attempts), attempts)
	}
	entered := 0
	for _, entry := range f.history(t, run.ID, HistoryStepEntered) {
		if entry.Step == "publish" {
			entered++
		}
	}
	if entered != 1 {
		t.Errorf("publish step-entered history count = %d, want 1", entered)
	}
	// Only the winning entry write produces transition history.
	if followed := f.history(t, run.ID, HistoryTransitionFollowed); len(followed) != 1 {
		t.Errorf("transition history count = %d, want 1", len(followed))
	}
	if current := f.run(t, run.ID); current.Status.Step != "publish" || current.Status.StepEntry != 2 {
		t.Errorf("run step/entry = %s/%d, want publish/2",
			current.Status.Step, current.Status.StepEntry)
	}
}

func TestRunScheduler_ConcurrentFirstStepEntry(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 8})
	f.declare(t, "build", Spec[string]{Steps: []Step[string]{
		{Name: "compile", Jobs: []Job[string]{job("one"), job("two")}},
	}})
	run := f.start(t, "build", "one")

	// Sweep after StartRun but before the first EnterStep write.
	swept := false
	f.store.beforeEnterStep = func(string) {
		if swept {
			return
		}
		swept = true
		if err := f.engine.RunScheduler(t.Context()); err != nil {
			t.Errorf("scheduling concurrently with run admission: %v", err)
		}
	}
	f.round(t)

	if !swept {
		t.Fatal("competing scheduler did not run before first step entry")
	}
	for _, name := range []string{"one", "two"} {
		attempts := f.attempts(t, run.ID, name)
		if len(attempts) != 1 {
			t.Errorf("job %s attempts = %d: %+v, want 1", name, len(attempts), attempts)
		}
		for _, attempt := range attempts {
			if attempt.Spec.StepEntry != 1 {
				t.Errorf("job %s attempt step entry = %d, want 1", name, attempt.Spec.StepEntry)
			}
		}
	}
	if started := len(f.runtime.started); started != 2 {
		t.Errorf("want a container for each of the two jobs, got %d", started)
	}
}

// Concurrent rounds derive the same source run, step, and entry handover key.
func TestEndJobRun_ConcurrentHandover(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 2})
	f.declare(t, "deploy", oneStep("push", "other"))
	output := job("one")
	output.SetsOutput = true
	f.declare(t, "build", Spec[string]{Steps: []Step[string]{{
		Name:        "compile",
		Jobs:        []Job[string]{output},
		Transitions: []Transition{{On: "ship", Workflow: "deploy"}},
	}}})
	run := f.start(t, "build", "one")
	f.round(t)

	// Complete the same handover before the original destination insert.
	swept := false
	f.store.beforeCreateRun = func(Run) {
		if swept {
			return
		}
		swept = true
		if err := f.engine.RunScheduler(t.Context()); err != nil {
			t.Errorf("scheduling concurrently with completion: %v", err)
		}
	}
	f.end(t, run.ID, "one", JobRunSucceeded, Result{Action: "ship"})

	if !swept {
		t.Fatal("competing scheduler did not run before destination creation")
	}
	page, err := f.engine.ListRuns(t.Context(), RunQuery{WorkflowID: "deploy", Limit: maxPage})
	if err != nil {
		t.Fatalf("reading the runs of deploy: %v", err)
	}
	if len(page.Items) != 1 {
		t.Errorf("destination runs = %d: %+v, want one despite concurrent handover",
			len(page.Items), page.Items)
	}
	// Only the successful source ending records transition history.
	if followed := f.history(t, run.ID, HistoryTransitionFollowed); len(followed) != 1 {
		t.Errorf("transition history count = %d, want 1", len(followed))
	}
	if state := f.run(t, run.ID).Status.State; state != RunSucceeded {
		t.Errorf("handover source state = %s, want succeeded", state)
	}
}

func TestEndJobRun_ConcurrentRunEnding(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 2})
	f.declare(t, "build", oneStep("compile", "one"))
	run := f.start(t, "build", "one")
	f.round(t)

	// End the run from a competing round before the original terminal write.
	swept := false
	f.store.beforeEndRun = func(string) {
		if swept {
			return
		}
		swept = true
		if err := f.engine.RunScheduler(t.Context()); err != nil {
			t.Errorf("scheduling concurrently with completion: %v", err)
		}
	}
	f.end(t, run.ID, "one", JobRunSucceeded, Result{})

	if !swept {
		t.Fatal("competing scheduler did not run before run completion")
	}
	if ended := f.history(t, run.ID, HistoryRunEnded); len(ended) != 1 {
		t.Errorf("run-ended history count = %d, want one despite concurrent ending", len(ended))
	}
	if state := f.run(t, run.ID).Status.State; state != RunSucceeded {
		t.Errorf("want the run succeeded, got %s", state)
	}
}

func TestRunScheduler_RecoversPartialHandover(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 2})
	f.declare(t, "deploy", oneStep("push", "other"))
	output := job("one")
	output.SetsOutput = true
	f.declare(t, "build", Spec[string]{Steps: []Step[string]{{
		Name:        "compile",
		Jobs:        []Job[string]{output},
		Transitions: []Transition{{On: "ship", Workflow: "deploy"}},
	}}})
	run := f.start(t, "build", "one")
	f.round(t)

	// Simulate a crash after destination creation but before source completion.
	attempt := f.attempt(t, run.ID, "one")
	succeeded := JobRunSucceeded
	if err := f.store.UpdateJobRun(t.Context(), attempt.ID, attempt.Status.State, JobRunUpdate{
		State: &succeeded, StateSince: &f.at, EndedAt: &f.at,
		Result: &Result{Action: "ship"},
	}); err != nil {
		t.Fatalf("completing attempt directly in store: %v", err)
	}
	source := f.run(t, run.ID)
	if err := f.store.CreateRun(t.Context(), Run{
		ID: "written-before-the-stop",
		Spec: RunSpec{
			WorkflowID: "deploy",
			StartStep:  "push",
			Element:    run.Spec.Element,
			Handover: &Handover{
				RunID:     run.ID,
				Step:      source.Status.Step,
				StepEntry: source.Status.StepEntry,
			},
		},
		Status: RunStatus{State: RunQueued, Step: "push", CreationTime: f.at},
	}, oneStep("push", "other")); err != nil {
		t.Fatalf("creating destination run before simulated crash: %v", err)
	}

	f.round(t)

	page, err := f.engine.ListRuns(t.Context(), RunQuery{WorkflowID: "deploy", Limit: maxPage})
	if err != nil {
		t.Fatalf("reading the runs of deploy: %v", err)
	}
	if len(page.Items) != 1 || page.Items[0].ID != "written-before-the-stop" {
		t.Errorf("destination runs after recovery = %d: %+v, want only written-before-the-stop", len(page.Items), page.Items)
	}
	if state := f.run(t, run.ID).Status.State; state != RunSucceeded {
		t.Errorf("handover source state after recovery = %s, want succeeded", state)
	}
	if followed := f.history(t, run.ID, HistoryTransitionFollowed); len(followed) != 1 {
		t.Errorf("transition history count = %d, want 1", len(followed))
	}
}

func TestRank_TerminalStates(t *testing.T) {
	// Completed attempts share a rank and reject further lifecycle changes.
	last, ok := JobRunSucceeded.rank()
	if !ok {
		t.Fatalf("rank does not recognize %s", JobRunSucceeded)
	}
	for _, state := range []JobRunState{JobRunSucceeded, JobRunFailed, JobRunCancelled, JobRunInterrupted} {
		rank, ok := state.rank()
		if !ok || rank != last {
			t.Errorf("the rank of %s: want %d, got %d (known: %t)", state, last, rank, ok)
		}
		if !state.IsTerminal() {
			t.Errorf("completed state %s is not terminal", state)
		}
	}
	for _, state := range []JobRunState{JobRunQueued, JobRunCreating, JobRunStarting, JobRunRunning, JobRunInterrupting} {
		rank, ok := state.rank()
		if !ok {
			t.Errorf("rank does not recognize %s", state)
		}
		if rank == last {
			t.Errorf("nonterminal state %s has terminal rank %d", state, last)
		}
		if state.IsTerminal() {
			t.Errorf("nonterminal state %s reports IsTerminal", state)
		}
	}
}
