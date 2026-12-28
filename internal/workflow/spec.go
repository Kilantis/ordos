package workflow

import (
	"fmt"
	"time"
)

// Spec defines a workflow's scheduling policy, steps, and transitions.
type Spec[J any] struct {
	// Name is an optional display name. The engine does not interpret it:
	// runs, transitions and groups refer to the workflow by its ID.
	Name string `json:",omitempty"`
	// Description says what the workflow does; the engine does not interpret
	// it, nor those of the steps and jobs.
	Description string `json:",omitempty"`
	// Defaults and Prompts preserve declarations; Steps carry resolved jobs.
	Defaults J
	Prompts  map[string]string
	// ConcurrencyGroup prevents runs in the same group from running on the
	// same element concurrently. Empty defaults to the workflow ID, allowing
	// different workflows to run together while serializing each workflow.
	ConcurrencyGroup string
	// MaxConcurrentRuns limits started, unfinished runs of this workflow across
	// all elements. Paused runs count; zero leaves the limit unset.
	MaxConcurrentRuns int
	// MaxConcurrentGroupRuns applies the same limit to the whole concurrency
	// group. Every workflow in the group must declare the same value.
	MaxConcurrentGroupRuns int
	// Aggregate allows matching events to join an existing queued run.
	Aggregate bool
	// Priority advances a run in the queue by this many PriorityInterval units.
	// A zero interval in QueuePolicy leaves creation order.
	Priority int
	// Timeout limits the entire run. Zero adds no workflow-specific limit.
	Timeout Duration
	// Steps defines the default execution order. Without a matching transition,
	// a successful step advances to the next; the last step ends the run.
	Steps []Step[J]
	// Jobs preserves local declarations, including jobs not yet referenced in a draft.
	// Steps carry resolved copies for execution.
	Jobs map[string]Job[J]
	// Triggers declares which named triggers start this workflow. A trigger
	// names no workflow itself; a workflow subscribes to it here, so one
	// trigger can start several workflows.
	Triggers []TriggerSubscription
	// Reopens false keeps a closed element closed when a run of this
	// workflow is created for it; nil reopens it. The engine does not
	// interpret it.
	Reopens *bool `json:",omitempty"`
}

// TriggerSubscription selects a named trigger from an endpoint definition.
type TriggerSubscription struct {
	Endpoint string
	Trigger  string
	// Step optionally overrides the starting step; empty selects the
	// workflow's first step.
	Step string
}

// Step groups concurrent jobs. All must succeed before the run can advance.
type Step[J any] struct {
	Defaults    J
	Name        string
	Description string `json:",omitempty"`
	Jobs        []Job[J]
	// Prepare runs before Jobs. Its failure prevents the remaining jobs.
	Prepare *Job[J]
	// WrapUpJob runs only after Prepare and all Jobs succeed.
	// It consumes a slot and follows ordos retry policy like any other job.
	// If it fails, the step fails.
	WrapUpJob *Job[J]
	// Timeout limits the entire step. Zero adds no step-specific limit.
	Timeout     Duration
	Transitions []Transition
}

// Job defines scheduling policy for a step's job. Spec is opaque to the engine
// and is interpreted by the runtime.
type Job[J any] struct {
	Name        string
	Description string `json:",omitempty"`
	Timeout     Duration
	// SetsOutput captures the result producer. The definition API derives it
	// from after or the sole ordinary job; persisted runs keep their selection.
	// Without an output job, success follows normal step order.
	SetsOutput bool
	Spec       J
}

// Transition overrides the next step after a successful step.
type Transition struct {
	// On names the nonempty action that selects this transition after success.
	// Each action may have at most one transition per step.
	On       string
	Workflow string
	Step     string
	// End finishes this run successfully without entering another step or run.
	End bool
	// Continue keeps this run progressing to its next step after starting
	// another workflow. False ends this run successfully at the transition.
	// It applies only to transitions into another workflow.
	Continue bool
	// Emits names the event passed to another workflow. This maps a job's
	// action to an event without requiring jobs to know event names. Empty
	// defaults to the action.
	// It is invalid for a transition within this workflow, which starts no run.
	Emits string
	// LoopLimit permits this many repetitions after the first traversal.
	// Zero allows one traversal, so a cycle with default limits runs once.
	LoopLimit int
}

// Event carries a trigger's name and payload. The engine does not interpret
// the payload.
type Event struct {
	Name   string
	At     time.Time
	Source EventSource
	// Content contains the bounded inline payload. Larger payloads are stored
	// as input objects referenced by Key.
	Content string
	// Key references an immutable input collection prepared before admission.
	// The engine does not interpret its storage address.
	Key string
}

// EventSource identifies where an input came from, independently of its name.
type EventSource struct {
	Kind       string
	ID         string
	Path       string
	WorkflowID string
	RunID      string
	Step       string
	StepEntry  int
	// Endpoint and Trigger name the trigger definition and trigger that
	// admitted a hook or entries event.
	Endpoint string `json:",omitempty"`
	Trigger  string `json:",omitempty"`
}

// RetryPolicy limits attempts and configures capped exponential backoff.
type RetryPolicy struct {
	// Attempts includes the initial attempt and must be at least one.
	// One disables retries.
	Attempts int `json:"attempts" minimum:"1"`
	// Delay precedes the second attempt; each later delay doubles.
	// MaximumDelay caps that delay. Nil uses defaultMaximumDelay, whereas an
	// explicit zero disables waiting. A pointer preserves this distinction.
	Delay        Duration  `json:"delay"`
	MaximumDelay *Duration `json:"maximumDelay,omitempty"`
}

// defaultMaximumDelay is the default retry cap, chosen as application policy.
// A longer initial Delay requires an explicit maximum instead of being truncated.
const defaultMaximumDelay = 5 * time.Minute

// Wait returns the delay before the given attempt. The first attempt never waits.
func (p RetryPolicy) Wait(attempt int) time.Duration {
	if attempt < 2 {
		return 0
	}
	maxDelay := time.Duration(defaultMaximumDelay)
	if p.MaximumDelay != nil {
		maxDelay = p.MaximumDelay.AsDuration()
	}
	wait := p.Delay.AsDuration()
	if wait <= 0 || maxDelay <= 0 {
		// An explicit zero maximum disables backoff.
		return 0
	}
	for range attempt - 2 {
		if wait >= maxDelay || wait > maxDelay-wait {
			return maxDelay
		}
		wait *= 2
	}
	if wait > maxDelay {
		return maxDelay
	}
	return wait
}

// Limits sets project-wide execution timeouts. Zero leaves a limit unset.
type Limits struct {
	// Creating and Starting limit their respective job states. If unset, a job
	// may wait indefinitely for a dependency such as an image registry.
	Creating Duration `json:"creating"`
	Starting Duration `json:"starting"`
	// Job is the default execution timeout; MaxJobDuration is the maximum allowed.
	// Workflow validation rejects job timeouts above MaxJobDuration before execution.
	Job            Duration `json:"job"`
	MaxJobDuration Duration `json:"maxJobDuration"`
	// Run caps total run duration, including workflows with a longer timeout.
	Run Duration `json:"run"`
}

// JobTimeout selects the requested execution timeout, then Job, then MaxJobDuration.
// MaxJobDuration caps the result. Zero means no execution timeout; creation and startup
// have separate limits and do not consume this duration.
func (l Limits) JobTimeout(requested Duration) time.Duration {
	timeout := requested
	if timeout <= 0 {
		timeout = l.Job
	}
	if timeout <= 0 {
		timeout = l.MaxJobDuration
	}
	if timeout <= 0 {
		return 0
	}
	if l.MaxJobDuration > 0 && timeout > l.MaxJobDuration {
		timeout = l.MaxJobDuration
	}
	return timeout.AsDuration()
}

// Element identifies the external resource a run processes. Both components
// exclude separators because they form part of the concurrency key.
type Element struct {
	Type string
	ID   string
}

// Duration is a length of time, written as `20m` or `4h`.
type Duration time.Duration

// String formats a duration with units so validation errors show 5m0s rather
// than an opaque nanosecond count.
func (d Duration) String() string { return time.Duration(d).String() }

// AsDuration converts to time.Duration.
func (d Duration) AsDuration() time.Duration { return time.Duration(d) }

// UnmarshalText parses nonnegative Go durations, such as 1h30m. Implementing
// encoding.TextUnmarshaler lets configuration readers use this type directly.
func (d *Duration) UnmarshalText(text []byte) error {
	length, err := time.ParseDuration(string(text))
	if err != nil {
		// Report the supported syntax without exposing parser internals.
		return fmt.Errorf("want a duration such as 20m or 4h, got %q", text)
	}
	if length < 0 {
		return fmt.Errorf("want a duration that is not negative, got %q", text)
	}
	*d = Duration(length)
	return nil
}

// MarshalText formats the duration in canonical Go duration syntax.
func (d Duration) MarshalText() ([]byte, error) { return []byte(d.String()), nil }

// Workflow combines an identifier, definition, and operational status.
type Workflow[J any] struct {
	ID       string
	Revision int64
	Spec     Spec[J]
	Status   WorkflowStatus
	// Reserved marks a definition the server publishes for itself. Operator
	// drafts neither carry nor replace it, and only reserved runs may use the
	// engine's reserved capacity.
	Reserved bool
	// DefinitionsVersion numbers the published definitions version that
	// contains this revision. Zero when unknown, including reserved workflows.
	DefinitionsVersion int64
}

// WorkflowStatus contains mutable scheduling status, separate from the definition.
type WorkflowStatus struct {
	// Paused prevents runs from starting or advancing.
	Paused bool
}

// step finds a step by name.
func (s Spec[J]) step(name string) (Step[J], bool) {
	for _, step := range s.Steps {
		if step.Name == name {
			return step, true
		}
	}
	return Step[J]{}, false
}

// stepAfter returns the next step in declaration order, if one exists.
func (s Spec[J]) stepAfter(name string) (Step[J], bool) {
	for index, step := range s.Steps {
		if step.Name != name {
			continue
		}
		if index+1 < len(s.Steps) {
			return s.Steps[index+1], true
		}
		return Step[J]{}, false
	}
	return Step[J]{}, false
}

// Group returns the configured concurrency group or defaults to the workflow ID.
// Stores combine this group with an element to enforce run exclusion.
func (s Spec[J]) Group(id string) string {
	if s.ConcurrencyGroup != "" {
		return s.ConcurrencyGroup
	}
	return id
}

// jobs returns every declared job, including preparation and wrap-up.
func (s Step[J]) jobs() []Job[J] {
	jobs := make([]Job[J], 0, len(s.Jobs)+2)
	jobs = append(jobs, s.Jobs...)
	if s.Prepare != nil {
		jobs = append(jobs, *s.Prepare)
	}
	if s.WrapUpJob != nil {
		jobs = append(jobs, *s.WrapUpJob)
	}
	return jobs
}
