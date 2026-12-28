package workflow

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
)

// ReservedSlot is the capacity slot reserved for the server's own workflows.
// Ordinary jobs claim slots numbered from one, so this lane neither consumes
// nor exceeds the configured MaxConcurrentJobs.
const ReservedSlot = 0

// RunScheduler executes one scheduling round. Callers invoke it periodically or
// after events such as job completion; the engine starts no timer.
//
// It handles timeouts, serves queued jobs of active runs, then starts new runs
// with remaining capacity. Prioritizing active runs lets existing work finish
// before new work competes for slots. Independent failures are collected while
// the rest of the round proceeds.
func (e *Engine[J]) RunScheduler(ctx context.Context) error {
	definitions := make(map[string]Workflow[J])
	faults := e.sweep(ctx, definitions)
	// Reserved work has its own slot and ignores ordos pause, so an
	// operator can verify a paused or saturated installation. It is served
	// first: its lane is never contended by ordinary work.
	faults = errors.Join(faults, e.serveReserved(ctx, definitions))
	paused, err := e.store.IsPaused(ctx)
	if err != nil {
		// Do not admit work when the pause state cannot be verified.
		return errors.Join(faults, fmt.Errorf("reading whether the engine is paused: %w", err))
	}
	if paused {
		// Engaged jobs keep their own timeout while draining during a pause.
		return faults
	}
	free, err := e.freeSlots(ctx)
	if err != nil {
		// Capacity cannot be allocated without knowing current occupancy.
		return errors.Join(faults, err)
	}
	// The store orders active runs by effective priority, then arrival.
	free, serveErr := e.serveJobs(ctx, free)
	faults = errors.Join(faults, serveErr)
	if len(free) == 0 {
		return faults
	}
	stepsEntered, startErr := e.startRuns(ctx, definitions, len(free))
	faults = errors.Join(faults, startErr)
	if stepsEntered {
		// Use available slots immediately for jobs from newly started runs.
		_, serveErr := e.serveJobs(ctx, free)
		faults = errors.Join(faults, serveErr)
	}
	return faults
}

// freeSlots returns unoccupied slot numbers within remaining capacity. Count all
// occupied slots, including numbers above a recently reduced capacity; checking
// only numbers up to the new capacity would allow too many concurrent jobs.
func (e *Engine[J]) freeSlots(ctx context.Context) ([]int, error) {
	taken, err := e.store.ListTakenSlots(ctx)
	if err != nil {
		return nil, fmt.Errorf("reading occupied job slots: %w", err)
	}
	occupied := make(map[int]bool, len(taken))
	for _, slot := range taken {
		if slot == ReservedSlot {
			// The reserved lane lies outside the configured capacity: counting
			// it would let a check starve the ordinary work it is verifying.
			continue
		}
		occupied[slot] = true
	}
	capacity := e.config().MaxConcurrentJobs
	remainingCapacity := capacity - len(occupied)
	free := make([]int, 0, max(remainingCapacity, 0))
	for slot := 1; slot <= capacity && len(free) < remainingCapacity; slot++ {
		if !occupied[slot] {
			free = append(free, slot)
		}
	}
	return free, nil
}

// serveReserved runs one scheduling round restricted to reserved workflows.
// ReservedSlot lies outside the configured capacity, and its unique claim
// admits a single reserved attempt at a time across concurrent servers.
func (e *Engine[J]) serveReserved(ctx context.Context, definitions map[string]Workflow[J]) error {
	taken, err := e.store.ListTakenSlots(ctx)
	if err != nil {
		return fmt.Errorf("reading occupied job slots: %w", err)
	}
	if slices.Contains(taken, ReservedSlot) {
		// The reserved lane is busy; its attempt completes before another starts.
		return nil
	}
	free, faults := e.serveJobsFrom(ctx, []int{ReservedSlot}, e.store.ListStartableReservedJobRuns)
	if len(free) == 0 {
		return faults
	}
	stepsEntered, startErr := e.startRunsFrom(ctx, definitions, len(free), e.store.ListStartableReservedRuns)
	faults = errors.Join(faults, startErr)
	if stepsEntered {
		_, serveErr := e.serveJobsFrom(ctx, free, e.store.ListStartableReservedJobRuns)
		faults = errors.Join(faults, serveErr)
	}
	return faults
}

// serveJobs assigns slots to eligible attempts in store order and returns unused
// slots. The store filters paused work before applying the query limit.
func (e *Engine[J]) serveJobs(ctx context.Context, free []int) ([]int, error) {
	return e.serveJobsFrom(ctx, free, e.store.ListStartableJobRuns)
}

// serveJobsFrom serves the attempts one lane's query returns.
func (e *Engine[J]) serveJobsFrom(ctx context.Context, free []int, waitingJobs func(context.Context, time.Time, int) ([]JobRun[J], error)) ([]int, error) {
	if len(free) == 0 {
		return free, nil
	}
	at := e.now()
	waiting, err := waitingJobs(ctx, at, len(free))
	if err != nil {
		return free, fmt.Errorf("reading the job runs that could start: %w", err)
	}
	var faults error
	for _, attempt := range waiting {
		if len(free) == 0 {
			return free, faults
		}
		remainingSlots, claimed, err := e.takeSlot(ctx, attempt, free)
		free = remainingSlots
		if errors.Is(err, ErrJobRunLeftQueue) {
			// Another server claimed the attempt. Keep our candidate slot for
			// the next one; this failed claim did not consume it.
			continue
		}
		if err != nil {
			// A failure for one attempt must not block unrelated jobs.
			faults = errors.Join(faults, err)
			continue
		}
		if !claimed {
			// Other schedulers claimed every candidate slot.
			return free, faults
		}
	}
	return free, faults
}

// takeSlot claims a candidate slot and starts the attempt. It returns remaining
// candidates and whether a claim succeeded. Slot conflicts remove that candidate;
// an attempt that left the queue leaves the candidate available for another job.
func (e *Engine[J]) takeSlot(ctx context.Context, attempt JobRun[J], free []int) ([]int, bool, error) {
	at := e.now()
	for len(free) > 0 {
		slot := free[0]
		err := e.store.TakeSlot(ctx, attempt.ID, slot, at, e.config())
		if errors.Is(err, ErrSlotTaken) {
			free = free[1:]
			continue
		}
		if errors.Is(err, ErrJobRunLeftQueue) {
			return free, false, err
		}
		if err != nil {
			return free, false, fmt.Errorf("claiming slot %d for job run %s: %w", slot, attempt.ID, err)
		}
		free = free[1:]
		if err := e.runtime.Start(ctx, attempt.ID, attempt.Spec); err != nil {
			// Normal failure handling releases the slot and applies retry policy.
			endErr := e.EndJobRun(ctx, attempt.ID, JobRunFailed, Result{
				Failure: Failure{Kind: FailureCreate},
				Detail:  err.Error(),
			})
			if endErr != nil {
				return free, true, endErr
			}
			return free, true, nil
		}
		return free, true, nil
	}
	return free, false, nil
}

// startRuns starts up to capacity eligible runs and reports whether any entered
// their first step. Group conflicts leave runs queued. The store excludes paused
// workflows; definitions are loaded here to initialize each starting step.
func (e *Engine[J]) startRuns(ctx context.Context, definitions map[string]Workflow[J], capacity int) (bool, error) {
	return e.startRunsFrom(ctx, definitions, capacity, e.store.ListStartableRuns)
}

// startRunsFrom starts the runs one lane's query returns.
func (e *Engine[J]) startRunsFrom(ctx context.Context, definitions map[string]Workflow[J], capacity int, waitingRuns func(context.Context, time.Time, int) ([]Run, error)) (bool, error) {
	at := e.now()
	waiting, err := waitingRuns(ctx, at, capacity)
	if err != nil {
		return false, fmt.Errorf("reading the runs that could start: %w", err)
	}
	stepsEntered := false
	var faults error
	for _, run := range waiting {
		definition, err := e.readRunWorkflow(ctx, definitions, run.ID)
		if err != nil {
			faults = errors.Join(faults, err)
			continue
		}
		err = e.store.StartRun(ctx, run.ID, at, e.config())
		if errors.Is(err, ErrGroupTaken) || errors.Is(err, ErrRunLimitReached) || errors.Is(err, ErrRunLeftQueue) {
			// Atomic admission lost to another run or scheduler; no cleanup is needed.
			continue
		}
		if err != nil {
			faults = errors.Join(faults, fmt.Errorf("starting the run %s: %w", run.ID, err))
			continue
		}
		run.Status.State = RunRunning
		run.Status.StartTime = at
		e.note(ctx, run.ID, HistoryEntry{At: at, Kind: HistoryRunStarted, Step: run.Status.Step})
		step, exists := definition.Spec.step(run.Status.Step)
		if !exists {
			faults = errors.Join(faults, fmt.Errorf("run %s: starting step %s no longer exists in workflow %s", run.ID, run.Status.Step, run.Spec.WorkflowID))
			continue
		}
		entered, err := e.enterStep(ctx, &run, step, nil, HistoryEntry{}, nil)
		if err != nil {
			faults = errors.Join(faults, err)
			continue
		}
		if !entered {
			// Another round already initialized this step's jobs.
			continue
		}
		stepsEntered = true
		// Empty steps can advance immediately, without waiting for another round.
		if err := e.advance(ctx, run); err != nil {
			faults = errors.Join(faults, err)
		}
	}
	return stepsEntered, faults
}

// sweep handles job, state, step, and run timeouts. It also resumes runs whose
// completed steps were not advanced, such as after a server stopped mid-round.
func (e *Engine[J]) sweep(ctx context.Context, definitions map[string]Workflow[J]) error {
	at := e.now()
	return errors.Join(e.sweepJobRuns(ctx, definitions, at), e.sweepRuns(ctx, definitions, at))
}

// sweepJobRuns completes pending interruptions and enforces job timeouts.
func (e *Engine[J]) sweepJobRuns(ctx context.Context, definitions map[string]Workflow[J], at time.Time) error {
	q := JobRunQuery{
		States: []JobRunState{JobRunCreating, JobRunStarting, JobRunRunning, JobRunInterrupting},
		Limit:  maxPage,
	}
	var faults error
	for {
		page, err := e.store.ListJobRuns(ctx, q)
		if err != nil {
			return errors.Join(faults, fmt.Errorf("reading active job runs: %w", err))
		}
		for _, attempt := range page.Items {
			if attempt.Status.State == JobRunInterrupting {
				faults = errors.Join(faults, e.interruptJobRun(ctx, attempt))
				continue
			}
			timedOut, detail, err := e.overJobBound(ctx, definitions, attempt, at)
			if err != nil {
				faults = errors.Join(faults, err)
				continue
			}
			if !timedOut {
				continue
			}
			if err := e.endJobRunOnTimeout(ctx, attempt, detail); err != nil {
				faults = errors.Join(faults, err)
			}
		}
		if page.Next == "" {
			return faults
		}
		q.Cursor = page.Next
	}
}

// overJobBound checks the current state's timeout or the job execution timeout
// and returns a description suitable for the result and history.
func (e *Engine[J]) overJobBound(ctx context.Context, definitions map[string]Workflow[J], attempt JobRun[J], at time.Time) (bool, string, error) {
	cfg, err := e.JobRunConfig(ctx, attempt.ID)
	if err != nil {
		return false, "", err
	}
	switch attempt.Status.State {
	case JobRunCreating:
		timeout := cfg.Limits.Creating.AsDuration()
		if overBound(at, attempt.Status.StateSince, timeout, timeout > 0) {
			return true, fmt.Sprintf("job creation exceeded %s", Duration(timeout)), nil
		}
		return false, "", nil
	case JobRunStarting:
		timeout := cfg.Limits.Starting.AsDuration()
		if overBound(at, attempt.Status.StateSince, timeout, timeout > 0) {
			return true, fmt.Sprintf("job startup exceeded %s", Duration(timeout)), nil
		}
		return false, "", nil
	}
	workflow, err := e.readRunWorkflow(ctx, definitions, attempt.Spec.RunID)
	if err != nil {
		return false, "", err
	}
	step, exists := workflow.Spec.step(attempt.Spec.StepName)
	if !exists {
		return false, "", nil
	}
	for _, job := range step.jobs() {
		if job.Name != attempt.Spec.JobName {
			continue
		}
		timeout := cfg.Limits.JobTimeout(job.Timeout)
		if overBound(at, attempt.Status.StartedAt, timeout, timeout > 0) {
			return true, fmt.Sprintf("job execution exceeded %s", Duration(timeout)), nil
		}
		return false, "", nil
	}
	return false, "", nil
}

// sweepRuns handles run and step timeouts, then advances completed steps.
func (e *Engine[J]) sweepRuns(ctx context.Context, definitions map[string]Workflow[J], at time.Time) error {
	q := RunQuery{Kind: AllRuns, States: []RunState{RunQueued, RunRunning, RunPaused}, Limit: maxPage}
	var faults error
	for {
		page, err := e.store.ListRuns(ctx, q)
		if err != nil {
			return errors.Join(faults, fmt.Errorf("reading active runs: %w", err))
		}
		for _, run := range page.Items {
			ending, err := e.store.GetRunEnding(ctx, run.ID)
			if err != nil {
				faults = errors.Join(faults, err)
				continue
			}
			if ending != nil {
				_, err := e.finishRun(ctx, run, *ending)
				faults = errors.Join(faults, err)
				continue
			}
			if run.Status.State == RunQueued {
				continue
			}
			timedOut, err := e.sweepRun(ctx, definitions, run, at)
			if err != nil {
				// One invalid run, such as a removed current step, must not block
				// unrelated workflows.
				faults = errors.Join(faults, err)
				continue
			}
			if timedOut {
				continue
			}
			// Recover progress if the last job ended while the server was stopping.
			if err := e.advance(ctx, run); err != nil {
				faults = errors.Join(faults, err)
			}
		}
		if page.Next == "" {
			return faults
		}
		q.Cursor = page.Next
	}
}

// sweepRun ends a run that exceeded its workflow, project, or current step timeout.
// The boolean reports whether timeout handling was attempted.
func (e *Engine[J]) sweepRun(ctx context.Context, definitions map[string]Workflow[J], run Run, at time.Time) (bool, error) {
	timing, err := e.store.GetRunTiming(ctx, run.ID, at)
	if err != nil {
		return false, fmt.Errorf("reading time budgets for run %s: %w", run.ID, err)
	}
	definition, err := e.readRunWorkflow(ctx, definitions, run.ID)
	if err != nil {
		return false, err
	}
	// The shorter configured run timeout wins.
	cfg, err := e.runConfig(ctx, run.ID)
	if err != nil {
		return false, err
	}
	if timeout, bounded := shorterBound(definition.Spec.Timeout, cfg.Limits.Run); bounded && timing.RunElapsed > timeout {
		return true, e.endOnTimeout(ctx, run, fmt.Sprintf("run exceeded %s", Duration(timeout)))
	}
	step, exists := definition.Spec.step(run.Status.Step)
	if !exists || step.Timeout <= 0 {
		return false, nil
	}
	// The activity budget spans every attempt in this step visit; retries do
	// not reset it. Pauses and starvation are accounted for by RunTiming.
	if timing.StepEntry == run.Status.StepEntry && timing.StepElapsed > step.Timeout.AsDuration() {
		return true, e.endOnTimeout(ctx, run, fmt.Sprintf("step %s exceeded %s", step.Name, step.Timeout))
	}
	return false, nil
}

// endOnTimeout stops active jobs and fails the run. Timeout history is recorded
// with a successful ending; failed shutdown must not claim the run has ended.
func (e *Engine[J]) endOnTimeout(ctx context.Context, run Run, detail string) error {
	_, err := e.endRun(ctx, run, RunFailed, Result{
		Failure: Failure{Kind: FailureTimeout},
		Detail:  detail,
	}, HistoryEntry{Kind: HistoryTimeoutHit, Detail: detail})
	return err
}

// shorterBound returns the shorter positive timeout, treating zero as unset.
func shorterBound(first, second Duration) (time.Duration, bool) {
	switch {
	case first <= 0 && second <= 0:
		return 0, false
	case first <= 0:
		return second.AsDuration(), true
	case second <= 0:
		return first.AsDuration(), true
	case first < second:
		return first.AsDuration(), true
	default:
		return second.AsDuration(), true
	}
}

// readRunWorkflow caches captured definitions for one round, keyed by run ID.
func (e *Engine[J]) readRunWorkflow(ctx context.Context, definitions map[string]Workflow[J], id string) (Workflow[J], error) {
	if definition, cached := definitions[id]; cached {
		return definition, nil
	}
	definition, err := e.store.GetRunWorkflow(ctx, id)
	if err != nil {
		return Workflow[J]{}, fmt.Errorf("reading the definition of run %s: %w", id, err)
	}
	definitions[id] = definition
	return definition, nil
}
