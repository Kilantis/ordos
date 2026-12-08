package workflow

import (
	"context"
	"errors"
	"time"
)

// Runtime starts and stops jobs. The engine learns state through reports rather
// than polling this interface. External reconciliation reports lost jobs as
// completed attempts with a failure.
type Runtime[J any] interface {
	// Start begins an attempt. An error ends it with FailureCreate.
	Start(ctx context.Context, jobRunID string, spec JobRunSpec[J]) error
	// Stop requests graceful shutdown, then kills the job after grace expires.
	// The optional diagnostic describes runtime state before termination.
	Stop(ctx context.Context, jobRunID string, grace time.Duration) (string, error)
}

// Store persists engine state, including snapshots and traversal counts.
// Claims and conditional writes arbitrate concurrent callers without partial
// mutations. The method comments describe the required state guards.
// Scheduler queries filter eligibility before limiting their results.
type Store[J any] interface {
	// RequestRunEnd closes progression before draining jobs. The first request
	// wins; expectedEntry prevents a stale step from ending a later visit.
	RequestRunEnd(ctx context.Context, id string, expectedEntry int, ending RunEnding) (RunEnding, error)
	GetRunEnding(ctx context.Context, id string) (*RunEnding, error)
	// CreateWorkflow inserts revision one or returns ErrWorkflowExists.
	CreateWorkflow(ctx context.Context, id string, spec Spec[J]) error
	// UpdateWorkflow replaces the expected revision and increments it atomically.
	UpdateWorkflow(ctx context.Context, id string, expectedRevision int64, spec Spec[J]) error
	// DeleteWorkflow checks revision and incoming references in one write.
	DeleteWorkflow(ctx context.Context, id string, expectedRevision int64) error
	// GetWorkflow returns ErrNoWorkflow if the identifier does not exist.
	GetWorkflow(ctx context.Context, id string) (Workflow[J], error)
	ListWorkflows(ctx context.Context, q WorkflowQuery) (Page[Workflow[J]], error)
	// SetWorkflowPaused returns ErrNoWorkflow if the identifier does not exist.
	SetWorkflowPaused(ctx context.Context, id string, paused bool, at time.Time) error

	// CreateRun inserts a run. A duplicate handover returns ErrHandoverTaken
	// without writing anything, leaving the original destination run intact.
	// The definition and its concurrency group are captured in the same write;
	// run.Spec.WorkflowRevision identifies the supplied definition's revision.
	CreateRun(ctx context.Context, run Run, definition Spec[J]) error
	// GetAdmission returns the recorded run before consulting today's definitions.
	// An unknown key returns ErrNoAdmission; another fingerprint returns ErrAdmissionConflict.
	GetAdmission(ctx context.Context, identity Admission) (Run, error)
	// AdmitRun atomically reuses an admission, joins a queued matching run, or
	// inserts the proposed run. Aggregate is decided by the engine; matching uses
	// workflow revision, element, and the single event's name, in arrival order.
	// ErrRunFull leaves inputs and the admission identity unchanged.
	AdmitRun(ctx context.Context, admission RunAdmission[J]) (Run, error)
	// GetRunWorkflow returns the captured definition and revision. Only its
	// operational pause status is read from the published workflow definition.
	GetRunWorkflow(ctx context.Context, runID string) (Workflow[J], error)
	// EnterStep records a new visit and its initial attempts atomically. The run
	// must be running at ExpectedEntry; otherwise ErrRunMoved leaves it unchanged.
	// Attempt conflicts return ErrJobRunTaken without changing the visit or jobs.
	// Initial attempts capture the run's original inputs, including queued
	// aggregation. Nil Passes and Followed preserve traversal counts; diagnostic
	// history is separate.
	EnterStep(ctx context.Context, start StepStart[J]) error
	// StartRun claims the group and element across running and paused runs,
	// then starts a queued run. Terminal completion releases the claim.
	// Published workflow/group run limits are checked in the same transaction.
	// ErrGroupTaken, ErrRunLimitReached and ErrRunLeftQueue leave it unchanged.
	StartRun(ctx context.Context, id string, at time.Time, config ...Config) error
	// Config snapshots are captured atomically on a successful start. Found is
	// false for records created before runtime settings were persisted.
	GetRunConfig(ctx context.Context, id string) (Config, bool, error)
	GetJobRunConfig(ctx context.Context, id string) (Config, bool, error)
	// GetRun returns ErrNoRun if the identifier does not exist.
	GetRun(ctx context.Context, id string) (Run, error)
	ListRuns(ctx context.Context, q RunQuery) (Page[Run], error)
	// ChangeRunState applies pause or resume only if the current state equals
	// expected. A mismatch returns ErrRunMoved without changing the run.
	// Terminal states cannot be changed; endings belong to EndRun.
	ChangeRunState(ctx context.Context, id string, expected, next RunState, at time.Time) error
	// GetRunTiming projects the activity budget to at. State mutations must
	// settle the previous interval atomically before establishing the next one.
	GetRunTiming(ctx context.Context, id string, at time.Time) (RunTiming, error)
	// EndRun atomically records the terminal state, result and completion time
	// if unfinished. Otherwise it returns ErrRunEnded without changes.
	// Use this method for endings; ChangeRunState only serves pause and resume.
	EndRun(ctx context.Context, id string, state RunState, result Result, at time.Time) error
	// CreateJobRuns inserts attempts atomically. ErrJobRunTaken means a job,
	// step entry, and attempt number already exists; no attempts are inserted.
	CreateJobRuns(ctx context.Context, jobRuns []JobRun[J]) error
	// TakeSlot claims a slot across active attempts, including pending shutdown,
	// and moves the queued attempt to creating. Terminal completion releases it.
	// ErrSlotTaken tells the scheduler to try another slot; ErrJobRunLeftQueue
	// tells it another scheduler has already claimed this attempt.
	TakeSlot(ctx context.Context, jobRunID string, slot int, at time.Time, config ...Config) error
	// GetJobRun returns ErrNoJobRun if the identifier does not exist.
	GetJobRun(ctx context.Context, id string) (JobRun[J], error)
	// ListJobRuns orders attempts by creation across pages. Within one step
	// entry and job, the last-created attempt determines current status.
	ListJobRuns(ctx context.Context, q JobRunQuery) (Page[JobRun[J]], error)
	// UpdateJobRun applies an update only if the current state equals expectedState.
	// A mismatch returns ErrJobRunMoved without changes.
	UpdateJobRun(ctx context.Context, id string, expectedState JobRunState, u JobRunUpdate) error

	// ListStartableRuns returns queued runs of unpaused workflows in
	// QueuePolicy.Position order, with insertion order breaking ties.
	// Reserved workflows are excluded: they are served by their own lane.
	ListStartableRuns(ctx context.Context, at time.Time, limit int) ([]Run, error)
	// ListStartableJobRuns returns queued attempts with StartNotBefore <= at,
	// in run order, belonging to running runs and unpaused workflows.
	// Reserved workflows are excluded, as in ListStartableRuns.
	ListStartableJobRuns(ctx context.Context, at time.Time, limit int) ([]JobRun[J], error)
	// ListStartableReservedRuns and ListStartableReservedJobRuns select the same
	// eligible work for reserved workflows only. ordos pause does not
	// filter them: reserved work runs on a paused project, from ReservedSlot.
	ListStartableReservedRuns(ctx context.Context, at time.Time, limit int) ([]Run, error)
	ListStartableReservedJobRuns(ctx context.Context, at time.Time, limit int) ([]JobRun[J], error)
	// IsReservedRun reports whether a run belongs to a reserved workflow.
	// An unknown run is not reserved.
	IsReservedRun(ctx context.Context, id string) (bool, error)
	ListTakenSlots(ctx context.Context) ([]int, error)
	CountRuns(ctx context.Context, states []RunState) (map[RunState]int, error)

	AppendHistory(ctx context.Context, runID string, entry HistoryEntry) error
	ListHistory(ctx context.Context, runID string, q HistoryQuery) (Page[HistoryEntry], error)

	IsPaused(ctx context.Context) (bool, error)
	SetPaused(ctx context.Context, paused bool, at time.Time) error
}

// RunEnding is a durable request to drain jobs and then finish a run.
type RunEnding struct {
	State   RunState
	Result  Result
	Opening HistoryEntry
	// StopGracePeriod preserves an operator override across shutdown retries.
	StopGracePeriod *Duration
}

var (
	// Missing records are distinct from failures to access the store.
	ErrNoWorkflow        = errors.New("workflow not found")
	ErrWorkflowExists    = errors.New("workflow already exists")
	ErrWorkflowChanged   = errors.New("workflow revision changed concurrently")
	ErrNoRun             = errors.New("run not found")
	ErrNoAdmission       = errors.New("admission not found")
	ErrAdmissionConflict = errors.New("admission key already identifies another request")
	ErrNoJobRun          = errors.New("job run not found")
	// ErrGroupTaken means another active run owns this group and element.
	// The rejected run remains queued until the group is released.
	ErrGroupTaken = errors.New("concurrency group and element already have an active run")
	// ErrRunLimitReached leaves a run queued until its workflow or group has room.
	ErrRunLimitReached = errors.New("workflow or group concurrent run limit reached")
	// ErrSlotTaken means another attempt owns the slot. The scheduler tries
	// another slot within the configured capacity.
	ErrSlotTaken = errors.New("slot occupied by another attempt")
	// ErrRunLeftQueue means the run is no longer queued. Aggregation must
	// create a new run instead of attaching an event after execution started.
	ErrRunLeftQueue = errors.New("run no longer queued")
	// ErrJobRunLeftQueue means another scheduler claimed the attempt.
	ErrJobRunLeftQueue = errors.New("job attempt no longer queued")
	// ErrRunFull means the event would exceed the run's combined content limit.
	// The atomic append rejected it without changing the run.
	ErrRunFull = errors.New("run content limit exceeded")
	// ErrJobRunMoved means an attempt's state changed before a conditional
	// update. The newer state is preserved.
	ErrJobRunMoved = errors.New("job attempt state changed concurrently")
	// ErrRunMoved means the run's state or step entry no longer matches the
	// caller's expected value. The rejected write preserves the current run.
	ErrRunMoved = errors.New("run changed concurrently")
	// ErrJobRunTaken means the job's attempt already exists for this step entry
	// and attempt number. The duplicate batch is not inserted.
	ErrJobRunTaken = errors.New("job attempt already exists")
	// ErrHandoverTaken means another round already created this handover's run.
	ErrHandoverTaken = errors.New("handover run already exists")
	// ErrRunEnded means the run is already terminal. Its state and result are
	// preserved, and the rejected ending adds no history entry.
	ErrRunEnded = errors.New("run already ended")
)
