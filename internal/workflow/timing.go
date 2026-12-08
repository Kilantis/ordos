package workflow

import "time"

// RunTiming accounts for execution and deliberate retry waits, excluding idle
// capacity waits and pauses once the last executing job has finished.
type RunTiming struct {
	RunElapsed  time.Duration
	StepElapsed time.Duration
	StepEntry   int
	UpdatedAt   time.Time
	Active      bool
	// ActiveUntil bounds a retry wait. Zero means an executing job keeps time running.
	ActiveUntil time.Time
}

// Elapse advances the counters without changing the current activity decision.
// An earlier timestamp cannot subtract elapsed time after concurrent reports.
func (t *RunTiming) Elapse(at time.Time) {
	if !at.After(t.UpdatedAt) {
		return
	}
	until := at
	if !t.ActiveUntil.IsZero() && t.ActiveUntil.Before(until) {
		until = t.ActiveUntil
	}
	if t.Active && !t.UpdatedAt.IsZero() && until.After(t.UpdatedAt) {
		elapsed := until.Sub(t.UpdatedAt)
		t.RunElapsed += elapsed
		t.StepElapsed += elapsed
	}
	t.UpdatedAt = at
}

// Refresh settles the previous interval and selects the next one from current
// state. Overlapping jobs and nested pauses share one clock, so time is counted once.
func (t *RunTiming) Refresh(at time.Time, state RunState, stepEntry int, paused bool, attempts []JobRunStatus) {
	t.Elapse(at)
	if t.StepEntry != stepEntry {
		t.StepEntry = stepEntry
		t.StepElapsed = 0
	}
	t.Active, t.ActiveUntil = false, time.Time{}
	if state.IsTerminal() || state == RunQueued {
		return
	}
	for _, attempt := range attempts {
		if (attempt.State == JobRunRunning || attempt.State == JobRunInterrupting) && !attempt.StartedAt.IsZero() {
			t.Active = true
			return
		}
	}
	if paused || state == RunPaused {
		return
	}
	for _, attempt := range attempts {
		if attempt.State == JobRunQueued && attempt.StartNotBefore.After(at) && attempt.StartNotBefore.After(t.ActiveUntil) {
			t.Active, t.ActiveUntil = true, attempt.StartNotBefore
		}
	}
}
