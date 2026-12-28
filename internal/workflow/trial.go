package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"maps"
	"slices"
)

// TrialElementType is the type of the elements trials run on. No other run may
// use it.
const TrialElementType = "trial"

// Trial describes a run of a definition that is not published. Its run has an
// element of its own, TrialElementType/<run ID>, so what its jobs keep for
// their element reaches no other run. The engine does not interpret it.
type Trial struct {
	Draft         string
	DraftRevision int64
	LaunchedBy    string
	// Element is the one the jobs are told they work on.
	Element Element
	// Declaration captures the draft sections and counters for this element.
	Declaration json.RawMessage `json:",omitempty"`
	// Step and Job are what the trial is limited to, empty for a whole workflow.
	Step string `json:",omitempty"`
	Job  string `json:",omitempty"`
	// CopyContext starts the trial with the memory and files of Element.
	CopyContext bool `json:",omitempty"`
	// Replay gives the trial the inputs of a past run.
	Replay *Replay `json:",omitempty"`
	// OwnRoles is set when the jobs hold the roles the draft declares, instead
	// of those of the published workflow.
	OwnRoles bool `json:",omitempty"`
}

// Replay names the visit to a step of a past run whose inputs a trial receives.
// A visit of zero stands for the start of the run.
type Replay struct {
	RunID     string
	StepEntry int `json:",omitempty"`
}

// RunKind separates trials from the runs of published workflows.
type RunKind string

const (
	// PublishedRuns, the default of a query, leaves trials out.
	PublishedRuns RunKind = ""
	TrialRuns     RunKind = "trial"
	AllRuns       RunKind = "all"
)

// ForTrial returns what a trial of the workflow id runs: all of it, one step, or
// one job, which keeps its place in its step. It joins no group or other run,
// and starts no other workflow: where a transition would, the trial ends, or
// goes on when the transition continues.
func (s Spec[J]) ForTrial(id, step, job string) (Spec[J], error) {
	s.Triggers, s.ConcurrencyGroup, s.MaxConcurrentRuns, s.MaxConcurrentGroupRuns, s.Aggregate = nil, "", 0, 0, false
	s.Steps = slices.Clone(s.Steps)
	if job != "" {
		s.Steps = slices.DeleteFunc(s.Steps, func(one Step[J]) bool {
			return !slices.ContainsFunc(one.jobs(), func(j Job[J]) bool { return j.Name == job })
		})
	}
	if step != "" {
		s.Steps = slices.DeleteFunc(s.Steps, func(one Step[J]) bool { return one.Name != step })
	}
	switch {
	case len(s.Steps) == 0 && job != "":
		return s, trialFault("job", "a job the step runs", job)
	case len(s.Steps) == 0 && step != "":
		return s, trialFault("step", "a step the workflow declares", step)
	case job != "" && len(s.Steps) > 1:
		return s, trialFault("step", fmt.Sprintf("the step to run, as several run the job %q", job), "")
	}
	if step != "" || job != "" {
		s.Steps[0].Transitions = nil
	}
	if job != "" {
		s.Steps[0] = s.Steps[0].only(job)
	}
	for at, one := range s.Steps {
		s.Steps[at].Transitions = nil
		for _, transition := range one.Transitions {
			if transition.Workflow != "" && transition.Workflow != id {
				if transition.Continue {
					continue
				}
				transition = Transition{On: transition.On, End: true}
			}
			s.Steps[at].Transitions = append(s.Steps[at].Transitions, transition)
		}
	}
	run := make(map[string]bool)
	for name := range s.StepJobs() {
		run[name] = true
	}
	s.Jobs = maps.Clone(s.Jobs)
	maps.DeleteFunc(s.Jobs, func(name string, _ Job[J]) bool { return !run[name] })
	return s, nil
}

// StepJobs yields the jobs the steps run, by name. A job several steps run
// comes once per step.
func (s Spec[J]) StepJobs() iter.Seq2[string, *Job[J]] {
	return func(yield func(string, *Job[J]) bool) {
		for at := range s.Steps {
			step := &s.Steps[at]
			for i := range step.Jobs {
				if !yield(step.Jobs[i].Name, &step.Jobs[i]) {
					return
				}
			}
			for _, job := range []*Job[J]{step.Prepare, step.WrapUpJob} {
				if job != nil && !yield(job.Name, job) {
					return
				}
			}
		}
	}
}

// only keeps one job of the step, which sets the step's action.
func (s Step[J]) only(name string) Step[J] {
	keep := func(job *Job[J]) *Job[J] {
		if job == nil || job.Name != name {
			return nil
		}
		kept := *job
		kept.SetsOutput = true
		return &kept
	}
	s.Prepare, s.WrapUpJob = keep(s.Prepare), keep(s.WrapUpJob)
	jobs := s.Jobs
	s.Jobs = nil
	for i := range jobs {
		if job := keep(&jobs[i]); job != nil {
			s.Jobs = append(s.Jobs, *job)
		}
	}
	return s
}

func trialFault(field, want, got string) error {
	return &Refusal{Faults: []Fault{{Field: field, Want: want, Got: quote(got)}}}
}

// CreateTrial queues a run of a definition, prepared by ForTrial, that need not
// be published.
func (e *Engine[J]) CreateTrial(ctx context.Context, workflowID string, definition Spec[J], events []Event, trial Trial) (Run, error) {
	if len(definition.Steps) == 0 {
		return Run{}, trialFault("workflow", "a workflow with a step", workflowID)
	}
	if err := trial.Element.Check(); err != nil {
		return Run{}, err
	}
	at := e.now()
	id := newID()
	spec := RunSpec{
		WorkflowID: workflowID,
		Element:    Element{Type: TrialElementType, ID: id},
		Events:     datedEvents(events, at),
		Priority:   definition.Priority,
		Trial:      &trial,
	}
	if err := checkRunSpec(spec, definition, false); err != nil {
		return Run{}, err
	}
	run := Run{ID: id, Spec: spec, Status: RunStatus{State: RunQueued, Step: definition.Steps[0].Name, CreationTime: at}}
	if err := e.store.CreateRun(ctx, run, definition); err != nil {
		return Run{}, fmt.Errorf("writing the trial of the workflow %s: %w", workflowID, err)
	}
	e.note(ctx, run.ID, HistoryEntry{At: at, Kind: HistoryRunCreated, Step: run.Status.Step})
	return e.store.GetRun(ctx, run.ID)
}
