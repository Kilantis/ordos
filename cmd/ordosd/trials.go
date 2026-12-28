package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	definitionsstore "code.kilantis.com/ordos/internal/definitions/store"
	"code.kilantis.com/ordos/internal/elements"
	elementstore "code.kilantis.com/ordos/internal/elements/store"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

// trialsPort runs drafts.
type trialsPort struct{ server *server }

// trialLaunch is what the transaction that creates a trial needs besides its
// run.
type trialLaunch struct {
	caller  access.Caller
	prompts map[string]string
	draft   string
	// roles are those the draft declares for each job, with its workflow's.
	roles map[string][]access.Assignment
	// entries are those the draft declares for the element's type.
	entries []elementstore.DeclaredEntry
	// arms are those the request chooses.
	arms map[string]string
}

type trialLaunchKey struct{}

func (p *trialsPort) CreateTrial(ctx context.Context, request api.NewTrial, caller access.Caller) (workflow.Run, error) {
	s := p.server
	draft, err := s.definitionsStore.GetDraft(ctx, request.Draft)
	if err != nil {
		return workflow.Run{}, err
	}
	if request.ETag != "" && request.ETag != strconv.FormatInt(draft.Revision, 10) {
		return workflow.Run{}, draft.Changed()
	}
	spec, declared := draft.Definitions.Workflows[request.Workflow]
	if !declared {
		return workflow.Run{}, api.Refusef(api.NotFound, "the draft has no workflow %s", quote(request.Workflow))
	}
	if spec, err = spec.ForTrial(request.Workflow, request.Step, request.Job); err != nil {
		return workflow.Run{}, err
	}
	if err := mockCommands(spec, request.Mocks); err != nil {
		return workflow.Run{}, err
	}
	if err := definitions.CheckTrialContext(spec, draft.Definitions); err != nil {
		return workflow.Run{}, err
	}
	spec = definitions.WithVersionVariables(spec, draft.Definitions)
	if err := workflow.CheckDefinitions(map[string]workflow.Spec[definitions.Job]{request.Workflow: spec}, s.operational().Limits); err != nil {
		return workflow.Run{}, err
	}
	if err := checkTrialArms(definitions.Experiments(spec), request.Arms); err != nil {
		return workflow.Run{}, err
	}
	launch := trialLaunch{caller: caller, draft: draft.ID, prompts: draft.Definitions.Prompts, arms: request.Arms, roles: make(map[string][]access.Assignment)}
	for name, job := range spec.StepJobs() {
		launch.roles[name] = access.SortAssignments(slices.Concat(spec.Defaults.Roles, spec.Jobs[name].Spec.Roles))
		job.Spec.Roles = launch.roles[name]
		// Validate the declared prefixes before dropping knowledge writes.
		if err := job.Spec.Access.Validate(); err != nil {
			return workflow.Run{}, trialFault("jobs."+name+".access", "valid grants", err.Error())
		}
		job.Spec.Access.Write.Knowledge = nil
	}
	trial := workflow.Trial{Draft: draft.ID, DraftRevision: draft.Revision, LaunchedBy: caller.ID, Step: request.Step, Job: request.Job,
		Element: workflow.Element{Type: request.Element.Type, ID: request.Element.ID}, CopyContext: request.CopyContext}
	events := make([]workflow.Event, 0, len(request.Events))
	for _, event := range request.Events {
		events = append(events, workflow.Event{Name: event.Name, Content: event.Content, Source: workflow.EventSource{Kind: "operator"}})
	}
	if request.Replay != nil {
		if events, err = s.replay(ctx, *request.Replay, spec, &trial); err != nil {
			return workflow.Run{}, err
		}
	}
	if declaration, ok := draft.Definitions.Elements[trial.Element.Type]; ok {
		if err := definitions.CheckElementDeclarations(map[string]definitions.ElementDeclaration{trial.Element.Type: declaration}); err != nil {
			return workflow.Run{}, err
		}
		declaration.Entries = nil
		if trial.Declaration, err = json.Marshal(declaration); err != nil {
			return workflow.Run{}, err
		}
	}
	launch.entries = declaredEntries(draft.Definitions.Elements, trial.Element.Type)
	if trial.OwnRoles, err = s.identities.TrialNeedsRoles(ctx, request.Workflow, launch.roles); err != nil {
		return workflow.Run{}, err
	}
	run, err := s.engine.CreateTrial(context.WithValue(ctx, trialLaunchKey{}, launch), request.Workflow, spec, events, trial)
	if errors.Is(err, access.ErrBindingConflict) {
		return workflow.Run{}, api.Refuse(api.Conflict, "the roles of the workflow changed meanwhile; start the trial again")
	}
	if err != nil {
		return workflow.Run{}, refuseDeclaredRoles(err)
	}
	s.searchEngine.Wake()
	s.wake()
	return run, nil
}

// mockCommands replaces commands of the jobs a trial runs.
func mockCommands(spec workflow.Spec[definitions.Job], mocks []api.CommandMock) error {
	for i, mock := range mocks {
		field := fmt.Sprintf("mocks[%d]", i)
		found := false
		replacement := definitions.Command{Run: new(mock.Run)}
		for name, job := range spec.StepJobs() {
			if name != mock.Job {
				continue
			}
			found = true
			if mock.Command < 1 || mock.Command > len(job.Spec.Commands) {
				return trialFault(field+".command", fmt.Sprintf("a command of the job, from 1 to %d", len(job.Spec.Commands)), strconv.Itoa(mock.Command))
			}
			job.Spec.Commands = slices.Clone(job.Spec.Commands)
			job.Spec.Commands[mock.Command-1] = replacement
		}
		if !found {
			return trialFault(field+".job", "a job the trial runs", quote(mock.Job))
		}
		if declared, ok := spec.Jobs[mock.Job]; ok {
			declared.Spec.Commands = slices.Clone(declared.Spec.Commands)
			declared.Spec.Commands[mock.Command-1] = replacement
			spec.Jobs[mock.Job] = declared
		}
	}
	return nil
}

func trialFault(field, want, got string) error {
	return &definitions.Refusal{Faults: []definitions.Fault{{Field: field, Want: want, Got: got}}}
}

// checkTrialTx applies the checks of a publication to what the trial runs, in
// the transaction that copies its resources: uploading a file does not change
// the draft revision. The rest of the draft may be unfinished.
func (s *server) checkTrialTx(ctx context.Context, tx *sql.Tx, launch trialLaunch, spec workflow.Spec[definitions.Job]) error {
	secrets, err := s.resolveSecretsTx(ctx, tx)
	if err != nil {
		return err
	}
	parameters, err := s.parameterNamesTx(ctx, tx)
	if err != nil {
		return err
	}
	used := definitions.Definitions{Variables: spec.Defaults.VersionVariables, Experiments: spec.Defaults.Experiments}
	if err := definitions.CheckVersionVariables(used); err != nil {
		return err
	}
	files, err := s.objects.States(ctx, tx, draftAssetsNamespace(launch.draft))
	if err != nil {
		return err
	}
	snapshot := definitionsstore.Snapshot{Prompts: launch.prompts, Variables: spec.Defaults.VersionVariables, Resources: []string{}}
	for key, file := range files {
		if file.Kind != objects.Symlink {
			snapshot.Resources = append(snapshot.Resources, key)
		}
	}
	return (&workflowDefinitionsPort{server: s}).validate(spec, secrets, parameters, snapshot)
}

// replay completes a trial with the past run it takes its inputs from, and
// returns the events that started that run.
func (s *server) replay(ctx context.Context, request api.TrialReplay, spec workflow.Spec[definitions.Job], trial *workflow.Trial) ([]workflow.Event, error) {
	source, err := s.engine.GetRun(ctx, request.Run)
	if errors.Is(err, workflow.ErrNoRun) {
		return nil, trialFault("replay.run", "an existing run", quote(request.Run))
	}
	if err != nil {
		return nil, err
	}
	if source.Spec.Trial != nil {
		return nil, trialFault("replay.run", "a run of a published workflow", quote(request.Run))
	}
	if trial.Element == (workflow.Element{}) {
		trial.Element = source.Spec.Element
	}
	trial.Replay = &workflow.Replay{RunID: source.ID, StepEntry: request.StepEntry}
	if trial.Step == "" && trial.Job == "" {
		if request.StepEntry != 0 {
			return nil, trialFault("replay.stepEntry", "no visit, as the trial starts the workflow", strconv.Itoa(request.StepEntry))
		}
		return source.Spec.Events, nil
	}
	tested := spec.Steps[0].Name
	last, known := 0, false
	for _, step := range source.Pipeline {
		for _, entry := range step.Entries {
			known = known || entry == request.StepEntry
			if step.Name == tested {
				last = max(last, entry)
			}
		}
	}
	switch {
	case request.StepEntry == 0 && last == 0:
		return nil, trialFault("replay.stepEntry", "a visit of the run, which never entered the step "+quote(tested), "none")
	case request.StepEntry == 0:
		trial.Replay.StepEntry = last
	case !known:
		return nil, trialFault("replay.stepEntry", "a visit of the run "+source.ID, strconv.Itoa(request.StepEntry))
	}
	return source.Spec.Events, nil
}

// replayed returns what the steps of a past run had produced before the visit a
// trial replays. It stays empty once the past run is deleted.
func (s *server) replayed(ctx context.Context, run workflow.Run) ([]inputItem, error) {
	if run.Spec.Trial == nil || run.Spec.Trial.Replay == nil {
		return nil, nil
	}
	replay := *run.Spec.Trial.Replay
	if replay.StepEntry == 0 {
		return nil, nil
	}
	phase := 0
	if run.Spec.Trial.Job != "" {
		definition, err := s.engine.GetRunWorkflow(ctx, run.ID)
		if err != nil {
			return nil, err
		}
		phase = phaseOf(definition.Spec.Steps[0], run.Spec.Trial.Job)
	}
	items, err := s.produced(ctx, replay.RunID, true, func(at jobPlace) bool {
		return at.entry < replay.StepEntry || at.entry == replay.StepEntry && at.phase < phase
	})
	if errors.Is(err, workflow.ErrNoRun) {
		return nil, nil
	}
	return items, err
}

func trialAssetsNamespace(runID string) string { return "trial/" + runID + "/assets" }

// prepareTrialTx gives a trial, in the transaction that creates its run, the
// resources of the draft it was checked against, the context it starts from and
// the roles of its jobs.
func (s *server) prepareTrialTx(ctx context.Context, tx *sql.Tx, runID string, launch trialLaunch) error {
	run, err := s.workflows.GetRunTx(ctx, tx, runID)
	if err != nil {
		return err
	}
	trial := *run.Spec.Trial
	if err := s.definitionsStore.CheckDraftRevisionTx(ctx, tx, trial.Draft, trial.DraftRevision); err != nil {
		return err
	}
	if err := s.checkReplayedTx(ctx, tx, run); err != nil {
		return err
	}
	if err := s.objects.Snapshot(ctx, tx, draftAssetsNamespace(trial.Draft), trialAssetsNamespace(runID)); err != nil {
		return err
	}
	if trial.CopyContext {
		from, to := trial.Element.String(), run.Spec.Element.String()
		if err := s.objects.Replace(ctx, tx, objects.Layer(from), objects.Layer(to)); err != nil {
			return err
		}
		if err := s.corpus.For(launch.caller.ID, activity.Caller{}, nil).CopyLayerTx(ctx, tx, from, to); err != nil {
			return err
		}
	}
	return s.identities.BindTrialRolesTx(ctx, tx, access.TrialRoles{Run: runID, Workflow: run.Spec.WorkflowID, Jobs: launch.roles, Own: trial.OwnRoles}, launch.caller)
}

// checkReplayedTx refuses a replay whose inputs the lifecycle deleted: those of
// the past run, or what the run that started it had produced. Once the trial
// exists, the lifecycle keeps them.
func (s *server) checkReplayedTx(ctx context.Context, tx *sql.Tx, run workflow.Run) error {
	if run.Spec.Trial.Replay == nil {
		return nil
	}
	replay := *run.Spec.Trial.Replay
	check := func(source string, selected func(int, string, string) bool) error {
		_, err := s.workflows.GetRunTx(ctx, tx, source)
		if err != nil && !errors.Is(err, workflow.ErrNoRun) {
			return err
		}
		removed := err != nil
		if !removed && selected != nil {
			if removed, err = s.items.RemovedOutputTx(ctx, tx, source, selected); err != nil {
				return err
			}
		}
		if removed {
			return trialFault("replay.run", "a run whose inputs are kept", quote(replay.RunID)+", as the lifecycle deleted what the run "+quote(source)+" produced")
		}
		return nil
	}
	// The events come from the past run, whatever the visit.
	var selected func(int, string, string) bool
	if replay.StepEntry != 0 {
		phase := 0
		var steps []workflow.Step[definitions.Job]
		if run.Spec.Trial.Job != "" {
			trial, err := s.workflows.GetRunWorkflowTx(ctx, tx, run.ID)
			if err != nil {
				return err
			}
			phase = phaseOf(trial.Spec.Steps[0], run.Spec.Trial.Job)
			source, err := s.workflows.GetRunWorkflowTx(ctx, tx, replay.RunID)
			if err != nil && !errors.Is(err, workflow.ErrNoRun) {
				return err
			}
			steps = source.Spec.Steps
		}
		selected = func(entry int, step, job string) bool {
			if entry != replay.StepEntry {
				return entry < replay.StepEntry
			}
			return slices.ContainsFunc(steps, func(one workflow.Step[definitions.Job]) bool { return one.Name == step && phaseOf(one, job) < phase })
		}
	}
	if err := check(replay.RunID, selected); err != nil {
		return err
	}
	for _, event := range run.Spec.Events {
		if event.Source.RunID != "" && event.Source.StepEntry != 0 {
			if err := check(event.Source.RunID, func(entry int, _, _ string) bool { return entry == event.Source.StepEntry }); err != nil {
				return err
			}
		}
	}
	return nil
}

// endTrialTx removes the roles of a trial that ended and closes its element. It
// does nothing for another run.
func (s *server) endTrialTx(ctx context.Context, tx *sql.Tx, runID string) error {
	run, err := s.workflows.GetRunTx(ctx, tx, runID)
	if err != nil || run.Spec.Trial == nil {
		return err
	}
	if err := s.identities.UnbindTrialTx(ctx, tx, runID); err != nil {
		return err
	}
	return s.elementRecords.CloseTx(ctx, tx, workflow.TrialElementType, runID, elements.OrdosAuthor(), run.Status.EndTime)
}

// onTrial reports whether a job belongs to a trial.
func onTrial(job access.Job) bool {
	return strings.HasPrefix(job.Element, workflow.TrialElementType+"/")
}

// subjectOf returns the element a job is told it works on.
func subjectOf(ctx context.Context, engine *workflow.Engine[definitions.Job], spec workflow.JobRunSpec[definitions.Job]) (workflow.Element, error) {
	subject, _, err := subjectAndTrialRoles(ctx, engine, spec)
	return subject, err
}

// subjectAndTrialRoles resolves both the element shown to the job and whether the
// trial assigned it a temporary principal.
func subjectAndTrialRoles(ctx context.Context, engine *workflow.Engine[definitions.Job], spec workflow.JobRunSpec[definitions.Job]) (workflow.Element, bool, error) {
	if spec.Element.Type != workflow.TrialElementType {
		return spec.Element, false, nil
	}
	run, err := engine.GetRun(ctx, spec.RunID)
	if err != nil {
		return workflow.Element{}, false, err
	}
	return run.Spec.Subject(), run.Spec.Trial != nil && run.Spec.Trial.OwnRoles, nil
}
