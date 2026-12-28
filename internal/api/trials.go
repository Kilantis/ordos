package api

import (
	"context"
	"net/http"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/audit"
	"code.kilantis.com/ordos/internal/workflow"
	"github.com/danielgtaylor/huma/v2"
)

// Trials starts the runs of drafts. The other operations on a trial are those
// of a run.
type Trials interface {
	// CreateTrial uses the caller's rights for temporary assignments.
	CreateTrial(context.Context, NewTrial, access.Caller) (workflow.Run, error)
}

// NewTrial says what to run of a draft, and on what.
type NewTrial struct {
	Draft    string `json:"draft" minLength:"1" doc:"Draft to run."`
	ETag     string `json:"etag,omitempty" doc:"ETag the draft must still have."`
	Workflow string `json:"workflow" minLength:"1" doc:"Workflow of the draft to run."`
	Step     string `json:"step,omitempty" doc:"Runs this step alone."`
	Job      string `json:"job,omitempty" doc:"Runs this job alone. When several steps run it, step says which one."`

	Element     Element `json:"element,omitzero" doc:"Element the jobs are told they work on. Required unless replay gives it. What they keep for their element goes to the trial's own element."`
	CopyContext bool    `json:"copyContext,omitempty" doc:"Starts the trial with the memory and files the element has now."`

	Events []RunEvent        `json:"events,omitempty" doc:"Events the trial receives as input."`
	Replay *TrialReplay      `json:"replay,omitempty" doc:"Gives the trial the inputs of a past run instead of events."`
	Mocks  []CommandMock     `json:"mocks,omitempty" doc:"Commands to replace."`
	Arms   map[string]string `json:"arms,omitempty" doc:"Arm to run by experiment. The others take the arm the element already has, or draw one, which the element does not keep."`
}

// TrialReplay names a past run and, for one step or job, a visit to a step.
type TrialReplay struct {
	Run       string `json:"run" minLength:"1" doc:"Run of a published workflow to take the inputs of."`
	StepEntry int    `json:"stepEntry,omitempty" minimum:"0" doc:"Visit to a step of that run whose inputs the trial receives. Omission selects its last visit to the step tried. Not allowed for a whole workflow, which receives what started the run."`
}

// CommandMock replaces one command of a job by a script.
type CommandMock struct {
	Job     string `json:"job" minLength:"1"`
	Command int    `json:"command" minimum:"1" doc:"Place of the command in the job, from 1."`
	Run     string `json:"run" minLength:"1" maxLength:"65536" doc:"Script to run instead."`
}

// RunTrial tells what a trial runs.
type RunTrial struct {
	Draft         string       `json:"draft" doc:"Draft it runs."`
	DraftRevision int64        `json:"draftRevision" doc:"Revision of the draft it runs."`
	LaunchedBy    string       `json:"launchedBy"`
	Step          string       `json:"step,omitempty" doc:"The only step it runs."`
	Job           string       `json:"job,omitempty" doc:"The only job it runs."`
	Element       Element      `json:"element" doc:"The trial's own element, which keeps its memory, files and entries."`
	CopyContext   bool         `json:"copyContext,omitempty" doc:"Whether it started with the memory and files of the run's element."`
	Replay        *TrialReplay `json:"replay,omitempty"`
	OwnRoles      bool         `json:"ownRoles,omitempty" doc:"Whether its jobs have the roles the draft declares, under a principal that ends with the trial, instead of those of the published workflow."`
}

func showTrial(spec workflow.RunSpec) *RunTrial {
	trial := spec.Trial
	if trial == nil {
		return nil
	}
	shown := &RunTrial{Draft: trial.Draft, DraftRevision: trial.DraftRevision, LaunchedBy: trial.LaunchedBy, Step: trial.Step, Job: trial.Job,
		Element: showElement(spec.Element), CopyContext: trial.CopyContext, OwnRoles: trial.OwnRoles}
	if trial.Replay != nil {
		shown.Replay = &TrialReplay{Run: trial.Replay.RunID, StepEntry: trial.Replay.StepEntry}
	}
	return shown
}

type newTrialInput struct{ Body NewTrial }

type trialListInput struct {
	RunListInput
	Draft string `query:"draft" doc:"Filter by draft."`
}

func (s *Server) mountTrials(group huma.API) {
	if s.opts.Trials == nil {
		return
	}
	mountReaching(group, access.TrialsCreate, func(in *newTrialInput) (access.Condition, error) {
		return access.Condition{Prefix: "workflows/" + in.Body.Workflow + "/"}, nil
	}, huma.Operation{
		OperationID: "start-trial", Summary: "Try a draft",
		Description: "Run a workflow of a draft, one of its steps or one of its jobs. The run is a trial: it has an element of its own, writes neither knowledge nor cache, starts no other workflow and is not listed with the runs. " +
			"Its jobs have the roles the draft declares; temporary bindings require the right to assign every role. What a job does through the standard API or outside ordos is real. The routes of /runs serve a trial by its ID, under trials.get, trials.stop and trials.activity.delete.",
		Method: http.MethodPost, Path: "/trials", DefaultStatus: http.StatusCreated, MaxBodyBytes: 4 << 20, Errors: refusals,
	}, func(ctx context.Context, in *newTrialInput) (*runOutput, error) {
		caller, _ := CallerOf(ctx)
		if caller.Proof == access.ByJobToken {
			return nil, Refuse(Forbidden, "a job does not start trials")
		}
		if err := checkNewTrial(in.Body); err != nil {
			return nil, err
		}
		run, err := s.opts.Trials.CreateTrial(ctx, in.Body, caller)
		if err != nil {
			return nil, translateError(ctx, s.opts.Log, "start the trial", err)
		}
		audit.Changed(ctx, "/runs/"+run.ID)
		return &runOutput{Body: showRun(run)}, nil
	})
	mount(group, access.TrialsList, huma.Operation{
		OperationID: "list-trials", Summary: "List trials",
		Description: "Return a page of matching trials, as the list of runs does. The element of a trial is the one its jobs are told.",
		Method:      http.MethodGet, Path: "/trials", Errors: refusals,
	}, func(ctx context.Context, in *trialListInput) (*runListOutput, error) {
		return s.listSelectedRuns(ctx, &in.RunListInput, workflow.RunQuery{Kind: workflow.TrialRuns, Draft: in.Draft})
	})
}

func checkNewTrial(trial NewTrial) error {
	if trial.Replay != nil && len(trial.Events) > 0 {
		return Refuse(InvalidArgument, "fields replay and events: provide one of them")
	}
	if trial.Replay == nil && trial.Element == (Element{}) {
		return Refuse(InvalidArgument, "field element: required without replay")
	}
	return nil
}
