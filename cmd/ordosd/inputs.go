package main

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/outputs"
	"code.kilantis.com/ordos/internal/workflow"
)

// inputItem is an input with the namespace of its files, empty when it has none.
type inputItem struct {
	api.Input
	namespace string
}

func filesOf(items []inputItem, id string) (string, error) {
	at := slices.IndexFunc(items, func(item inputItem) bool { return item.ID == id })
	if at < 0 || items[at].namespace == "" {
		return "", objects.ErrNotFound
	}
	return items[at].namespace, nil
}

// eventInputs returns the events that started a run, each named by its place.
// An event another run's step sent comes with what that step produced.
func (s *server) eventInputs(ctx context.Context, events []workflow.Event) ([]inputItem, error) {
	var items []inputItem
	for i, event := range events {
		source := event.Source
		items = append(items, inputItem{namespace: event.Key, Input: api.Input{ID: strconv.Itoa(i + 1), Name: event.Name, At: event.At, Data: api.InlineData(event.Content),
			Origin: api.Origin{EventSource: api.EventSource{Kind: source.Kind, ID: source.ID, Path: source.Path, Workflow: source.WorkflowID, Run: source.RunID,
				Step: source.Step, StepEntry: source.StepEntry, Endpoint: source.Endpoint, Trigger: source.Trigger}}}})
		if source.RunID == "" || source.StepEntry == 0 {
			continue
		}
		// The event already carries the action that followed the step.
		sent, err := s.produced(ctx, source.RunID, false, func(at jobPlace) bool { return at.entry == source.StepEntry })
		if err != nil && !errors.Is(err, workflow.ErrNoRun) {
			return nil, err
		}
		items = append(items, sent...)
	}
	return items, nil
}

// runInputs returns the events of a run, then what a trial replays.
func (s *server) runInputs(ctx context.Context, run workflow.Run) ([]inputItem, error) {
	items, err := s.eventInputs(ctx, run.Spec.Events)
	if err != nil {
		return nil, err
	}
	replayed, err := s.replayed(ctx, run)
	return append(items, replayed...), err
}

// jobInputs returns the inputs of an attempt: those of the run, then what the
// jobs before it produced. A retry reads the same inputs.
func (s *server) jobInputs(ctx context.Context, attempt workflow.JobRun[definitions.Job]) ([]inputItem, error) {
	definition, err := s.engine.GetRunWorkflow(ctx, attempt.Spec.RunID)
	if err != nil {
		return nil, err
	}
	return s.inputsForJob(ctx, attempt, definition.Spec)
}

func (s *server) inputsForJob(ctx context.Context, attempt workflow.JobRun[definitions.Job], spec workflow.Spec[definitions.Job]) ([]inputItem, error) {
	items, err := s.eventInputs(ctx, attempt.Spec.Events)
	if err != nil {
		return nil, err
	}
	if attempt.Spec.Element.Type == workflow.TrialElementType {
		run, err := s.engine.GetRun(ctx, attempt.Spec.RunID)
		if err != nil {
			return nil, err
		}
		replayed, err := s.replayed(ctx, run)
		if err != nil {
			return nil, err
		}
		items = append(items, replayed...)
	}
	mine, _ := placeOf(spec, attempt)
	earlier, err := s.producedIn(ctx, attempt.Spec.RunID, spec, true, func(at jobPlace) bool {
		return at.entry < mine.entry || at.entry == mine.entry && at.phase < mine.phase
	})
	return append(items, earlier...), err
}

// jobPlace orders the jobs of a run: by visit to a step, then by phase of the
// step, then as declared.
type jobPlace struct{ entry, phase, order int }

func (p jobPlace) compare(other jobPlace) int {
	return cmp.Or(cmp.Compare(p.entry, other.entry), cmp.Compare(p.phase, other.phase), cmp.Compare(p.order, other.order))
}

// placeOf also reports whether the job sets its step's action.
func placeOf(spec workflow.Spec[definitions.Job], attempt workflow.JobRun[definitions.Job]) (place jobPlace, setsAction bool) {
	place.entry = attempt.Spec.StepEntry
	at := slices.IndexFunc(spec.Steps, func(step workflow.Step[definitions.Job]) bool { return step.Name == attempt.Spec.StepName })
	if at < 0 {
		return place, false
	}
	step := spec.Steps[at]
	switch place.phase = phaseOf(step, attempt.Spec.JobName); place.phase {
	case 0:
		return place, step.Prepare.SetsOutput
	case 2:
		return place, step.WrapUpJob.SetsOutput
	}
	for i, job := range step.Jobs {
		if job.Name == attempt.Spec.JobName {
			place.order = i
			return place, job.SetsOutput
		}
	}
	return place, false
}

// phaseOf is 0 for the job before the others of its step, 2 for the one after
// them, and 1 for the others.
func phaseOf(step workflow.Step[definitions.Job], job string) int {
	switch {
	case step.Prepare != nil && step.Prepare.Name == job:
		return 0
	case step.WrapUpJob != nil && step.WrapUpJob.Name == job:
		return 2
	}
	return 1
}

// produced returns what the selected jobs of a run added, for those that
// succeeded, with the actions they set when asked.
func (s *server) produced(ctx context.Context, runID string, actions bool, selected func(jobPlace) bool) ([]inputItem, error) {
	definition, err := s.engine.GetRunWorkflow(ctx, runID)
	if err != nil {
		return nil, err
	}
	return s.producedIn(ctx, runID, definition.Spec, actions, selected)
}

func (s *server) producedIn(ctx context.Context, runID string, spec workflow.Spec[definitions.Job], actions bool, selected func(jobPlace) bool) ([]inputItem, error) {
	attempts, err := s.attempts(ctx, workflow.JobRunQuery{RunID: runID, States: []workflow.JobRunState{workflow.JobRunSucceeded}})
	if err != nil {
		return nil, err
	}
	added, err := s.outputs.List(ctx, runID)
	if err != nil {
		return nil, err
	}
	byJob := map[string][]outputs.Item{}
	for _, item := range added {
		if item.Outcome == activity.Retained {
			byJob[item.JobRunID] = append(byJob[item.JobRunID], item)
		}
	}
	type producer struct {
		workflow.JobRun[definitions.Job]
		place      jobPlace
		setsAction bool
	}
	var producers []producer
	for _, attempt := range attempts {
		if place, setsAction := placeOf(spec, attempt); selected(place) {
			producers = append(producers, producer{attempt, place, setsAction})
		}
	}
	slices.SortStableFunc(producers, func(a, b producer) int { return a.place.compare(b.place) })
	var items []inputItem
	for _, job := range producers {
		for _, item := range byJob[job.ID] {
			items = append(items, producedItem(job.JobRun, item))
		}
		if result := job.Status.Result; actions && job.setsAction && result.Action != "" {
			items = append(items, inputItem{Input: api.Input{ID: job.ID, Name: result.Action, At: job.Status.EndedAt, Data: api.InlineData(result.OutputContent), Origin: originOf(job.JobRun, api.FromAction)}})
		}
	}
	return items, nil
}

func producedItem(attempt workflow.JobRun[definitions.Job], item outputs.Item) inputItem {
	return inputItem{namespace: outputs.Namespace(item.JobRunID, item.ID),
		Input: api.Input{ID: item.ID, Name: item.Name, At: item.At, Data: api.JSONValue(item.Data), Origin: originOf(attempt, api.FromOutput), Removed: item.Removed}}
}

func originOf(attempt workflow.JobRun[definitions.Job], kind string) api.Origin {
	return api.Origin{Job: attempt.Spec.JobName, JobRun: attempt.ID,
		EventSource: api.EventSource{Kind: kind, Workflow: attempt.Spec.WorkflowID, Run: attempt.Spec.RunID, Step: attempt.Spec.StepName, StepEntry: attempt.Spec.StepEntry}}
}

// attempts returns every attempt a query selects.
func (s *server) attempts(ctx context.Context, query workflow.JobRunQuery) ([]workflow.JobRun[definitions.Job], error) {
	var all []workflow.JobRun[definitions.Job]
	query.Limit = maxPage
	for {
		page, err := s.engine.ListJobRuns(ctx, query)
		if err != nil {
			return nil, err
		}
		all = append(all, page.Items...)
		if page.Next == "" {
			return all, nil
		}
		query.Cursor = page.Next
	}
}

// withFiles lists the files of each item.
func (s *server) withFiles(ctx context.Context, items []inputItem) ([]api.Input, error) {
	shown := make([]api.Input, 0, len(items))
	for _, item := range items {
		item.Files = []objects.Object{}
		if item.namespace != "" {
			var err error
			if item.Files, err = s.listFiles(ctx, item.namespace, ""); err != nil {
				return nil, err
			}
		}
		shown = append(shown, item.Input)
	}
	return shown, nil
}

func (p *filesPort) JobInputs(ctx context.Context, job access.Job) ([]api.Input, error) {
	attempt, err := p.server.runningJob(ctx, job)
	if err != nil {
		return nil, err
	}
	items, err := p.server.jobInputs(ctx, attempt)
	if err != nil {
		return nil, err
	}
	return p.server.withFiles(ctx, items)
}

func (p *filesPort) RunInputs(ctx context.Context, runID string) ([]api.Input, error) {
	run, err := p.server.engine.GetRun(ctx, runID)
	if err != nil {
		return nil, err
	}
	items, err := p.server.runInputs(ctx, run)
	if err != nil {
		return nil, err
	}
	return p.server.withFiles(ctx, items)
}

func (p *filesPort) RunOutputs(ctx context.Context, runID string) ([]api.Output, error) {
	s := p.server
	if _, err := s.engine.GetRun(ctx, runID); err != nil {
		return nil, err
	}
	added, err := s.outputs.List(ctx, runID)
	if err != nil {
		return nil, err
	}
	attempts, err := s.attempts(ctx, workflow.JobRunQuery{RunID: runID})
	if err != nil {
		return nil, err
	}
	byID := make(map[string]workflow.JobRun[definitions.Job], len(attempts))
	for _, attempt := range attempts {
		byID[attempt.ID] = attempt
	}
	items := make([]inputItem, len(added))
	states := make([]string, len(added))
	for i, item := range added {
		items[i], states[i] = producedItem(byID[item.JobRunID], item), outputState(item, byID[item.JobRunID].Status.State)
		items[i].Removed = states[i] == api.OutputRemoved
		if states[i] != api.OutputAvailable && states[i] != api.OutputPending {
			items[i].Data = nil
			items[i].namespace = ""
		}
	}
	inputs, err := s.withFiles(ctx, items)
	if err != nil {
		return nil, err
	}
	shown := make([]api.Output, len(added))
	for i := range added {
		shown[i] = api.Output{Input: inputs[i], State: states[i]}
	}
	return shown, nil
}

func outputState(item outputs.Item, job workflow.JobRunState) string {
	switch {
	case item.Outcome != activity.Retained:
		return api.OutputUnretained
	case job == workflow.JobRunSucceeded && item.Removed:
		return api.OutputRemoved
	case job == workflow.JobRunSucceeded:
		return api.OutputAvailable
	case job.IsTerminal():
		return api.OutputDiscarded
	}
	return api.OutputPending
}

func outputOutcome(granted objects.Access) activity.Outcome {
	if granted.Write.Output {
		return activity.Retained
	}
	return activity.Unretained
}

func (p *filesPort) AddOutput(ctx context.Context, job access.Job, item api.NewOutput) (activity.Outcome, error) {
	s := p.server
	attempt, err := s.runningJob(ctx, job)
	if err != nil {
		return "", err
	}
	added, err := s.outputs.Add(ctx, s.contextCaller(attempt), s.jobLifetimeGuard(attempt.ID),
		outputs.Item{ID: item.ID, Name: item.Name, Data: []byte(item.Data), Outcome: outputOutcome(attempt.Spec.Job.Access)})
	return added.Outcome, outputError(err)
}

func outputError(err error) error {
	switch {
	case errors.Is(err, outputs.ErrInvalid):
		return api.Refuse(api.InvalidArgument, err.Error())
	case errors.Is(err, outputs.ErrTaken):
		return api.Refuse(api.AlreadyExists, err.Error())
	case errors.Is(err, outputs.ErrTooMany):
		return api.Refuse(api.Conflict, err.Error())
	}
	return err
}
