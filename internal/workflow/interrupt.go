package workflow

import (
	"context"
	"errors"
	"fmt"
)

// InterruptRun stops active attempts for standby. Queued jobs remain queued;
// interrupted jobs receive new attempts when scheduling resumes.
func (e *Engine[J]) InterruptRun(ctx context.Context, runID string) error {
	run, err := e.store.GetRun(ctx, runID)
	if err != nil {
		return err
	}
	if run.Status.State.IsTerminal() {
		return refuseEndedRun(run.Status.State)
	}
	attempts, err := e.listJobRuns(ctx, JobRunQuery{
		RunID: runID, States: []JobRunState{JobRunCreating, JobRunStarting, JobRunRunning, JobRunInterrupting}, Limit: maxPage,
	})
	if err != nil {
		return err
	}
	var faults error
	for _, attempt := range attempts {
		faults = errors.Join(faults, e.interruptJobRun(ctx, attempt))
	}
	return faults
}

// Record the stop request before contacting the runtime. A completion report
// caused by shutdown must not turn a standby interruption into an ordinary failure.
func (e *Engine[J]) interruptJobRun(ctx context.Context, attempt JobRun[J]) error {
	cfg, err := e.JobRunConfig(ctx, attempt.ID)
	if err != nil {
		return err
	}
	for range maxStateChanges {
		if attempt.Status.State.IsTerminal() || attempt.Status.State == JobRunQueued {
			return nil
		}
		if attempt.Status.State != JobRunInterrupting {
			state := JobRunInterrupting
			at := e.now()
			err := e.store.UpdateJobRun(ctx, attempt.ID, attempt.Status.State, JobRunUpdate{State: &state, StateSince: &at})
			if errors.Is(err, ErrJobRunMoved) {
				attempt, err = e.store.GetJobRun(ctx, attempt.ID)
				if err != nil {
					return err
				}
				continue
			}
			if err != nil {
				return fmt.Errorf("requesting interruption of job run %s: %w", attempt.ID, err)
			}
		}
		if _, err := e.runtime.Stop(ctx, attempt.ID, cfg.StopGracePeriod.AsDuration()); err != nil {
			if e.hasEndedWhileStopped(ctx, attempt.ID) {
				return nil
			}
			return fmt.Errorf("interrupting job run %s: %w", attempt.ID, err)
		}
		err := e.EndJobRun(ctx, attempt.ID, JobRunInterrupted, Result{})
		var refusal *Refusal
		if errors.As(err, &refusal) && e.hasEndedWhileStopped(ctx, attempt.ID) {
			return nil
		}
		return err
	}
	return fmt.Errorf("interrupting job run %s: concurrent state changes", attempt.ID)
}
