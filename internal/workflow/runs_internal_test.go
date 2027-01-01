package workflow

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestTerminalRunStates_ReturnsIndependentSlice(t *testing.T) {
	states := TerminalRunStates()
	for i := range states {
		states[i] = RunRunning
	}
	want := []RunState{RunSucceeded, RunFailed, RunCancelled}
	if got := TerminalRunStates(); !slices.Equal(got, want) {
		t.Errorf("terminal states after caller modification = %v, want %v", got, want)
	}
	for _, state := range want {
		if !state.IsTerminal() {
			t.Errorf("caller modification made completed state %s nonterminal", state)
		}
	}
	for _, state := range []RunState{RunQueued, RunRunning, RunPaused} {
		if state.IsTerminal() {
			t.Errorf("unfinished state %s reports IsTerminal", state)
		}
	}
}

func TestCreateRun_AggregatesQueuedEvents(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	spec := oneStep("compile", "one")
	spec.Aggregate = true
	spec.Priority = 5
	f.declare(t, "build", spec)

	push := RunRequest{
		WorkflowID: "build",
		Element:    Element{Type: "issue", ID: "one"},
		Events:     []Event{{Name: "push", Content: "first"}},
	}
	first, err := f.engine.CreateRun(t.Context(), push)
	if err != nil {
		t.Fatalf("creating the run: %v", err)
	}
	push.Events = []Event{{Name: "push", Content: "second"}}
	priority := 0
	push.Priority = &priority
	joined, err := f.engine.CreateRun(t.Context(), push)
	if err != nil {
		t.Fatalf("aggregating the event: %v", err)
	}
	if joined.ID != first.ID {
		t.Fatalf("aggregated run ID: want %s, got %s", first.ID, joined.ID)
	}
	if events := f.run(t, first.ID).Spec.Events; len(events) != 2 {
		t.Errorf("aggregated events = %+v, want 2", events)
	}
	if joined.Spec.Priority != 5 || f.run(t, first.ID).Spec.Priority != 5 {
		t.Error("aggregation changed the original run's priority, want 5")
	}

	f.round(t)
	push.Events = []Event{{Name: "push", Content: "third"}}
	after, err := f.engine.CreateRun(t.Context(), push)
	if err != nil {
		t.Fatalf("creating the run after the first left the queue: %v", err)
	}
	if after.ID == first.ID {
		t.Error("event appended to a started run, want a new run")
	}
	if after.Spec.Priority != 0 {
		t.Errorf("new run priority = %d, want explicit zero", after.Spec.Priority)
	}
}

func TestCreateRun_EventContentLimit(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "build", oneStep("compile", "one"))

	_, err := f.engine.CreateRun(t.Context(), RunRequest{
		WorkflowID: "build",
		Element:    Element{Type: "issue", ID: "one"},
		Events:     []Event{{Name: "push", Content: strings.Repeat("x", maxEventContent+1)}},
	})
	if fields := refusedFields(t, err); len(fields) != 1 || fields[0] != "events[0].content" {
		t.Errorf("invalid fields = %v, want [events[0].content]", fields)
	}
}

// A separator inside an element component would make concurrency keys ambiguous.
func TestCreateRun_InvalidElement(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "build", oneStep("compile", "one"))

	_, err := f.engine.CreateRun(t.Context(), RunRequest{
		WorkflowID: "build",
		Element:    Element{Type: "issue", ID: "issue/482"},
	})
	if fields := refusedFields(t, err); len(fields) != 1 || fields[0] != "element.id" {
		t.Errorf("invalid fields = %v, want [element.id]", fields)
	}
}

func TestCancelRun_StopsJobsAndReleasesSlots(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 2})
	f.declare(t, "build", oneStep("compile", "one"))
	run := f.start(t, "build", "one")
	f.round(t)
	attempt := f.attempt(t, run.ID, "one")

	if err := f.engine.CancelRun(t.Context(), run.ID); err != nil {
		t.Fatalf("cancelling the run: %v", err)
	}
	if len(f.runtime.stopped) != 1 || f.runtime.stopped[0] != attempt.ID {
		t.Errorf("want the job run %s to be stopped, got %v", attempt.ID, f.runtime.stopped)
	}
	if state := f.run(t, run.ID).Status.State; state != RunCancelled {
		t.Errorf("want the run cancelled, got %s", state)
	}
	if state := f.attempt(t, run.ID, "one").Status.State; state != JobRunCancelled {
		t.Errorf("want the attempt cancelled, got %s", state)
	}
	taken, err := f.store.ListTakenSlots(t.Context())
	if err != nil {
		t.Fatalf("reading occupied slots: %v", err)
	}
	if len(taken) != 0 {
		t.Errorf("occupied slots after cancellation = %v, want none", taken)
	}
}

func TestCancelRun_AlreadyEnded(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "build", oneStep("compile", "one"))
	run := f.start(t, "build", "one")
	if err := f.engine.CancelRun(t.Context(), run.ID); err != nil {
		t.Fatalf("cancelling the run: %v", err)
	}
	err := f.engine.CancelRun(t.Context(), run.ID)
	if fields := refusedFields(t, err); len(fields) != 1 || fields[0] != "state" {
		t.Errorf("validation fields = %v, want [state]", fields)
	}
}

func TestPauseRun_RetainsGroup(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 4})
	f.declare(t, "build", oneStep("compile", "one"))
	first := f.start(t, "build", "one")
	second := f.start(t, "build", "one")
	f.round(t)

	if err := f.engine.PauseRun(t.Context(), first.ID); err != nil {
		t.Fatalf("pausing the run: %v", err)
	}
	f.round(t)
	if state := f.run(t, second.ID).Status.State; state != RunQueued {
		t.Errorf("second run state while group is occupied = %s, want queued", state)
	}

	if err := f.engine.ResumeRun(t.Context(), first.ID); err != nil {
		t.Fatalf("resuming the run: %v", err)
	}
	if state := f.run(t, first.ID).Status.State; state != RunRunning {
		t.Errorf("resumed started run = %s, want running", state)
	}
}

func TestPauseRun_DoesNotAdvanceCompletedStep(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 2})
	f.declare(t, "build", Spec[string]{Steps: []Step[string]{{
		Name: "compile",
		Jobs: []Job[string]{job("one"), job("other")},
	}}})
	run := f.start(t, "build", "one")
	f.round(t)
	f.end(t, run.ID, "one", JobRunSucceeded, Result{})

	if err := f.engine.PauseRun(t.Context(), run.ID); err != nil {
		t.Fatalf("pausing the run: %v", err)
	}
	f.end(t, run.ID, "other", JobRunSucceeded, Result{})
	if status := f.run(t, run.ID).Status; status.Step != "compile" || status.State != RunPaused {
		t.Errorf("status while paused = %+v, want paused at compile", status)
	}
}

func TestResumeRun_RestoresQueuedState(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "build", oneStep("compile", "one"))
	run := f.start(t, "build", "one")

	if err := f.engine.PauseRun(t.Context(), run.ID); err != nil {
		t.Fatalf("pausing the run: %v", err)
	}
	if err := f.engine.ResumeRun(t.Context(), run.ID); err != nil {
		t.Fatalf("resuming the run: %v", err)
	}
	if state := f.run(t, run.ID).Status.State; state != RunQueued {
		t.Errorf("resumed unstarted run state = %s, want queued", state)
	}
}

func TestCancelWorkflowRuns_AllUnfinishedRuns(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 2})
	f.declare(t, "build", oneStep("compile", "one"))
	first := f.start(t, "build", "one")
	second := f.start(t, "build", "two")
	f.round(t)

	if err := f.engine.CancelWorkflowRuns(t.Context(), "build"); err != nil {
		t.Fatalf("cancelling the runs of the workflow: %v", err)
	}
	for _, run := range []Run{first, second} {
		if state := f.run(t, run.ID).Status.State; state != RunCancelled {
			t.Errorf("want the run %s cancelled, got %s", run.ID, state)
		}
	}
}

// Expected-state updates preserve attempt completion during cancellation.
func TestCancelRun_PreservesConcurrentAttemptSuccess(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "build", oneStep("compile", "one"))
	run := f.start(t, "build", "one")
	f.round(t)
	attempt := f.attempt(t, run.ID, "one")
	if err := f.engine.SetJobRunState(t.Context(), attempt.ID, JobRunRunning); err != nil {
		t.Fatalf("setting the attempt running: %v", err)
	}

	// Inject success after the read and before the cancellation write.
	f.store.beforeJobRunUpdate = func(id string) {
		f.store.beforeJobRunUpdate = nil
		succeeded, at := JobRunSucceeded, f.at
		if err := f.store.UpdateJobRun(t.Context(), id, JobRunRunning, JobRunUpdate{
			State: &succeeded, StateSince: &at, EndedAt: &at,
		}); err != nil {
			t.Errorf("ending the attempt from another server: %v", err)
		}
	}
	if err := f.engine.CancelRun(t.Context(), run.ID); err != nil {
		t.Fatalf("cancelling the run: %v", err)
	}

	if state := f.attempt(t, run.ID, "one").Status.State; state != JobRunSucceeded {
		t.Errorf("concurrently completed attempt state = %s, want succeeded", state)
	}
	if state := f.run(t, run.ID).Status.State; state != RunCancelled {
		t.Errorf("run state = %s, want cancelled", state)
	}
}

// A recorded ending makes a missing-container shutdown error harmless.
func TestCancelRun_CompletionDuringFailedStop(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "build", oneStep("compile", "one"))
	run := f.start(t, "build", "one")
	f.round(t)
	attempt := f.attempt(t, run.ID, "one")

	// Complete the attempt while Stop waits, then report the missing container.
	f.runtime.refuseStop = errors.New("container not found and no launch in progress")
	f.runtime.stopping = func(id string) {
		failed, at := JobRunFailed, f.at
		if err := f.store.UpdateJobRun(t.Context(), id, JobRunCreating, JobRunUpdate{
			State: &failed, StateSince: &at, EndedAt: &at,
		}); err != nil {
			t.Errorf("ending the attempt while it was being stopped: %v", err)
		}
	}
	if err := f.engine.CancelRun(t.Context(), run.ID); err != nil {
		t.Fatalf("cancelling the run: %v", err)
	}

	if state := f.attempt(t, run.ID, "one").Status.State; state != JobRunFailed {
		t.Errorf("concurrently completed attempt state = %s, want failed", state)
	}
	if state := f.run(t, run.ID).Status.State; state != RunCancelled {
		t.Errorf("want the run cancelled, got %s", state)
	}
	if len(f.runtime.stopped) != 1 || f.runtime.stopped[0] != attempt.ID {
		t.Errorf("stop requests: want [%s], got %v", attempt.ID, f.runtime.stopped)
	}
}

func TestCancelRun_StopFailure(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "build", oneStep("compile", "one"))
	run := f.start(t, "build", "one")
	f.round(t)

	f.runtime.refuseStop = errors.New("cluster unavailable")
	err := f.engine.CancelRun(t.Context(), run.ID)
	if err == nil {
		t.Fatal("cancellation succeeded despite runtime stop failure")
	}
	if state := f.attempt(t, run.ID, "one").Status.State; state != JobRunCreating {
		t.Errorf("attempt after stop failure = %s, want creating", state)
	}
}

func TestCreateRun_AggregatesBeyondFirstPage(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	spec := oneStep("compile", "one")
	spec.Aggregate = true
	f.declare(t, "build", spec)

	request := RunRequest{WorkflowID: "build", Element: Element{Type: "issue", ID: "one"}}
	for index := range maxPage {
		request.Events = []Event{{Name: fmt.Sprintf("other-%d", index), Content: "waiting"}}
		if _, err := f.engine.CreateRun(t.Context(), request); err != nil {
			t.Fatalf("filling the queue of the element: %v", err)
		}
	}
	request.Events = []Event{{Name: "push", Content: "first"}}
	first, err := f.engine.CreateRun(t.Context(), request)
	if err != nil {
		t.Fatalf("create aggregation target run: %v", err)
	}

	request.Events = []Event{{Name: "push", Content: "second"}}
	joined, err := f.engine.CreateRun(t.Context(), request)
	if err != nil {
		t.Fatalf("aggregating the event: %v", err)
	}
	if joined.ID != first.ID {
		t.Errorf("aggregation beyond first page: want run %s, got %s", first.ID, joined.ID)
	}
}

func TestCreateRun_AggregateContentLimit(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	spec := oneStep("compile", "one")
	spec.Aggregate = true
	f.declare(t, "build", spec)

	request := RunRequest{
		WorkflowID: "build",
		Element:    Element{Type: "issue", ID: "one"},
		Events:     []Event{{Name: "push", Content: strings.Repeat("x", maxEventContent)}},
	}
	first, err := f.engine.CreateRun(t.Context(), request)
	if err != nil {
		t.Fatalf("creating the run: %v", err)
	}
	eventCount := maxRunContent / maxEventContent
	for range eventCount - 1 {
		if _, err := f.engine.CreateRun(t.Context(), request); err != nil {
			t.Fatalf("aggregate event into run: %v", err)
		}
	}

	request.Events = []Event{{Name: "push", Content: "one more"}}
	_, err = f.engine.CreateRun(t.Context(), request)
	if fields := refusedFields(t, err); len(fields) != 1 || fields[0] != "events" {
		t.Errorf("invalid fields = %v, want [events]", fields)
	}
	if events := f.run(t, first.ID).Spec.Events; len(events) != eventCount {
		t.Errorf("event count after rejected aggregation: want %d, got %d", eventCount, len(events))
	}
}

func TestStopStep_SuppressesRetries(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1, StopGracePeriod: Duration(20 * time.Second)})
	spec := oneStep("compile", "one")
	f.retry(RetryPolicy{Attempts: 3})
	f.declare(t, "build", spec)
	run := f.start(t, "build", "one")
	f.round(t)
	attempt := f.attempt(t, run.ID, "one")

	if err := f.engine.StopStep(t.Context(), run.ID, "compile", nil); err != nil {
		t.Fatalf("stopping the step: %v", err)
	}
	if len(f.runtime.stopped) != 1 || f.runtime.stopped[0] != attempt.ID {
		t.Errorf("want the job run %s to be stopped, got %v", attempt.ID, f.runtime.stopped)
	}
	if state := f.attempt(t, run.ID, "one").Status.State; state != JobRunCancelled {
		t.Errorf("want the attempt cancelled, got %s", state)
	}
	if attempts := f.attempts(t, run.ID, "one"); len(attempts) != 1 {
		t.Errorf("attempt count after step stop = %d, want 1", len(attempts))
	}
	// Persisted cancellation suppresses retries in later rounds too.
	f.round(t)
	if attempts := f.attempts(t, run.ID, "one"); len(attempts) != 1 {
		t.Errorf("attempt count after next scheduler round = %d, want 1", len(attempts))
	}
}

// Step cancellation preserves completed jobs and derives failure from the rest.
func TestStopStep_FailsRun(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 2, StopGracePeriod: Duration(20 * time.Second)})
	spec := oneStep("compile", "one")
	spec.Steps[0].Jobs = append(spec.Steps[0].Jobs, job("two"))
	f.declare(t, "build", spec)
	run := f.start(t, "build", "one")
	f.round(t)
	f.end(t, run.ID, "two", JobRunSucceeded, Result{})

	if err := f.engine.StopStep(t.Context(), run.ID, "compile", nil); err != nil {
		t.Fatalf("stopping the step: %v", err)
	}
	if state := f.attempt(t, run.ID, "two").Status.State; state != JobRunSucceeded {
		t.Errorf("completed job state after step stop = %s, want succeeded", state)
	}
	if state := f.run(t, run.ID).Status.State; state != RunFailed {
		t.Errorf("run after step cancellation = %s, want failed", state)
	}
}

func TestStopStep_OtherStepUnaffected(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 2, StopGracePeriod: Duration(20 * time.Second)})
	spec := oneStep("compile", "one")
	spec.Steps = append(spec.Steps, Step[string]{Name: "test", Jobs: []Job[string]{job("two")}})
	f.declare(t, "build", spec)
	run := f.start(t, "build", "one")
	f.round(t)

	if err := f.engine.StopStep(t.Context(), run.ID, "test", nil); err != nil {
		t.Fatalf("stopping the step: %v", err)
	}
	if len(f.runtime.stopped) != 0 {
		t.Errorf("stop requests for inactive step = %v, want none", f.runtime.stopped)
	}
	if state := f.attempt(t, run.ID, "one").Status.State; state != JobRunCreating {
		t.Errorf("current step attempt = %s, want creating", state)
	}
	if state := f.run(t, run.ID).Status.State; state != RunRunning {
		t.Errorf("run state = %s, want running", state)
	}
}

// Nil uses the configured grace period; an explicit zero is passed to the runtime.
func TestStopStep_DefaultAndZeroGrace(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 2, StopGracePeriod: Duration(20 * time.Second)})
	f.declare(t, "build", oneStep("compile", "one"))
	defaultGraceRun := f.start(t, "build", "one")
	zeroGraceRun := f.start(t, "build", "two")
	f.round(t)

	if err := f.engine.StopStep(t.Context(), defaultGraceRun.ID, "compile", nil); err != nil {
		t.Fatalf("stop step with default grace: %v", err)
	}
	zeroGrace := time.Duration(0)
	if err := f.engine.StopStep(t.Context(), zeroGraceRun.ID, "compile", &zeroGrace); err != nil {
		t.Fatalf("stop step with zero grace: %v", err)
	}
	want := []time.Duration{20 * time.Second, 0}
	if len(f.runtime.graces) != 2 || f.runtime.graces[0] != want[0] || f.runtime.graces[1] != want[1] {
		t.Errorf("want the jobs stopped with %v, got %v", want, f.runtime.graces)
	}
}

func TestStopStep_EndedRun(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "build", oneStep("compile", "one"))
	run := f.start(t, "build", "one")
	if err := f.engine.CancelRun(t.Context(), run.ID); err != nil {
		t.Fatalf("cancelling the run: %v", err)
	}
	err := f.engine.StopStep(t.Context(), run.ID, "compile", nil)
	if fields := refusedFields(t, err); len(fields) != 1 || fields[0] != "state" {
		t.Errorf("validation fields = %v, want [state]", fields)
	}
}

// Cancelling one job suppresses retries for failures from before the stop.
func TestStopStep_SuppressesEarlierFailureRetry(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 2, StopGracePeriod: Duration(20 * time.Second)})
	spec := oneStep("compile", "one")
	f.retry(RetryPolicy{Attempts: 3})
	spec.Steps[0].Jobs = append(spec.Steps[0].Jobs, job("two"))
	f.declare(t, "build", spec)
	run := f.start(t, "build", "one")
	f.round(t)
	// Failure queues a retry even while its peer is still running.
	f.end(t, run.ID, "one", JobRunFailed, Result{Failure: Failure{Kind: FailureWorkerLost}})
	if attempts := f.attempts(t, run.ID, "one"); len(attempts) != 2 {
		t.Fatalf("failed job attempt count while sibling runs = %d, want 2", len(attempts))
	}

	if err := f.engine.StopStep(t.Context(), run.ID, "compile", nil); err != nil {
		t.Fatalf("stopping the step: %v", err)
	}
	if attempts := f.attempts(t, run.ID, "one"); len(attempts) != 2 || attempts[1].Status.State != JobRunCancelled {
		t.Errorf("attempts after step stop = %+v, want original failure and cancelled retry", attempts)
	}
	// A later scheduler sweep must preserve the same retry suppression.
	f.round(t)
	if attempts := f.attempts(t, run.ID, "one"); len(attempts) != 2 {
		t.Errorf("failed job attempt count after next scheduler round = %d, want 2", len(attempts))
	}
	if state := f.run(t, run.ID).Status.State; state != RunFailed {
		t.Errorf("run after step cancellation = %s, want failed", state)
	}
}

func TestStopStep_UnknownStep(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "build", oneStep("compile", "one"))
	run := f.start(t, "build", "one")

	err := f.engine.StopStep(t.Context(), run.ID, "kompile", nil)
	if fields := refusedFields(t, err); len(fields) != 1 || fields[0] != "step" {
		t.Errorf("invalid fields = %v, want [step]", fields)
	}
}

func TestStopStep_History(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1, StopGracePeriod: Duration(20 * time.Second)})
	f.declare(t, "build", oneStep("compile", "one"))
	run := f.start(t, "build", "one")
	f.round(t)

	if err := f.engine.StopStep(t.Context(), run.ID, "compile", nil); err != nil {
		t.Fatalf("stopping the step: %v", err)
	}
	found := f.history(t, run.ID, HistoryStepStopped)
	if len(found) != 1 || found[0].Step != "compile" {
		t.Errorf("want one step-stopped entry naming compile, got %v", found)
	}
}

func TestCancelRun_FailedStopHasNoCancellationHistory(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "build", oneStep("compile", "one"))
	run := f.start(t, "build", "one")
	f.round(t)

	f.runtime.refuseStop = errors.New("cluster unavailable")
	if err := f.engine.CancelRun(t.Context(), run.ID); err == nil {
		t.Fatal("cancellation succeeded despite runtime stop failure")
	}
	if state := f.run(t, run.ID).Status.State; state != RunRunning {
		t.Errorf("run after stop failure = %s, want running", state)
	}
	if entries := f.history(t, run.ID, HistoryRunCancelled); len(entries) != 0 {
		t.Errorf("run-cancelled history after failed cancellation = %v, want none", entries)
	}
}

func TestStopStep_FailedStopHasNoHistory(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1, StopGracePeriod: Duration(20 * time.Second)})
	f.declare(t, "build", oneStep("compile", "one"))
	run := f.start(t, "build", "one")
	f.round(t)

	f.runtime.refuseStop = errors.New("cluster unavailable")
	if err := f.engine.StopStep(t.Context(), run.ID, "compile", nil); err == nil {
		t.Fatal("StopStep succeeded despite runtime stop failure")
	}
	if state := f.attempt(t, run.ID, "one").Status.State; state != JobRunCreating {
		t.Errorf("attempt after stop failure = %s, want creating", state)
	}
	if entries := f.history(t, run.ID, HistoryStepStopped); len(entries) != 0 {
		t.Errorf("step-stopped history after failed stop = %v, want none", entries)
	}
}

func TestCancelRun_HistoryOrder(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "build", oneStep("compile", "one"))
	run := f.start(t, "build", "one")
	f.round(t)

	if err := f.engine.CancelRun(t.Context(), run.ID); err != nil {
		t.Fatalf("cancelling the run: %v", err)
	}
	kinds := f.kinds(t, run.ID)
	cancelled, ended := slices.Index(kinds, HistoryRunCancelled), slices.Index(kinds, HistoryRunEnded)
	if cancelled < 0 || ended < 0 || cancelled > ended {
		t.Errorf("want run-cancelled before run-ended, got %v", kinds)
	}
}

// Partial cancellation still records the operator action that caused it.
func TestStopStep_PartialSuccess(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 2, StopGracePeriod: Duration(20 * time.Second)})
	f.declare(t, "build", Spec[string]{Steps: []Step[string]{{
		Name: "compile",
		Jobs: []Job[string]{job("one"), job("other")},
	}}})
	run := f.start(t, "build", "one")
	f.round(t)
	failingAttempt := f.attempt(t, run.ID, "other")
	// Fail the second shutdown after the first cancellation has succeeded.
	f.runtime.stopping = func(id string) {
		if id == failingAttempt.ID {
			f.runtime.refuseStop = errors.New("cluster unavailable")
		}
	}

	if err := f.engine.StopStep(t.Context(), run.ID, "compile", nil); err == nil {
		t.Fatal("StopStep succeeded despite partial shutdown failure")
	}
	if state := f.attempt(t, run.ID, "one").Status.State; state != JobRunCancelled {
		t.Fatalf("successfully stopped attempt state = %s, want cancelled", state)
	}
	if state := f.attempt(t, run.ID, "other").Status.State; state != JobRunCreating {
		t.Fatalf("attempt with failed stop = %s, want creating", state)
	}
	if lines := f.history(t, run.ID, HistoryStepStopped); len(lines) != 1 || lines[0].Step != "compile" {
		t.Errorf("history after partial step stop = %v, want one compile step-stopped entry", lines)
	}
	f.runtime.stopping, f.runtime.refuseStop = nil, nil
	f.round(t)
	if lines := f.history(t, run.ID, HistoryStepStopped); len(lines) != 1 {
		t.Errorf("history after recovery = %v, want one step-stopped entry", lines)
	}
}

// Once cancellation is persisted, another scheduler resumes that same ending.
func TestCancelRun_ConcurrentSchedulerResumesCancellation(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "build", oneStep("compile", "one"))
	run := f.start(t, "build", "one")
	f.round(t)

	// Complete the job, then inject a scheduler round before the run update.
	attempt := f.attempt(t, run.ID, "one")
	succeeded := JobRunSucceeded
	if err := f.store.UpdateJobRun(t.Context(), attempt.ID, attempt.Status.State, JobRunUpdate{
		State: &succeeded, StateSince: &f.at, EndedAt: &f.at,
	}); err != nil {
		t.Fatalf("end attempt directly in the store: %v", err)
	}
	swept := false
	f.store.beforeEndRun = func(string) {
		if swept {
			return
		}
		swept = true
		if err := f.engine.RunScheduler(t.Context()); err != nil {
			t.Errorf("scheduling concurrently with cancellation: %v", err)
		}
	}

	err := f.engine.CancelRun(t.Context(), run.ID)

	if !swept {
		t.Fatal("scheduler did not run before cancellation wrote the final state")
	}
	if err != nil {
		t.Fatal(err)
	}
	if state := f.run(t, run.ID).Status.State; state != RunCancelled {
		t.Errorf("run state = %s, want %s", state, RunCancelled)
	}
	if ended := f.history(t, run.ID, HistoryRunEnded); len(ended) != 1 {
		t.Errorf("run-ended history entries = %d, want 1", len(ended))
	}
	if cancelled := f.history(t, run.ID, HistoryRunCancelled); len(cancelled) != 1 {
		t.Errorf("run-cancelled history = %d entries, want 1", len(cancelled))
	}
}

func TestCancelRun_StartupDuringStop(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "build", oneStep("compile", "one"))
	run := f.start(t, "build", "one")
	f.round(t)
	f.runtime.stopping = func(id string) {
		if len(f.runtime.stopped) > 1 {
			f.runtime.refuseStop = errors.New("container already removed")
			return
		}
		// Startup was already in flight when cancellation read the creating state.
		if err := f.engine.SetJobRunState(t.Context(), id, JobRunStarting); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.engine.CancelRun(t.Context(), run.ID); err != nil {
		t.Fatalf("cancelling during startup: %v", err)
	}
	if state := f.attempt(t, run.ID, "one").Status.State; state != JobRunCancelled {
		t.Fatalf("attempt state = %s, want cancelled", state)
	}
	if state := f.run(t, run.ID).Status.State; state != RunCancelled {
		t.Fatalf("run state = %s, want cancelled", state)
	}
	if len(f.runtime.stopped) != 1 {
		t.Fatalf("stop calls = %d, want 1", len(f.runtime.stopped))
	}
}

func TestCancelWorkflowRuns_EmptyIDPreservesAllRuns(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "build", oneStep("compile", "one"))
	run := f.start(t, "build", "example")
	if err := f.engine.CancelWorkflowRuns(t.Context(), ""); err == nil {
		t.Error("missing workflow accepted")
	}
	if got := f.run(t, run.ID).Status.State; got != RunQueued {
		t.Errorf("unrelated run became %s", got)
	}
}
