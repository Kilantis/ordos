package workflow

import "time"

// HistoryEntry records a user-facing run event. Scheduling decisions use state
// stored on the run rather than reconstructing it from this history.
type HistoryEntry struct {
	At   time.Time
	Kind HistoryKind
	// Step identifies the affected step. Run-level events record the current
	// or starting step to give context, or leave it empty if no step applies.
	Step string
	// StepEntry distinguishes repeated visits to the same step, so two
	// step-entered events can be identified as separate loop iterations.
	// Zero means no particular entry, including stopping a step while the run
	// is elsewhere or recording a run before it enters any step.
	StepEntry int
	// JobRunID identifies the affected attempt, or is empty for other events.
	JobRunID string
	Detail   string
}

// HistoryKind identifies the recorded event type.
type HistoryKind string

const (
	HistoryRunCreated         HistoryKind = "run-created"
	HistoryRunStarted         HistoryKind = "run-started"
	HistoryStepEntered        HistoryKind = "step-entered"
	HistoryStepStopped        HistoryKind = "step-stopped"
	HistoryTransitionFollowed HistoryKind = "transition-followed"
	HistoryJobRunCreated      HistoryKind = "job-run-created"
	HistoryJobRunStarted      HistoryKind = "job-run-started"
	HistoryJobRunEnded        HistoryKind = "job-run-ended"
	HistoryJobRunRetried      HistoryKind = "job-run-retried"
	HistoryTimeoutHit         HistoryKind = "timeout-hit"
	HistoryRunPaused          HistoryKind = "run-paused"
	HistoryRunResumed         HistoryKind = "run-resumed"
	HistoryRunCancelled       HistoryKind = "run-cancelled"
	HistoryRunEnded           HistoryKind = "run-ended"
)

// transitionDetail formats a transition for display. Loop checks use structured
// run state and do not parse this text.
func transitionDetail(transition Transition) string {
	displayAction := transition.On
	if displayAction == "" {
		displayAction = "-"
	}
	destination := transition.Workflow
	if transition.End {
		destination = "end"
	} else if destination == "" {
		destination = transition.Step
	} else if transition.Step != "" {
		destination += "/" + transition.Step
	}
	return displayAction + " -> " + destination
}
