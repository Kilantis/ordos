package workflow

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// GetJobRun returns the attempt with the given identifier.
func (e *Engine[J]) GetJobRun(ctx context.Context, id string) (JobRun[J], error) {
	attempt, err := e.store.GetJobRun(ctx, id)
	if err != nil {
		return JobRun[J]{}, fmt.Errorf("reading the job run %s: %w", id, err)
	}
	return attempt, nil
}

// ListJobRuns returns one page of attempts.
func (e *Engine[J]) ListJobRuns(ctx context.Context, q JobRunQuery) (Page[JobRun[J]], error) {
	if err := checkLimit(q.Limit); err != nil {
		return Page[JobRun[J]]{}, err
	}
	page, err := e.store.ListJobRuns(ctx, q)
	if err != nil {
		return Page[JobRun[J]]{}, fmt.Errorf("reading the job runs: %w", err)
	}
	return page, nil
}

// SetJobRunState advances an attempt to a nonterminal state. Skipping states is
// allowed because runtime reports may miss intermediate states; backward and
// repeated transitions are rejected. Terminal states require EndJobRun so the
// ending and its result are recorded together.
func (e *Engine[J]) SetJobRunState(ctx context.Context, id string, state JobRunState) error {
	attempt, err := e.store.GetJobRun(ctx, id)
	if err != nil {
		return fmt.Errorf("reading the job run %s: %w", id, err)
	}
	rank, known := state.rank()
	if !known {
		return &Refusal{Faults: []Fault{{Field: "state", Want: "a valid attempt state", Got: quote(string(state))}}}
	}
	if state.IsTerminal() {
		return &Refusal{Faults: []Fault{{
			Field: "state",
			Want:  "a nonterminal state; use EndJobRun to record a terminal result",
			Got:   string(state),
		}}}
	}
	previousRank, _ := attempt.Status.State.rank()
	if rank <= previousRank {
		return &Refusal{Faults: []Fault{{
			Field: "state",
			Want:  "a state after " + string(attempt.Status.State),
			Got:   string(state),
		}}}
	}
	at := e.now()
	update := JobRunUpdate{State: &state, StateSince: &at}
	if state == JobRunRunning {
		// Execution timeout excludes container creation and startup.
		update.StartedAt = &at
	}
	if err := e.store.UpdateJobRun(ctx, id, attempt.Status.State, update); err != nil {
		if errors.Is(err, ErrJobRunMoved) {
			return refuseMovedAttempt(attempt.Status.State)
		}
		return fmt.Errorf("writing the state of the job run %s: %w", id, err)
	}
	if state == JobRunRunning {
		e.note(ctx, attempt.Spec.RunID, HistoryEntry{
			At:        at,
			Kind:      HistoryJobRunStarted,
			Step:      attempt.Spec.StepName,
			StepEntry: attempt.Spec.StepEntry,
			JobRunID:  id,
		})
	}
	return nil
}

// EndJobRun records a terminal outcome and advances the parent run, which may
// retry the job, enter another step, hand over to another workflow, or finish.
// Already-ended attempts reject late reports so reconciliation cannot overwrite
// an outcome recorded while the runtime was responding.
func (e *Engine[J]) EndJobRun(ctx context.Context, id string, state JobRunState, result Result) error {
	return e.endJobRun(ctx, id, state, result, HistoryEntry{})
}

// endJobRun optionally records a cause before the ending's history entry. Both
// follow the successful state write and share its timestamp and attempt context.
// A rejected concurrent ending records neither entry, so a timeout that lost to
// normal completion does not claim to have ended the attempt.
func (e *Engine[J]) endJobRun(ctx context.Context, id string, state JobRunState, result Result, opening HistoryEntry) error {
	attempt, err := e.store.GetJobRun(ctx, id)
	if err != nil {
		return fmt.Errorf("reading the job run %s: %w", id, err)
	}
	if !state.IsTerminal() {
		return &Refusal{Faults: []Fault{{Field: "state", Want: "a terminal attempt state", Got: quote(string(state))}}}
	}
	if attempt.Status.State.IsTerminal() {
		return &Refusal{Faults: []Fault{{
			Field: "state",
			Want:  "an attempt that has not ended",
			Got:   string(attempt.Status.State),
		}}}
	}
	if len(result.OutputContent) > maxEventContent {
		return &Refusal{Faults: []Fault{{
			Field: "result.output-content",
			Want:  fmt.Sprintf("at most %d inline bytes; use an artifact key for larger payloads", maxEventContent),
			Got:   fmt.Sprint(len(result.OutputContent)),
		}}}
	}
	if attempt.Status.State == JobRunInterrupting && state == JobRunFailed {
		state = JobRunInterrupted
	}
	at := e.now()
	if err := e.store.UpdateJobRun(ctx, id, attempt.Status.State, JobRunUpdate{
		State:      &state,
		StateSince: &at,
		EndedAt:    &at,
		Result:     &result,
	}); err != nil {
		if errors.Is(err, ErrJobRunMoved) {
			return refuseMovedAttempt(attempt.Status.State)
		}
		return fmt.Errorf("ending the job run %s: %w", id, err)
	}
	if opening.Kind != "" {
		opening.At, opening.Step, opening.StepEntry, opening.JobRunID = at, attempt.Spec.StepName, attempt.Spec.StepEntry, id
		e.note(ctx, attempt.Spec.RunID, opening)
	}
	e.note(ctx, attempt.Spec.RunID, HistoryEntry{
		At:        at,
		Kind:      HistoryJobRunEnded,
		Step:      attempt.Spec.StepName,
		StepEntry: attempt.Spec.StepEntry,
		JobRunID:  id,
		Detail:    string(state),
	})
	run, err := e.store.GetRun(ctx, attempt.Spec.RunID)
	if err != nil {
		return fmt.Errorf("reading the run %s: %w", attempt.Spec.RunID, err)
	}
	return e.advance(ctx, run)
}

// refuseMovedAttempt reports a failed expected-state check. The caller must
// reload before deciding whether another update is still appropriate.
func refuseMovedAttempt(expectedState JobRunState) error {
	return &Refusal{Faults: []Fault{{
		Field: "state",
		Want:  "an attempt still in state " + string(expectedState),
		Got:   "a concurrent state change",
	}}}
}

// maxChainedSteps bounds synchronous advancement so empty-step loops cannot
// monopolize one scheduling call. The 64-step budget is application policy, not
// a workflow-size limit: the next scheduler round resumes where this one stopped.
const maxChainedSteps = 64

// advance derives progress from the current step entry's attempts. Repeated or
// concurrent calls are safe: the store deduplicates step entries, attempts,
// handovers, and run endings. A losing round stops without further writes.
// This also lets the scheduler resume work interrupted by a server restart.
func (e *Engine[J]) advance(ctx context.Context, run Run) error {
	ending, err := e.store.GetRunEnding(ctx, run.ID)
	if err != nil {
		return err
	}
	if ending != nil {
		return nil
	}
	paused, err := e.store.IsPaused(ctx)
	if err != nil {
		return fmt.Errorf("reading whether the engine is paused: %w", err)
	}
	if paused {
		// Entering a step admits jobs, so it must wait until the engine resumes.
		// Reserved runs keep progressing: a verification must be able to finish
		// on a paused project, in the lane their attempts already occupy.
		reserved, err := e.store.IsReservedRun(ctx, run.ID)
		if err != nil {
			return fmt.Errorf("reading whether the run %s is reserved: %w", run.ID, err)
		}
		if !reserved {
			return nil
		}
	}
	for range maxChainedSteps {
		if run.Status.State != RunRunning {
			// Queued, paused, and terminal runs cannot advance.
			return nil
		}
		definition, err := e.store.GetRunWorkflow(ctx, run.ID)
		if err != nil {
			return fmt.Errorf("reading the workflow %s: %w", run.Spec.WorkflowID, err)
		}
		if definition.Status.Paused {
			// Workflow-level pause also prevents step admission.
			return nil
		}
		step, exists := definition.Spec.step(run.Status.Step)
		if !exists {
			return fmt.Errorf("run %s: current step %s no longer exists in workflow %s", run.ID, run.Status.Step, run.Spec.WorkflowID)
		}
		if run.Status.StepEntry == 0 {
			// Recover a run started before its first step was initialized, for
			// example after a crash between those writes. Conditional entry
			// resolves races with the original scheduler. Ignoring the run
			// would strand it: it is no longer eligible for the start queue.
			entered, err := e.enterStep(ctx, &run, step, nil, HistoryEntry{}, nil)
			if err != nil || !entered {
				return err
			}
			continue
		}
		advanced, err := e.advanceStep(ctx, &run, definition.Spec, step)
		if err != nil || !advanced {
			return err
		}
	}
	return nil
}

// advanceStep processes current attempts and reports whether the run entered
// another step that can be evaluated immediately.
func (e *Engine[J]) advanceStep(ctx context.Context, run *Run, spec Spec[J], step Step[J]) (bool, error) {
	attempts, err := e.listJobRuns(ctx, JobRunQuery{
		RunID: run.ID, StepName: step.Name, StepEntry: run.Status.StepEntry, Limit: maxPage,
	})
	if err != nil {
		return false, err
	}
	config, err := e.runConfig(ctx, run.ID)
	if err != nil {
		return false, err
	}
	policy := config.TechnicalRetry
	latest := latestAttempts(attempts)
	queuedRetry := false
	if !isStopped(latest) {
		for _, job := range step.jobs() {
			attempt, exists := latest[job.Name]
			if !exists {
				continue
			}
			retryNumber := 0
			switch attempt.Status.State {
			case JobRunInterrupted:
			case JobRunFailed:
				completed := completedAttempts(attempts, job.Name)
				if !attempt.Status.Result.Failure.Kind.Retryable() || completed >= policy.Attempts {
					continue
				}
				retryNumber = completed + 1
			default:
				continue
			}
			if err := e.retryJob(ctx, *run, step, job, attempt, retryNumber, policy); err != nil {
				return false, err
			}
			queuedRetry = true
		}
	}
	if queuedRetry {
		return false, nil
	}
	for _, attempt := range latest {
		if attempt.Status.State.isActive() {
			// Wait for other jobs even if one has already failed.
			return false, nil
		}
	}
	// A failed phase prevents the following phases from starting.
	for _, job := range step.jobs() {
		attempt, ran := latest[job.Name]
		if ran && attempt.Status.State != JobRunSucceeded {
			_, err := e.endRun(ctx, *run, RunFailed, attempt.Status.Result, HistoryEntry{})
			return false, err
		}
	}
	if step.Prepare != nil {
		if _, ran := latest[step.Prepare.Name]; !ran {
			return false, e.openJobRuns(ctx, *run, step, []Job[J]{*step.Prepare})
		}
	}
	var pending []Job[J]
	for _, job := range step.Jobs {
		if _, ran := latest[job.Name]; !ran {
			pending = append(pending, job)
		}
	}
	if len(pending) > 0 {
		return false, e.openJobRuns(ctx, *run, step, pending)
	}
	if step.WrapUpJob != nil {
		if _, ran := latest[step.WrapUpJob.Name]; !ran {
			return false, e.openJobRuns(ctx, *run, step, []Job[J]{*step.WrapUpJob})
		}
	}
	// Only the designated output job supplies the step's result.
	var output Result
	for _, job := range step.jobs() {
		if job.SetsOutput {
			output = latest[job.Name].Status.Result
		}
	}
	return e.follow(ctx, run, spec, step, output)
}

// follow applies the completed step's transition or default successor and
// reports whether the run entered another local step.
func (e *Engine[J]) follow(ctx context.Context, run *Run, spec Spec[J], step Step[J], output Result) (bool, error) {
	transition, matched := pickTransition(step, output.Action)
	if !matched {
		// Without a matching transition, follow declaration order or finish.
		next, exists := spec.stepAfter(step.Name)
		if !exists {
			_, err := e.endRun(ctx, *run, RunSucceeded, output, HistoryEntry{})
			return false, err
		}
		return e.enterStep(ctx, run, next, nil, HistoryEntry{}, nil)
	}
	if overLoopLimit(*run, step, transition) {
		_, err := e.endRun(ctx, *run, RunFailed, Result{
			Failure: Failure{Kind: FailureNone},
			Detail: fmt.Sprintf("step %s transition on %s exceeded its limit of %d repetitions",
				step.Name, quote(transition.On), transition.LoopLimit),
		}, HistoryEntry{})
		return false, err
	}
	// Transition history identifies the source step and entry.
	followed := HistoryEntry{
		Kind: HistoryTransitionFollowed,
		Step: step.Name,
		// The destination receives a new entry number in its own history event.
		StepEntry: run.Status.StepEntry,
		Detail:    transitionDetail(transition),
	}
	if transition.End {
		_, err := e.endRun(ctx, *run, RunSucceeded, output, followed)
		return false, err
	}
	if transition.Workflow == "" || transition.Workflow == run.Spec.WorkflowID {
		next, exists := spec.step(transition.Step)
		if !exists {
			return false, fmt.Errorf("workflow %s step %s: transition destination step %s no longer exists", run.Spec.WorkflowID, step.Name, transition.Step)
		}
		// Record history only after the conditional entry succeeds, avoiding
		// duplicate transition events from losing rounds.
		return e.enterStep(ctx, run, next, takePass(run.Status.Passes, step.Name, transition.On), followed, nil)
	}
	traversals, err := e.startDestination(ctx, *run, step, transition, output)
	if err != nil || traversals == nil {
		return false, err
	}
	if transition.Continue {
		if next, exists := spec.stepAfter(step.Name); exists {
			return e.enterStep(ctx, run, next, nil, followed, traversals)
		}
	}
	_, err = e.endRun(ctx, *run, RunSucceeded, output, followed)
	return false, err
}

func transitionInput(run Run, step string, output Result, at time.Time) Event {
	return Event{Name: output.Action, Content: output.OutputContent, Key: output.OutputKey, At: at,
		Source: EventSource{Kind: "transition", WorkflowID: run.Spec.WorkflowID, RunID: run.ID, Step: step, StepEntry: run.Status.StepEntry}}
}

// pickTransition matches a named action. No match leaves normal step order.
func pickTransition[J any](step Step[J], action string) (Transition, bool) {
	if action == "" {
		return Transition{}, false
	}
	for _, transition := range step.Transitions {
		if transition.On == action {
			return transition, true
		}
	}
	return Transition{}, false
}

// overLoopLimit checks traversal counts for this exact source workflow, step,
// and action, rather than counting visits to the destination. Cross-workflow
// counts travel through handovers; local counts belong to one run. Both use
// persisted run state, since best-effort history could lose entries and weaken
// the limit. LoopLimit counts repetitions in addition to the first traversal.
func overLoopLimit[J any](run Run, step Step[J], transition Transition) bool {
	if transition.Workflow != "" && transition.Workflow != run.Spec.WorkflowID {
		return run.Status.countFollowed(run.Spec.WorkflowID, step.Name, transition.On) > transition.LoopLimit
	}
	return run.Status.countPasses(step.Name, transition.On) > transition.LoopLimit
}

// startDestination creates a destination run. The destination gets
// the selected element, the output as one event, and cross-workflow traversal
// history for loop detection. It starts with fresh execution state and local
// loop counts; other source artifacts are not inherited.
//
// The source run, step, and entry form a unique handover key. Concurrent or
// repeated calls create only one destination. The returned traversal history
// also follows the source if it continues. Nil means invalid output ended it.
func (e *Engine[J]) startDestination(ctx context.Context, run Run, step Step[J], transition Transition, output Result) ([]FollowedTransition, error) {
	destination, err := e.store.GetWorkflow(ctx, transition.Workflow)
	if err != nil {
		return nil, fmt.Errorf("reading destination workflow %s: %w", transition.Workflow, err)
	}
	element := run.Spec.Element
	if output.Element != nil {
		element = *output.Element
	}
	startStep := transition.Step
	if startStep == "" {
		startStep = destination.Spec.Steps[0].Name
	}
	// The transition may rename the action for the destination's input.
	name := transition.Emits
	if name == "" {
		name = output.Action
	}
	event := transitionInput(run, step.Name, output, e.now())
	event.Name = name
	spec := RunSpec{
		WorkflowID:         transition.Workflow,
		WorkflowRevision:   destination.Revision,
		DefinitionsVersion: destination.DefinitionsVersion,
		StartStep:          startStep,
		Element:            element,
		Events:             []Event{event},
		Priority:           destination.Spec.Priority,
		Handover:           &Handover{RunID: run.ID, Step: step.Name, StepEntry: run.Status.StepEntry},
	}
	if refusal := checkRunSpec(spec, destination.Spec, output.Element != nil); refusal != nil {
		// Invalid output, such as an unusable element identifier, fails the
		// source run because no valid destination request can be created.
		_, err := e.endRun(ctx, run, RunFailed, Result{Detail: refusal.Error()}, HistoryEntry{})
		return nil, err
	}
	at := e.now()
	followed := append(append([]FollowedTransition(nil), run.Status.Followed...), FollowedTransition{
		Workflow: run.Spec.WorkflowID,
		Step:     step.Name,
		Action:   transition.On,
		Element:  run.Spec.Element,
	})
	next := Run{
		ID:   newID(),
		Spec: spec,
		Status: RunStatus{
			State:        RunQueued,
			Step:         startStep,
			CreationTime: at,
			Followed:     followed,
		},
	}
	// Create before advancing or ending the source. After a crash, the same
	// handover key finds the destination already created and resumes the source.
	err = e.store.CreateRun(ctx, next, destination.Spec)
	switch {
	case errors.Is(err, ErrRunMoved):
		return nil, nil
	case errors.Is(err, ErrHandoverTaken):
		// Another round or a pre-crash call already created the destination.
	case err != nil:
		return nil, fmt.Errorf("creating handover run for workflow %s: %w", spec.WorkflowID, err)
	default:
		e.note(ctx, next.ID, HistoryEntry{
			At:     at,
			Kind:   HistoryRunCreated,
			Step:   startStep,
			Detail: "handed over by the run " + run.ID,
		})
	}
	return followed, nil
}

// enterStep commits the visit and its initial attempts together. History is
// recorded after success, with the source transition before the new visit.
func (e *Engine[J]) enterStep(ctx context.Context, run *Run, step Step[J], passes []Pass, opening HistoryEntry, followed []FollowedTransition) (bool, error) {
	at := e.now()
	expectedEntry := run.Status.StepEntry
	next := *run
	next.Status.Step = step.Name
	next.Status.StepSince = at
	next.Status.StepEntry = expectedEntry + 1
	if passes != nil {
		next.Status.Passes = passes
	}
	if followed != nil {
		next.Status.Followed = followed
	}
	jobs := step.Jobs
	if step.Prepare != nil {
		jobs = []Job[J]{*step.Prepare}
	} else if len(jobs) == 0 && step.WrapUpJob != nil {
		jobs = []Job[J]{*step.WrapUpJob}
	}
	attempts := newJobRuns(next, step, jobs, at)
	if err := e.store.EnterStep(ctx, StepStart[J]{
		RunID: run.ID, ExpectedEntry: expectedEntry, Step: step.Name,
		At: at, Passes: passes, JobRuns: attempts, Followed: followed,
	}); err != nil {
		if errors.Is(err, ErrRunMoved) {
			return false, nil
		}
		return false, fmt.Errorf("writing the step of the run %s: %w", run.ID, err)
	}
	current, err := e.store.GetRun(ctx, run.ID)
	if err != nil {
		return false, fmt.Errorf("reading inputs after entering step %s of run %s: %w", step.Name, run.ID, err)
	}
	next.Spec.Events = current.Spec.Events
	*run = next
	if opening.Kind != "" {
		opening.At = at
		e.note(ctx, run.ID, opening)
	}
	e.note(ctx, run.ID, HistoryEntry{At: at, Kind: HistoryStepEntered, Step: step.Name, StepEntry: run.Status.StepEntry})
	e.noteJobRuns(ctx, attempts)
	return true, nil
}

// openJobRuns queues each job's first attempt without claiming capacity.
// The store deduplicates by step entry, job, and attempt number, making concurrent
// step initialization harmless.
func (e *Engine[J]) openJobRuns(ctx context.Context, run Run, step Step[J], jobs []Job[J]) error {
	if len(jobs) == 0 {
		return nil
	}
	at := e.now()
	attempts := newJobRuns(run, step, jobs, at)
	if err := e.store.CreateJobRuns(ctx, attempts); err != nil {
		if errors.Is(err, ErrJobRunTaken) || errors.Is(err, ErrRunMoved) {
			// Another round inserted these jobs; this batch wrote nothing.
			return nil
		}
		return fmt.Errorf("creating job attempts for run %s step %s: %w", run.ID, step.Name, err)
	}
	e.noteJobRuns(ctx, attempts)
	return nil
}

// newJobRuns prepares first attempts without writing scheduling state.
func newJobRuns[J any](run Run, step Step[J], jobs []Job[J], at time.Time) []JobRun[J] {
	attempts := make([]JobRun[J], 0, len(jobs))
	for _, job := range jobs {
		attempts = append(attempts, JobRun[J]{
			ID: newID(),
			Spec: JobRunSpec[J]{
				RunID:      run.ID,
				WorkflowID: run.Spec.WorkflowID,
				StepName:   step.Name,
				StepEntry:  run.Status.StepEntry,
				JobName:    job.Name,
				Attempt:    1,
				Element:    run.Spec.Element,
				Events:     run.Spec.Events,
				Job:        job.Spec,
			},
			Status: JobRunStatus{State: JobRunQueued, StateSince: at},
		})
	}
	return attempts
}

// noteJobRuns records creation only after the attempts have been committed.
func (e *Engine[J]) noteJobRuns(ctx context.Context, attempts []JobRun[J]) {
	for _, attempt := range attempts {
		e.note(ctx, attempt.Spec.RunID, HistoryEntry{
			At:        attempt.Status.StateSince,
			Kind:      HistoryJobRunCreated,
			Step:      attempt.Spec.StepName,
			StepEntry: attempt.Spec.StepEntry,
			JobRunID:  attempt.ID,
			Detail:    attempt.Spec.JobName,
		})
	}
}

// retryJob inserts the next attempt with a StartNotBefore backoff deadline.
// The scheduler discovers it on a later round; no timer is created here.
// It retains the failed attempt's step entry. Store uniqueness prevents two
// concurrent rounds from consuming extra attempts for the same failure.
func (e *Engine[J]) retryJob(ctx context.Context, run Run, step Step[J], job Job[J], failed JobRun[J], retryNumber int, policy RetryPolicy) error {
	at := e.now()
	attempt := failed.Spec.Attempt + 1
	next := failed
	next.ID = newID()
	next.Spec.Attempt = attempt
	next.Status = JobRunStatus{
		State:          JobRunQueued,
		StateSince:     at,
		StartNotBefore: at,
	}
	if retryNumber > 0 {
		next.Status.StartNotBefore = at.Add(policy.Wait(retryNumber))
	}
	if err := e.store.CreateJobRuns(ctx, []JobRun[J]{next}); err != nil {
		if errors.Is(err, ErrJobRunTaken) || errors.Is(err, ErrRunMoved) {
			// Another round already queued this retry.
			return nil
		}
		return fmt.Errorf("creating attempt %d for run %s job %s: %w", attempt, run.ID, job.Name, err)
	}
	e.note(ctx, run.ID, HistoryEntry{
		At:        at,
		Kind:      HistoryJobRunRetried,
		Step:      step.Name,
		StepEntry: next.Spec.StepEntry,
		JobRunID:  next.ID,
		Detail:    fmt.Sprintf("%s, attempt %d", job.Name, attempt),
	})
	return nil
}

// completedAttempts excludes operator interruptions from the failure retry budget.
func completedAttempts[J any](attempts []JobRun[J], jobName string) int {
	count := 0
	for _, attempt := range attempts {
		if attempt.Spec.JobName == jobName && attempt.Status.State != JobRunInterrupted {
			count++
		}
	}
	return count
}

// isStopped derives step cancellation from its latest attempts. This persists
// retry suppression across scheduling rounds without a separate step flag.
// Run cancellation also creates cancelled attempts, but ends the run so it no
// longer advances.
func isStopped[J any](latest map[string]JobRun[J]) bool {
	for _, attempt := range latest {
		if attempt.Status.State == JobRunCancelled {
			return true
		}
	}
	return false
}

// latestAttempts selects the last-created attempt per job. Input must contain
// one step visit in the store's creation order.
func latestAttempts[J any](attempts []JobRun[J]) map[string]JobRun[J] {
	latest := make(map[string]JobRun[J], len(attempts))
	for _, attempt := range attempts {
		latest[attempt.Spec.JobName] = attempt
	}
	return latest
}

// endJobRunOnTimeout stops an expired attempt, records timeout failure, and
// advances its run. State timeouts and execution timeouts share this path.
func (e *Engine[J]) endJobRunOnTimeout(ctx context.Context, attempt JobRun[J], detail string) error {
	if attempt.Status.State.holdsSlot() {
		cfg, err := e.JobRunConfig(ctx, attempt.ID)
		if err != nil {
			return err
		}
		diagnostic, err := e.runtime.Stop(ctx, attempt.ID, cfg.StopGracePeriod.AsDuration())
		if err != nil {
			if e.hasEndedWhileStopped(ctx, attempt.ID) {
				return nil
			}
			return fmt.Errorf("stopping timed-out job run %s: %w", attempt.ID, err)
		}
		if diagnostic != "" {
			detail += ": " + diagnostic
		}
	}
	// Record timeout history only if the ending succeeds. An attempt may have
	// completed while Stop waited; its own terminal report takes precedence.
	kind := FailureTimeout
	switch attempt.Status.State {
	case JobRunCreating:
		kind = FailureCreate
	case JobRunStarting:
		kind = FailureStart
	}
	err := e.endJobRun(ctx, attempt.ID, JobRunFailed, Result{
		Failure: Failure{Kind: kind},
		Detail:  detail,
	}, HistoryEntry{Kind: HistoryTimeoutHit, Detail: detail})
	var refusal *Refusal
	if errors.As(err, &refusal) {
		// Preserve the concurrently reported outcome.
		return nil
	}
	return err
}

// hasEndedWhileStopped checks whether a failed Stop raced with completion.
// A runtime may no longer find an already-finished container; a recorded ending
// makes that shutdown error harmless. If reloading fails, return false so the
// caller retains the original Stop error rather than assuming completion.
func (e *Engine[J]) hasEndedWhileStopped(ctx context.Context, id string) bool {
	attempt, err := e.store.GetJobRun(ctx, id)
	return err == nil && attempt.Status.State.IsTerminal()
}

// overBound checks elapsed time only when both a limit and start time are set.
func overBound(at, from time.Time, timeout time.Duration, bounded bool) bool {
	if !bounded || from.IsZero() {
		return false
	}
	return at.Sub(from) > timeout
}
