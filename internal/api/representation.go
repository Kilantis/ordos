package api

import (
	"cmp"
	"slices"
	"time"

	"code.kilantis.com/ordos/internal/reporting"
	"code.kilantis.com/ordos/internal/workflow"
)

// Explicit response types decouple the public contract from internal structures.
// Each copied field is a deliberate API choice, so internal additions or renames
// do not automatically change client-visible data.

// Run describes one execution of a workflow for an element.
type Run struct {
	Pipeline    []RunStep               `json:"pipeline,omitempty" doc:"Captured workflow steps in declaration order, with recorded visit counts."`
	Transitions []RunTransitionCount    `json:"transitions,omitempty" doc:"Recorded within-run transition traversal counts."`
	Usage       *reporting.UsageSummary `json:"usage,omitempty"`
	ID          string                  `json:"id" doc:"Unique run ID, independent of workflow contents."`
	Workflow    RunWorkflow             `json:"workflow" doc:"The workflow this run executes, and on a single-run read what it has executed so far."`
	Element     Element                 `json:"element" doc:"Target element shown to the jobs. For a trial, see trial.element for the separate element that stores changes."`
	State       string                  `json:"state" enum:"queued,running,paused,succeeded,failed,cancelled" doc:"Current run state."`
	Step        string                  `json:"step,omitempty" doc:"Current or selected starting step."`
	// StepEntry distinguishes repeated visits to the same step.
	StepEntry int `json:"stepEntry,omitempty" doc:"Current step-entry identifier, used to match attempts and history to this visit. Numeric differences between entries have no meaning. Omitted before any step is entered."`
	Priority  int `json:"priority" doc:"Queue priority. Each point advances effective arrival by the project's priorityInterval. Priority has no effect when that interval is zero."`

	Events []Event `json:"events,omitempty" doc:"Admitted input events in order. Fixed once the run starts and shared by all its steps and attempts."`
	Result *Result `json:"result,omitempty" doc:"Run result, omitted when no result is recorded."`

	DefinitionsVersion int64 `json:"definitionsVersion,omitempty" doc:"Published definitions version that contained the run's workflow when the run was created. Omitted for trials and the server's own runs."`

	CreatedAt time.Time `json:"createdAt" doc:"Run creation time."`
	StartedAt time.Time `json:"startedAt,omitzero" doc:"Admission time, omitted before the run starts."`
	EndedAt   time.Time `json:"endedAt,omitzero" doc:"Completion time, omitted for unfinished runs."`
	StepSince time.Time `json:"stepSince,omitzero" doc:"Current step entry time. Timeouts use the step's active time budget."`

	Arms map[string]string `json:"arms,omitempty" doc:"Selected arm for each experiment that supplied variables to the run."`

	Trial *RunTrial `json:"trial,omitempty" doc:"What the trial runs. Omitted for the run of a published workflow."`

	CameFrom []Transition `json:"cameFrom,omitempty" doc:"Prior cross-workflow transitions, oldest first. Omitted for directly requested runs."`
}

// RunWorkflow names the workflow a run executes. Steps carry execution-produced
// data only: reading one run fills them with the step entries that actually
// happened, in the order they happened. Step configuration is a separate, static
// resource (GET /runs/{run}/workflow), and listing runs leaves Steps empty.
type RunWorkflow struct {
	ID       string            `json:"id" doc:"Workflow ID."`
	Revision int64             `json:"revision" doc:"Published workflow revision, or zero for a trial."`
	Steps    []RunWorkflowStep `json:"steps,omitempty" doc:"Step entries in true chronological order, repeated visits included. Empty in run listings."`
}

// RunWorkflowStep is one visit to a step, with the jobs that ran during it.
type RunWorkflowStep struct {
	Name      string           `json:"name" doc:"Step name."`
	StepEntry int              `json:"stepEntry" doc:"Step-entry identifier for this visit. Numeric differences between entries have no meaning."`
	Jobs      []RunWorkflowJob `json:"jobs,omitempty" doc:"Jobs run during this visit, in execution order. Omitted for a visit that ran none."`
}

// RunWorkflowJob summarizes one job of one step entry: its current status and
// the executions behind it. Instructions, usage detail and output are not here;
// the job execution routes under /runs/{run}/jobs serve those.
type RunWorkflowJob struct {
	Name     string   `json:"name" doc:"The job's name in its step."`
	State    string   `json:"state" enum:"queued,creating,starting,running,interrupting,interrupted,succeeded,failed,cancelled" doc:"State of the job's latest attempt."`
	Attempts []string `json:"attempts" doc:"Job execution IDs in attempt order, oldest first."`
}

// RunStep summarizes a captured workflow step without loading its attempts.
type RunStep struct {
	Name    string `json:"name"`
	State   string `json:"state" enum:"not reached,visited,queued,running,paused,succeeded,failed,cancelled"`
	Visits  int    `json:"visits"`
	Entries []int  `json:"entries,omitempty" doc:"Recorded step-entry identifiers, including visits without jobs."`
}

type RunTransitionCount struct {
	Step   string `json:"step"`
	Action string `json:"action"`
	Count  int    `json:"count"`
}

// Element identifies the target of a run by type and ID.
type Element struct {
	Type string `json:"type" doc:"Element type, such as issue or repository."`
	ID   string `json:"id" doc:"Element ID within its type."`
}

// Event is what started the run, with its inline content.
type Event struct {
	Name    string      `json:"name" doc:"Event name used for aggregation."`
	Content string      `json:"content,omitempty" doc:"Inline event content, limited to 64 KiB. The run's input lists the event's files."`
	Number  int         `json:"number" doc:"The event's ID in the run's input."`
	At      time.Time   `json:"at"`
	Source  EventSource `json:"source"`
}

type EventSource struct {
	Kind      string `json:"kind"`
	ID        string `json:"id,omitempty"`
	Path      string `json:"path,omitempty"`
	Workflow  string `json:"workflow,omitempty"`
	Run       string `json:"run,omitempty"`
	Step      string `json:"step,omitempty"`
	StepEntry int    `json:"stepEntry,omitempty"`
	Endpoint  string `json:"endpoint,omitempty" doc:"For a hook or entries event: the trigger definition."`
	Trigger   string `json:"trigger,omitempty" doc:"For a hook or entries event: the trigger's name."`
}

// Transition records a prior cross-workflow transition.
type Transition struct {
	Workflow string  `json:"workflow" doc:"Source workflow ID."`
	Step     string  `json:"step" doc:"Source step."`
	Action   string  `json:"action" doc:"Successful step action that selected this transition."`
	Element  Element `json:"element" doc:"Source element."`
}

// Result describes the output or failure of a run or attempt.
type Result struct {
	Action   string `json:"action,omitempty" doc:"Reported step action, if any."`
	Output   string `json:"output,omitempty" doc:"Inline result content."`
	Failure  string `json:"failure,omitempty" enum:"configuration,create,start,exited,worker,timeout,worker-lost,runtime-lost" doc:"Failure category: configuration is a rejected job declaration; exited is a script failure; worker is a worker execution or reporting failure. Other categories identify runtime lifecycle failures."`
	ExitCode int    `json:"exitCode,omitempty" doc:"Exit status when available: the script's code for an exited failure, or the worker container's code for a worker failure."`
	Detail   string `json:"detail,omitempty" doc:"Diagnostic explanation; engine decisions do not depend on this text."`
}

// Attempt identifies one job attempt by step, entry and number. Different steps
// can share a job name, and repeated step entries restart attempt numbering.
type Attempt struct {
	Usage     *reporting.UsageSummary `json:"usage,omitempty"`
	ID        string                  `json:"id" doc:"Unique attempt ID."`
	Step      string                  `json:"step" doc:"The step the job belongs to."`
	StepEntry int                     `json:"stepEntry" doc:"Step-entry identifier for this attempt. Re-entering a step uses a new entry and restarts attempt numbering. Numeric differences between entries have no meaning."`
	Job       string                  `json:"job" doc:"The job's name in its step."`
	Number    int                     `json:"number" doc:"Attempt number starting at one within this step entry."`
	State     string                  `json:"state" enum:"queued,creating,starting,running,interrupting,interrupted,succeeded,failed,cancelled" doc:"Current attempt state. Interrupted work is restarted in a new attempt on resume."`

	Slot           int       `json:"slot,omitempty" doc:"Current or previous capacity slot, omitted if none was allocated."`
	StateSince     time.Time `json:"stateSince,omitzero" doc:"Time the current state was entered, used for state timeouts."`
	StartNotBefore time.Time `json:"startNotBefore,omitzero" doc:"Earliest scheduling time after a retry delay."`
	StartedAt      time.Time `json:"startedAt,omitzero" doc:"When it started."`
	EndedAt        time.Time `json:"endedAt,omitzero" doc:"When it ended."`

	Result *Result `json:"result,omitempty" doc:"Recorded attempt result, omitted when empty."`
}

// EventEntry records an engine event rather than current state. Attempt links
// events such as job-run-ended to a specific attempt ID; the detail alone may
// contain only its final state and cannot distinguish multiple jobs in a step.
type EventEntry struct {
	At   time.Time `json:"at" doc:"Event time."`
	Kind string    `json:"kind" enum:"run-created,run-started,step-entered,step-stopped,transition-followed,job-run-created,job-run-started,job-run-ended,job-run-retried,timeout-hit,run-paused,run-resumed,run-cancelled,run-ended" doc:"Engine event category."`
	Step string    `json:"step,omitempty" doc:"Related step, omitted for events without a step."`
	// StepEntry identifies the visit to the step associated with this event.
	StepEntry int `json:"stepEntry,omitempty" doc:"Step-entry identifier for this event, distinguishing repeated visits. Numeric differences between entries have no meaning. Omitted before first entry or when stopping a step while the run is elsewhere."`
	// Attempt matches the ID in the run's paginated job-execution list.
	Attempt string `json:"attempt,omitempty" doc:"Related job execution ID, matching the run's paginated jobs list. Omitted for events without an attempt."`
	Detail  string `json:"detail,omitempty" doc:"Diagnostic context such as final attempt state, job name, transition or timeout. Engine behavior does not depend on this text."`
}

// showRun omits attempts, which the detailed view loads separately. Run listings
// therefore do not fetch every attempt for every listed run.
func showRun(run workflow.Run) Run {
	shown := Run{
		ID:                 run.ID,
		Workflow:           RunWorkflow{ID: run.Spec.WorkflowID, Revision: run.Spec.WorkflowRevision},
		DefinitionsVersion: run.Spec.DefinitionsVersion,
		Element:            showElement(run.Spec.Subject()),
		Trial:              showTrial(run.Spec),
		Arms:               run.Spec.Arms,
		State:              string(run.Status.State),
		Result:             showResult(run.Status.Result),
		Step:               run.Status.Step,
		StepEntry:          run.Status.StepEntry,
		Priority:           run.Spec.Priority,
		CreatedAt:          run.Status.CreationTime,
		StartedAt:          run.Status.StartTime,
		EndedAt:            run.Status.EndTime,
		StepSince:          run.Status.StepSince,
	}

	for _, step := range run.Pipeline {
		state := "not reached"
		if step.Visits > 0 {
			state = "visited"
		}
		if run.Status.Step == step.Name && run.Status.StepEntry > 0 {
			state = string(run.Status.State)
		}
		shown.Pipeline = append(shown.Pipeline, RunStep{Name: step.Name, State: state, Visits: step.Visits, Entries: step.Entries})
	}
	for _, pass := range run.Status.Passes {
		shown.Transitions = append(shown.Transitions, RunTransitionCount{Step: pass.Step, Action: pass.Action, Count: pass.Times})
	}
	for index, event := range run.Spec.Events {
		shown.Events = append(shown.Events, Event{Name: event.Name, Content: event.Content, Number: index + 1, At: event.At,
			Source: EventSource{Kind: event.Source.Kind, ID: event.Source.ID, Path: event.Source.Path, Workflow: event.Source.WorkflowID, Run: event.Source.RunID, Step: event.Source.Step, StepEntry: event.Source.StepEntry, Endpoint: event.Source.Endpoint, Trigger: event.Source.Trigger}})
	}
	for _, transition := range run.Status.Followed {
		shown.CameFrom = append(shown.CameFrom, Transition{
			Workflow: transition.Workflow,
			Step:     transition.Step,
			Action:   transition.Action,
			Element:  showElement(transition.Element),
		})
	}
	return shown
}

// showElement converts the target identity to its public representation.
func showElement(element workflow.Element) Element {
	return Element{Type: element.Type, ID: element.ID}
}

// showResult omits zero results instead of displaying an empty object that
// clients could mistake for completed success.
func showResult(result workflow.Result) *Result {
	if result == (workflow.Result{}) {
		return nil
	}
	return &Result{
		Action:   result.Action,
		Output:   result.OutputContent,
		Failure:  string(result.Failure.Kind),
		ExitCode: result.Failure.ExitCode,
		Detail:   result.Detail,
	}
}

// showEventEntry converts an engine event to its public representation.
func showEventEntry(entry workflow.HistoryEntry) EventEntry {
	return EventEntry{
		At:        entry.At,
		Kind:      string(entry.Kind),
		Step:      entry.Step,
		StepEntry: entry.StepEntry,
		Attempt:   entry.JobRunID,
		Detail:    entry.Detail,
	}
}

// showAttempt converts an attempt to its public representation.
func showAttempt(attempt JobRun) Attempt {
	return Attempt{
		ID:             attempt.ID,
		Step:           attempt.StepName,
		StepEntry:      attempt.StepEntry,
		Job:            attempt.JobName,
		Number:         attempt.Number,
		State:          string(attempt.Status.State),
		Slot:           attempt.Status.Slot,
		StateSince:     attempt.Status.StateSince,
		StartNotBefore: attempt.Status.StartNotBefore,
		StartedAt:      attempt.Status.StartedAt,
		EndedAt:        attempt.Status.EndedAt,
		Result:         showResult(attempt.Status.Result),
	}
}

// showRunWorkflowSteps builds the run's execution summary: every step entry the
// run recorded, ordered by entry number, which the engine allocates in
// increasing order, so the result follows execution rather than declaration.
// Entries without jobs are kept; a visit that ran nothing still happened.
func showRunWorkflowSteps(run workflow.Run, jobRuns []JobRun) []RunWorkflowStep {
	steps := make([]RunWorkflowStep, 0, len(run.Pipeline))
	for _, step := range run.Pipeline {
		for _, entry := range step.Entries {
			steps = append(steps, RunWorkflowStep{Name: step.Name, StepEntry: entry})
		}
	}
	slices.SortStableFunc(steps, func(a, b RunWorkflowStep) int { return cmp.Compare(a.StepEntry, b.StepEntry) })

	indexByEntry := make(map[int]int, len(steps))
	for i, step := range steps {
		indexByEntry[step.StepEntry] = i
	}
	// Job runs arrive in creation order, so appending preserves both the order
	// of jobs within a visit and the order of a job's own attempts.
	for _, jobRun := range jobRuns {
		index, known := indexByEntry[jobRun.StepEntry]
		if !known {
			continue
		}
		jobs := steps[index].Jobs
		position := slices.IndexFunc(jobs, func(job RunWorkflowJob) bool { return job.Name == jobRun.JobName })
		if position < 0 {
			jobs = append(jobs, RunWorkflowJob{Name: jobRun.JobName})
			position = len(jobs) - 1
		}
		jobs[position].State = string(jobRun.Status.State)
		jobs[position].Attempts = append(jobs[position].Attempts, jobRun.ID)
		steps[index].Jobs = jobs
	}
	if len(steps) == 0 {
		return nil
	}
	return steps
}
