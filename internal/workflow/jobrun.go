package workflow

import (
	"time"
)

// JobRun records one attempt at a job. Retries create new records instead of
// resetting earlier attempts, preserving each failure's state, timing, and result.
type JobRun[J any] struct {
	ID     string
	Spec   JobRunSpec[J]
	Status JobRunStatus
}

// JobRunSpec is the immutable specification for an attempt.
type JobRunSpec[J any] struct {
	RunID      string
	WorkflowID string
	StepName   string
	JobName    string
	// StepEntry identifies the step visit that created this attempt, keeping
	// attempts from separate loop iterations distinct.
	StepEntry int
	// Attempt counts executions from one, including resumed interruptions,
	// and resets on each new visit to the step.
	Attempt int
	Element Element
	// Events captures the run input. Every step and retry uses the same sequence.
	Events []Event
	// Job is interpreted by the runtime, not the engine.
	Job J
}

// JobRunStatus records an attempt's lifecycle, timing, slot, and result.
type JobRunStatus struct {
	State JobRunState
	// StateSince starts the timeout clock for the current state.
	StateSince time.Time
	// StartNotBefore implements retry backoff. The scheduler skips this attempt
	// until that time; no separate timer wakes the attempt.
	StartNotBefore time.Time
	StartedAt      time.Time
	EndedAt        time.Time
	// Slot ranges from one to the configured capacity; zero means unassigned.
	// A terminal state releases capacity without clearing the number, preserving
	// which slot the completed attempt used.
	Slot   int
	Result Result
}

// JobRunUpdate changes an attempt's status. Nil fields are left unchanged.
// A State change requires StateSince to settle run and step time budgets.
type JobRunUpdate struct {
	State      *JobRunState
	StateSince *time.Time
	StartedAt  *time.Time
	EndedAt    *time.Time
	Result     *Result
}

// Result records a job's output. Action selects a transition; a destination run
// receives this output as input. Element may select that run's element.
type Result struct {
	// Action selects a declared transition after success. Empty or unknown
	// actions follow normal step order.
	Action string
	// OutputContent is a bounded inline payload, like Event.Content.
	OutputContent string
	// OutputKey references an immutable input collection, or is empty.
	OutputKey string
	// Element overrides the next run's element. Nil preserves the current one.
	Element *Element
	Failure Failure
	// Detail is displayed to users and is not interpreted by the engine.
	Detail string
}

// Failure describes an unsuccessful job outcome.
type Failure struct {
	Kind FailureKind
	// ExitCode is the script status for FailureExited, or the worker status
	// for FailureWorker or FailureWorkerLost when its container exit code is available.
	ExitCode int
}

// JobRunState describes an attempt's lifecycle. State transitions only advance.
type JobRunState string

const (
	JobRunQueued       JobRunState = "queued"
	JobRunCreating     JobRunState = "creating"
	JobRunStarting     JobRunState = "starting"
	JobRunRunning      JobRunState = "running"
	JobRunInterrupting JobRunState = "interrupting"
	JobRunInterrupted  JobRunState = "interrupted"
	JobRunSucceeded    JobRunState = "succeeded"
	JobRunFailed       JobRunState = "failed"
	JobRunCancelled    JobRunState = "cancelled"
)

// FailureKind classifies a job failure.
type FailureKind string

const (
	FailureNone          FailureKind = ""
	FailureConfiguration FailureKind = "configuration" // job declaration cannot be satisfied
	FailureCreate        FailureKind = "create"        // container creation failed
	FailureWorker        FailureKind = "worker"        // worker reported an execution failure
	FailureStart         FailureKind = "start"         // the job failed to start
	FailureExited        FailureKind = "exited"        // the job exited with a nonzero code
	FailureTimeout       FailureKind = "timeout"       // a time limit expired
	FailureWorkerLost    FailureKind = "worker-lost"   // container ended without a worker result
	FailureRuntimeLost   FailureKind = "runtime-lost"  // the runtime lost the job
)

// rank returns the lifecycle order and whether the state is valid. All terminal
// states share a rank because transitions between them are forbidden.
func (s JobRunState) rank() (int, bool) {
	switch s {
	case JobRunQueued:
		return 0, true
	case JobRunCreating:
		return 1, true
	case JobRunStarting:
		return 2, true
	case JobRunRunning:
		return 3, true
	case JobRunInterrupting:
		return 4, true
	case JobRunSucceeded, JobRunFailed, JobRunCancelled, JobRunInterrupted:
		return 5, true
	}
	return 0, false
}

// IsTerminal reports whether the job attempt has completed.
func (s JobRunState) IsTerminal() bool {
	return s == JobRunSucceeded || s == JobRunFailed || s == JobRunCancelled || s == JobRunInterrupted
}

// holdsSlot reports whether the state consumes job capacity.
func (s JobRunState) holdsSlot() bool {
	return s == JobRunCreating || s == JobRunStarting || s == JobRunRunning || s == JobRunInterrupting
}

// isActive reports whether the attempt is unfinished.
func (s JobRunState) isActive() bool { return !s.IsTerminal() }

// Retryable identifies infrastructure failures without a reported worker result.
func (k FailureKind) Retryable() bool {
	switch k {
	case FailureCreate, FailureStart, FailureWorkerLost, FailureRuntimeLost:
		return true
	default:
		return false
	}
}
