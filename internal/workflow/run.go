package workflow

import (
	"slices"
	"time"
)

// Run is one execution of a workflow for an element.
type Run struct {
	ID     string
	Spec   RunSpec
	Status RunStatus
	// Pipeline is a read-only inspection summary of captured steps and recorded visits.
	Pipeline []RunStep
}

// RunStep identifies a captured step and the number of recorded entries.
type RunStep struct {
	Name    string
	Visits  int
	Entries []int
}

// StepStart records one step visit together with its initial job attempts.
// The engine supplies attempts for entry ExpectedEntry+1, beginning with
// Prepare when present. A step without any jobs has no attempts.
type StepStart[J any] struct {
	RunID         string
	ExpectedEntry int
	Step          string
	At            time.Time
	// Passes replaces traversal counts; nil preserves the current counts.
	Passes []Pass
	// Followed replaces cross-workflow traversal counts when the source continues.
	// Nil preserves the current counts.
	Followed []FollowedTransition
	JobRuns  []JobRun[J]
}

// RunRequest asks the engine to create a run for an element.
type RunRequest struct {
	// Admission makes retries return the same run without appending inputs twice.
	Admission  *Admission
	WorkflowID string
	// StartStep defaults to the workflow's first step when empty.
	StartStep string
	Element   Element
	Events    []Event
	// Priority defaults to the workflow's priority when nil. Zero is explicit.
	Priority *int
}

// Admission identifies a delivery and fingerprints its parameters and payload.
// The caller excludes credentials and delivery-specific timestamps from the digest.
type Admission struct {
	Key         string
	Fingerprint string
}

// RunAdmission contains a validated run and the engine's aggregation decision.
// A store commits the selected run, its events, and admission identity together.
type RunAdmission[J any] struct {
	Run        Run
	Definition Spec[J]
	Identity   *Admission
	Aggregate  bool
	MaxContent int
}

// RunSpec records a run's parameters, including its resolved priority.
type RunSpec struct {
	WorkflowID string
	// WorkflowRevision identifies the definition captured when this run was created.
	WorkflowRevision int64
	// DefinitionsVersion numbers the published definitions version that
	// contained the captured definition. Zero when unknown.
	DefinitionsVersion int64
	// StartStep defaults to the workflow's first step when empty.
	StartStep string
	Element   Element
	// Events preserves admitted inputs, oldest first. Once the run starts,
	// every step and retry receives this same sequence.
	// Its position determines each input's one-based directory number.
	Events []Event
	// Priority determines queue order.
	Priority int
	// Handover identifies the source transition for deduplication. It is nil
	// for directly requested runs.
	Handover *Handover
	// Trial is set for a run of a draft.
	Trial *Trial
	// Arms are the arms the definition was captured in, by experiment.
	Arms map[string]string
}

// Subject is the element the jobs are told they work on. A trial's own element
// only keeps what they write.
func (s RunSpec) Subject() Element {
	if s.Trial != nil {
		return s.Trial.Element
	}
	return s.Element
}

// Handover identifies the step entry that started a run in another workflow.
// Concurrent scheduling rounds derive the same key, allowing the store to
// create exactly one destination run. RunID also links back to the source run.
type Handover struct {
	RunID     string
	Step      string
	StepEntry int
}

// RunStatus records execution progress and timing.
type RunStatus struct {
	State RunState
	// Step identifies the starting step while queued, then the current step.
	// StepSince records when the run entered that step; budgets use RunTiming.
	Step      string
	StepSince time.Time
	// StepEntry counts step entries from one, including repeated visits to the
	// same step. Attempts carry this number to distinguish loop iterations and
	// let the store deduplicate concurrent attempts to initialize a step.
	StepEntry int
	Result    Result
	// CreationTime records creation. StartTime and EndTime remain zero until
	// the run starts and ends, respectively.
	CreationTime time.Time
	StartTime    time.Time
	EndTime      time.Time
	// Followed records cross-workflow transitions, oldest first, to enforce
	// loop limits across handovers. User-facing history is read separately
	// through ListRunHistory.
	Followed []FollowedTransition
	// Passes counts transitions within this run for loop-limit checks. Counts
	// are not inherited by handover runs, which start with fresh local limits.
	Passes []Pass
}

// Pass counts a transition identified by source step and action. The destination
// is not part of its identity: different actions may lead to the same step.
type Pass struct {
	Step   string
	Action string
	// Times counts traversals, including the first.
	Times int
}

// FollowedTransition records a cross-workflow transition's source and element.
type FollowedTransition struct {
	Workflow string
	Step     string
	Action   string
	Element  Element
}

// RunState describes a run's lifecycle state.
type RunState string

const (
	RunQueued    RunState = "queued"
	RunRunning   RunState = "running"
	RunPaused    RunState = "paused"
	RunSucceeded RunState = "succeeded"
	RunFailed    RunState = "failed"
	RunCancelled RunState = "cancelled"
)

// TerminalRunStates returns a new slice of terminal states for persistence guards.
func TerminalRunStates() []RunState {
	return []RunState{RunSucceeded, RunFailed, RunCancelled}
}

// IsTerminal reports whether the run has completed.
func (s RunState) IsTerminal() bool { return slices.Contains(TerminalRunStates(), s) }

// countPasses returns this run's traversal count for a step and action.
func (s RunStatus) countPasses(step, action string) int {
	for _, pass := range s.Passes {
		if pass.Step == step && pass.Action == action {
			return pass.Times
		}
	}
	return 0
}

// takePass returns a copy with the traversal count incremented for step and action.
func takePass(passes []Pass, step, action string) []Pass {
	updated := slices.Clone(passes)
	for index, pass := range updated {
		if pass.Step == step && pass.Action == action {
			updated[index].Times++
			return updated
		}
	}
	return append(updated, Pass{Step: step, Action: action, Times: 1})
}

// countFollowed returns the traversal count across workflow handovers.
func (s RunStatus) countFollowed(workflow, step, action string) int {
	count := 0
	for _, transition := range s.Followed {
		if transition.Workflow == workflow && transition.Step == step && transition.Action == action {
			count++
		}
	}
	return count
}
