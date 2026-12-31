package workflow

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
)

// maxEventContent bounds inline event and job-output payloads. Larger payloads
// must use an artifact reference. The 64 KiB threshold is application policy to
// limit data copied with run state; it is checked here and by EndJobRun.
const maxEventContent = 64 << 10

// maxRunContent bounds combined inline content so aggregation cannot bypass the
// per-event limit. The 1 MiB policy allows sixteen maximum-size event payloads;
// it is a content budget, not a limit on the number of events.
const maxRunContent = 1 << 20

// CreateRun queues a workflow run for an element. Concurrency groups are claimed
// when execution starts, not when the request is queued.
//
// For aggregation-enabled workflows, a single event may join a matching queued
// run, preserving that run's priority. Explicit starting steps and handovers
// remain separate. External events cannot join a run after it starts.
func (e *Engine[J]) CreateRun(ctx context.Context, request RunRequest) (Run, error) {
	if request.Admission != nil {
		if request.Admission.Key == "" || request.Admission.Fingerprint == "" {
			return Run{}, &Refusal{Faults: []Fault{{Field: "admission", Want: "a nonempty key and request fingerprint", Got: "an incomplete identity"}}}
		}
		existing, err := e.store.GetAdmission(ctx, *request.Admission)
		if !errors.Is(err, ErrNoAdmission) {
			return existing, err
		}
	}
	definition, err := e.store.GetWorkflow(ctx, request.WorkflowID)
	if errors.Is(err, ErrNoWorkflow) {
		return Run{}, &Refusal{Faults: []Fault{{
			Field: "workflow",
			Want:  "a workflow that is declared",
			Got:   quote(request.WorkflowID),
		}}}
	}
	if err != nil {
		return Run{}, fmt.Errorf("reading the workflow %s: %w", request.WorkflowID, err)
	}
	spec := RunSpec{
		WorkflowID:         request.WorkflowID,
		WorkflowRevision:   definition.Revision,
		DefinitionsVersion: definition.DefinitionsVersion,
		StartStep:          request.StartStep,
		Element:            request.Element,
		Events:             request.Events,
		Priority:           definition.Spec.Priority,
	}
	if request.Priority != nil {
		spec.Priority = *request.Priority
	}
	if err := checkRunSpec(spec, definition.Spec, true); err != nil {
		return Run{}, err
	}
	step := spec.StartStep
	if step == "" {
		step = definition.Spec.Steps[0].Name
	}
	at := e.now()
	run := Run{
		ID:   newID(),
		Spec: spec,
		Status: RunStatus{
			State:        RunQueued,
			Step:         step,
			CreationTime: at,
		},
	}
	run.Spec.Events = datedEvents(spec.Events, at)
	accepted, err := e.store.AdmitRun(ctx, RunAdmission[J]{
		Run: run, Definition: definition.Spec, Identity: request.Admission,
		Aggregate:  definition.Spec.Aggregate && spec.StartStep == "" && len(spec.Events) == 1 && spec.Events[0].Name != "",
		MaxContent: maxRunContent,
	})
	if err != nil {
		if errors.Is(err, ErrRunFull) {
			return Run{}, &Refusal{Faults: []Fault{{Field: "events", Want: fmt.Sprintf("at most %d bytes of combined run content", maxRunContent), Got: "aggregation exceeds the content limit"}}}
		}
		return Run{}, fmt.Errorf("writing the run of the workflow %s: %w", spec.WorkflowID, err)
	}
	if accepted.ID == run.ID {
		e.note(ctx, run.ID, HistoryEntry{At: at, Kind: HistoryRunCreated, Step: step})
	}
	return accepted, nil
}

// datedEvents returns the events with the time and source they lack.
func datedEvents(events []Event, at time.Time) []Event {
	events = slices.Clone(events)
	for index := range events {
		if events[index].At.IsZero() {
			events[index].At = at
		}
		if events[index].Source.Kind == "" {
			events[index].Source.Kind = "external"
		}
	}
	return events
}

// contentOf returns the combined inline content size in bytes.
func contentOf(events []Event) int {
	contentBytes := 0
	for _, event := range events {
		contentBytes += len(event.Content)
	}
	return contentBytes
}

// checkRunSpec validates run parameters against their workflow definition.
// newElement is false for a successor that keeps its source's element: a stored
// element stays usable even when it does not satisfy the current element rule.
func checkRunSpec[J any](spec RunSpec, definition Spec[J], newElement bool) error {
	var refusal Refusal
	if newElement {
		elementFaults(&refusal, spec.Element)
	}
	if spec.StartStep != "" {
		if _, exists := definition.step(spec.StartStep); !exists {
			refusal.refuse("start-step", "a step the workflow "+quote(spec.WorkflowID)+" declares", quote(spec.StartStep))
		}
	}
	for index, event := range spec.Events {
		where := fmt.Sprintf("events[%d]", index)
		if event.Name != "" && !isIdentifier(event.Name) {
			refusal.refuse(where+".name", "an identifier of letters, digits and hyphens beginning with a letter", quote(event.Name))
		}
		if len(event.Content) > maxEventContent {
			refusal.refuse(where+".content", fmt.Sprintf("at most %d inline bytes; use an artifact key for larger payloads", maxEventContent), fmt.Sprint(len(event.Content)))
		}
	}
	if contentBytes := contentOf(spec.Events); contentBytes > maxRunContent {
		refusal.refuse("events", fmt.Sprintf("at most %d bytes of combined run content", maxRunContent), fmt.Sprint(contentBytes))
	}
	return refusal.err()
}

// String formats the element as type/id for concurrency keys and display.
func (e Element) String() string { return e.Type + "/" + e.ID }

// GetRun returns the run with the given identifier.
func (e *Engine[J]) GetRun(ctx context.Context, id string) (Run, error) {
	run, err := e.store.GetRun(ctx, id)
	if err != nil {
		return Run{}, fmt.Errorf("reading the run %s: %w", id, err)
	}
	return run, nil
}

// ListRuns returns one page of runs.
func (e *Engine[J]) ListRuns(ctx context.Context, q RunQuery) (Page[Run], error) {
	if err := checkLimit(q.Limit); err != nil {
		return Page[Run]{}, err
	}
	page, err := e.store.ListRuns(ctx, q)
	if err != nil {
		return Page[Run]{}, fmt.Errorf("reading the runs: %w", err)
	}
	return page, nil
}

// CancelRun cancels a queued or active run. It requests shutdown of active jobs
// with the configured grace period, then records cancellation without waiting
// for terminal reports from the runtime.
func (e *Engine[J]) CancelRun(ctx context.Context, id string) error {
	run, err := e.store.GetRun(ctx, id)
	if err != nil {
		return fmt.Errorf("reading the run %s: %w", id, err)
	}
	if run.Status.State.IsTerminal() {
		return refuseEndedRun(run.Status.State)
	}
	_, err = e.endRun(ctx, run, RunCancelled, run.Status.Result, HistoryEntry{Kind: HistoryRunCancelled})
	if err != nil {
		return err
	}
	current, err := e.store.GetRun(ctx, id)
	if err != nil {
		return err
	}
	if current.Status.State == RunCancelled {
		return nil
	}
	return refuseEndedRun(current.Status.State)
}

// refuseEndedRun rejects operations that require an unfinished run.
func refuseEndedRun(state RunState) error {
	return &Refusal{Faults: []Fault{{
		Field: "state",
		Want:  "a run that has not ended",
		Got:   string(state),
	}}}
}

// StopStep durably stops the current step and fails its run after draining jobs.
// Completed attempts retain their results; unfinished work cannot retry or enter
// another step. An inactive step is unchanged. Nil grace uses the captured run
// configuration; explicit zero requests immediate shutdown.
func (e *Engine[J]) StopStep(ctx context.Context, runID, stepName string, grace *time.Duration) error {
	run, err := e.store.GetRun(ctx, runID)
	if err != nil {
		return fmt.Errorf("reading the run %s: %w", runID, err)
	}
	if run.Status.State.IsTerminal() {
		return refuseEndedRun(run.Status.State)
	}
	definition, err := e.store.GetRunWorkflow(ctx, run.ID)
	if err != nil {
		return fmt.Errorf("reading the workflow %s: %w", run.Spec.WorkflowID, err)
	}
	if _, exists := definition.Spec.step(stepName); !exists {
		// Reject typos instead of reporting that a nonexistent step was stopped.
		return &Refusal{Faults: []Fault{{
			Field: "step",
			Want:  "a step the workflow " + quote(run.Spec.WorkflowID) + " declares",
			Got:   quote(stepName),
		}}}
	}
	cfg, err := e.runConfig(ctx, run.ID)
	if err != nil {
		return err
	}
	allowed := cfg.StopGracePeriod.AsDuration()
	if grace != nil {
		allowed = *grace
	}
	if stepName != run.Status.Step {
		return nil
	}
	active, err := e.listActiveJobRuns(ctx, run.ID, stepName)
	if err != nil {
		return err
	}
	if len(active) == 0 {
		return e.advance(ctx, run)
	}
	stopGrace := Duration(allowed)
	ending, err := e.store.RequestRunEnd(ctx, run.ID, run.Status.StepEntry, RunEnding{
		State: RunFailed, Result: Result{Detail: "step " + stepName + " stopped by operator"},
		Opening: HistoryEntry{Kind: HistoryStepStopped}, StopGracePeriod: &stopGrace,
	})
	if errors.Is(err, ErrRunMoved) || errors.Is(err, ErrRunEnded) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = e.finishRun(ctx, run, ending)
	return err
}

// CancelWorkflowRuns cancels every unfinished run of a workflow.
func (e *Engine[J]) CancelWorkflowRuns(ctx context.Context, workflowID string) error {
	if workflowID == "" {
		return &Refusal{Faults: []Fault{{Field: "workflow", Want: "a workflow identifier", Got: "nothing"}}}
	}
	for {
		// Re-read the first page as cancelled runs leave the result set. This
		// avoids depending on cursor behavior while deleting matches.
		page, err := e.store.ListRuns(ctx, RunQuery{
			WorkflowID: workflowID,
			States:     []RunState{RunQueued, RunRunning, RunPaused},
			Limit:      maxPage,
		})
		if err != nil {
			return fmt.Errorf("reading the runs of the workflow %s: %w", workflowID, err)
		}
		if len(page.Items) == 0 {
			return nil
		}
		for _, run := range page.Items {
			if err := e.CancelRun(ctx, run.ID); err != nil {
				var refusal *Refusal
				if errors.As(err, &refusal) {
					// A concurrently ended run already satisfies this operation.
					continue
				}
				return err
			}
		}
	}
}

// PauseRun prevents new jobs from starting while allowing active jobs to finish.
// An already-started run retains its concurrency group. Resuming requests slots
// for remaining work without replaying completed jobs.
func (e *Engine[J]) PauseRun(ctx context.Context, id string) error {
	run, err := e.store.GetRun(ctx, id)
	if err != nil {
		return fmt.Errorf("reading the run %s: %w", id, err)
	}
	if run.Status.State != RunQueued && run.Status.State != RunRunning {
		return &Refusal{Faults: []Fault{{
			Field: "state",
			Want:  "a queued or running run",
			Got:   string(run.Status.State),
		}}}
	}
	state := RunPaused
	if err := e.store.ChangeRunState(ctx, id, run.Status.State, state, e.now()); err != nil {
		return fmt.Errorf("pausing the run %s: %w", id, err)
	}
	e.note(ctx, id, HistoryEntry{At: e.now(), Kind: HistoryRunPaused, Step: run.Status.Step, StepEntry: run.Status.StepEntry})
	return nil
}

// ResumeRun restores a paused run to running if it had started, or to queued
// otherwise. Started runs retain their concurrency group throughout the pause.
func (e *Engine[J]) ResumeRun(ctx context.Context, id string) error {
	run, err := e.store.GetRun(ctx, id)
	if err != nil {
		return fmt.Errorf("reading the run %s: %w", id, err)
	}
	if run.Status.State != RunPaused {
		return &Refusal{Faults: []Fault{{
			Field: "state",
			Want:  "a run that is paused",
			Got:   string(run.Status.State),
		}}}
	}
	// StartTime distinguishes the previous state without a separate saved field.
	state := RunQueued
	if !run.Status.StartTime.IsZero() {
		state = RunRunning
	}
	if err := e.store.ChangeRunState(ctx, id, run.Status.State, state, e.now()); err != nil {
		return fmt.Errorf("resuming the run %s: %w", id, err)
	}
	e.note(ctx, id, HistoryEntry{At: e.now(), Kind: HistoryRunResumed, Step: run.Status.Step, StepEntry: run.Status.StepEntry})
	return nil
}

// endRun stops unfinished jobs before recording completion, so a terminal run
// cannot release work whose stop failed. It returns true only for the caller
// that commits the ending. Optional cause history precedes completion history.
func (e *Engine[J]) endRun(ctx context.Context, run Run, state RunState, result Result, opening HistoryEntry) (bool, error) {
	expectedEntry := run.Status.StepEntry
	if state == RunCancelled {
		expectedEntry = -1
	}
	ending, err := e.store.RequestRunEnd(ctx, run.ID, expectedEntry, RunEnding{State: state, Result: result, Opening: opening})
	if errors.Is(err, ErrRunEnded) || errors.Is(err, ErrRunMoved) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return e.finishRun(ctx, run, ending)
}

func (e *Engine[J]) finishRun(ctx context.Context, run Run, ending RunEnding) (bool, error) {
	state, result, opening := ending.State, ending.Result, ending.Opening
	current, err := e.store.GetRun(ctx, run.ID)
	if err != nil {
		return false, err
	}
	run = current
	cfg, err := e.runConfig(ctx, run.ID)
	if err != nil {
		return false, err
	}
	grace := cfg.StopGracePeriod.AsDuration()
	if ending.StopGracePeriod != nil {
		grace = ending.StopGracePeriod.AsDuration()
	}
	if cancelled, err := e.stopJobRuns(ctx, run.ID, "", grace); err != nil {
		if cancelled > 0 && opening.Kind == HistoryStepStopped {
			opening.At, opening.Step, opening.StepEntry = e.now(), run.Status.Step, run.Status.StepEntry
			e.note(ctx, run.ID, opening)
		}
		return false, err
	}
	at := e.now()
	if err := e.store.EndRun(ctx, run.ID, state, result, at); err != nil {
		if errors.Is(err, ErrRunEnded) {
			// Preserve the ending written by the winning round.
			return false, nil
		}
		return false, fmt.Errorf("ending the run %s: %w", run.ID, err)
	}
	if opening.Kind != "" {
		opening.At, opening.Step, opening.StepEntry = at, run.Status.Step, run.Status.StepEntry
		e.note(ctx, run.ID, opening)
	}
	e.note(ctx, run.ID, HistoryEntry{
		At:        at,
		Kind:      HistoryRunEnded,
		Step:      run.Status.Step,
		StepEntry: run.Status.StepEntry,
		Detail:    string(state),
	})
	return true, nil
}

// stopJobRuns requests shutdown and records cancellation for unfinished attempts.
// Empty stepName selects every step. Recording cancellation releases slots without
// waiting for runtime completion reports. If a later attempt fails to stop, the
// returned count preserves earlier successes so callers can report partial work.
func (e *Engine[J]) stopJobRuns(ctx context.Context, runID, stepName string, grace time.Duration) (int, error) {
	active, err := e.listActiveJobRuns(ctx, runID, stepName)
	if err != nil {
		return 0, err
	}
	var cancelledCount int
	for _, attempt := range active {
		cancelled, err := e.cancelJobRun(ctx, attempt, grace)
		if err != nil {
			return cancelledCount, err
		}
		if !cancelled {
			continue
		}
		cancelledCount++
		e.note(ctx, runID, HistoryEntry{
			At:        e.now(),
			Kind:      HistoryJobRunEnded,
			Step:      attempt.Spec.StepName,
			StepEntry: attempt.Spec.StepEntry,
			JobRunID:  attempt.ID,
			Detail:    string(JobRunCancelled),
		})
	}
	return cancelledCount, nil
}

// maxStateChanges bounds retries after concurrent state changes. An attempt
// passes through queued, creating, starting, running and possibly interrupting.
const maxStateChanges = 5

// cancelJobRun stops and conditionally cancels an attempt, reporting whether it
// wrote the cancellation. Concurrent state changes are reloaded and retried;
// terminal outcomes are preserved, including completion during runtime.Stop.
func (e *Engine[J]) cancelJobRun(ctx context.Context, attempt JobRun[J], grace time.Duration) (bool, error) {
	cancelled := JobRunCancelled
	stopped := false
	for range maxStateChanges {
		if attempt.Status.State.IsTerminal() {
			return false, nil
		}
		if attempt.Status.State.holdsSlot() && !stopped {
			if _, err := e.runtime.Stop(ctx, attempt.ID, grace); err != nil {
				if e.hasEndedWhileStopped(ctx, attempt.ID) {
					return false, nil
				}
				return false, fmt.Errorf("stopping the job run %s: %w", attempt.ID, err)
			}
			// A startup update can race with the cancellation write below.
			// Retry that write without stopping an already removed container.
			stopped = true
		}
		at := e.now()
		err := e.store.UpdateJobRun(ctx, attempt.ID, attempt.Status.State, JobRunUpdate{
			State:      &cancelled,
			StateSince: &at,
			EndedAt:    &at,
		})
		if err == nil {
			return true, nil
		}
		if !errors.Is(err, ErrJobRunMoved) {
			return false, fmt.Errorf("cancelling the job run %s: %w", attempt.ID, err)
		}
		current, err := e.store.GetJobRun(ctx, attempt.ID)
		if err != nil {
			return false, fmt.Errorf("reading the job run %s: %w", attempt.ID, err)
		}
		attempt = current
	}
	return false, fmt.Errorf("cancelling job run %s: state changed during all %d attempts", attempt.ID, maxStateChanges)
}

// listActiveJobRuns collects all unfinished attempts. Empty stepName selects
// every step in the run.
func (e *Engine[J]) listActiveJobRuns(ctx context.Context, runID, stepName string) ([]JobRun[J], error) {
	return e.listJobRuns(ctx, JobRunQuery{
		RunID:    runID,
		StepName: stepName,
		States:   []JobRunState{JobRunQueued, JobRunCreating, JobRunStarting, JobRunRunning, JobRunInterrupting},
		Limit:    maxPage,
	})
}

// listJobRuns collects matching attempts across all pages.
func (e *Engine[J]) listJobRuns(ctx context.Context, q JobRunQuery) ([]JobRun[J], error) {
	var attempts []JobRun[J]
	for {
		page, err := e.store.ListJobRuns(ctx, q)
		if err != nil {
			return nil, fmt.Errorf("reading the job runs of the run %s: %w", q.RunID, err)
		}
		attempts = append(attempts, page.Items...)
		if page.Next == "" {
			return attempts, nil
		}
		q.Cursor = page.Next
	}
}

// note records diagnostic history after a successful state change. Failure is
// deliberately ignored: incomplete history must not stop scheduling, whose
// source of truth is the state committed through Store.
func (e *Engine[J]) note(ctx context.Context, runID string, entry HistoryEntry) {
	_ = e.store.AppendHistory(ctx, runID, entry)
}

// Check validates an element identity that a run or transition introduces.
func (e Element) Check() error {
	var refusal Refusal
	elementFaults(&refusal, e)
	return refusal.err()
}

func elementFaults(refusal *Refusal, e Element) {
	const want = "a slug of lowercase letters and digits separated by single hyphens, at most %d bytes"
	if e.Type == TrialElementType {
		refusal.refuse("element.type", "a type other than "+quote(TrialElementType)+", which trials use", quote(e.Type))
	} else if !isElementPart(e.Type, maxElementTypeBytes) {
		// Separators in components could make distinct elements share a
		// serialized concurrency key.
		refusal.refuse("element.type", fmt.Sprintf(want, maxElementTypeBytes), quote(e.Type))
	}
	if !isElementPart(e.ID, maxElementIDBytes) {
		refusal.refuse("element.id", fmt.Sprintf(want, maxElementIDBytes), quote(e.ID))
	}
}
