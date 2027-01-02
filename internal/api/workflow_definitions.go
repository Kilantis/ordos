package api

import (
	"context"
	"net/http"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/compute"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
	"github.com/danielgtaylor/huma/v2"
)

// WorkflowDefinitions reads published workflows. Edits use the shared definitions draft.
type WorkflowDefinitions interface {
	ListWorkflows(context.Context, workflow.WorkflowQuery) (workflow.Page[WorkflowDefinition], error)
	GetWorkflow(context.Context, string) (WorkflowDefinition, error)
	GetRunWorkflow(context.Context, string) (WorkflowDefinition, error)
	// WorkflowChanges returns the published version that last created or
	// changed each workflow revision, keyed by workflow ID. The map omits
	// revisions that have no matching published version.
	WorkflowChanges(ctx context.Context, revisions map[string]int64) (map[string]definitions.Version, error)
}

// WorkflowDefinition describes a published workflow or a run's captured workflow.
type WorkflowDefinition struct {
	ID         string                     `json:"id"`
	Revision   int64                      `json:"revision" minimum:"0" doc:"Published revision, or zero for a trial."`
	Definition WorkflowSpec               `json:"workflow"`
	Paused     bool                       `json:"paused" readOnly:"true"`
	LastChange *DefinitionsVersionSummary `json:"lastChange,omitempty" doc:"Published definitions version that last created or changed this workflow. Omitted for the server's own workflows and for a run's captured workflow."`
}

// WorkflowDefaults apply from workflow to step to job. Maps merge by key;
// permission lists replace inherited lists, including explicit empty lists.
type WorkflowDefaults struct {
	Image   string                   `json:"image,omitempty"`
	Workdir string                   `json:"workdir,omitempty" doc:"Absolute directory the job runs in. Omission keeps the image's working directory. Either directory is also the job's HOME and must be writable by the job's user; otherwise the job fails."`
	Env     map[string]WorkflowValue `json:"env,omitempty" doc:"Environment destinations: literal text, {secret: name}, {variable: name} naming a variable of the definitions, or {parameter: name} naming a project parameter."`
	Files   map[string]WorkflowFile  `json:"files,omitempty" doc:"File destinations: literal text, {secret: name}, {variable: name}, {parameter: name}, {prompt: name}, {prompt: {variable: name}}, a list of text and prompt references joined in order by a blank line, or {resource: key}. A resource key ending with a slash places every resource under it, below the destination; a slash alone places them all. Secrets use 0600, resources are read-only and other files use 0644. Failure to place a resource stops the job. Other file write failures produce warnings."`
	// RunnerTags replace the inherited list; an empty list clears it.
	RunnerTags     []string           `json:"runnerTags,omitzero" doc:"Tags select configured pod settings such as volume mounts or node selectors. Each tag must contain 1 to 64 lowercase letters, digits or hyphens. The runner rejects unknown tags."`
	Access         objects.Access     `json:"access,omitzero"`
	Compute        compute.Resources  `json:"compute,omitzero" doc:"CPU, memory and disk requests and limits as Kubernetes quantities. Each amount declared here replaces the inherited one; project defaults fill amounts left unset."`
	Context        definitions.Prompt `json:"context,omitempty" doc:"Prompt every agent command receives before its own, added after the inherited context: text, {prompt: name}, {prompt: {variable: name}} or a list of these."`
	InheritContext *bool              `json:"inheritContext,omitempty" doc:"Set to false to discard inherited context before adding this level's context."`
}

type WorkflowSpec struct {
	Name        string `json:"name,omitempty" maxLength:"100" doc:"Display name shown instead of the workflow ID: at most 100 characters, without control characters or leading or trailing spaces. Omit for none."`
	Description string `json:"description,omitempty" maxLength:"200" doc:"What the workflow does, in at most 200 characters of UTF-8 without NUL. Publication requires it."`
	WorkflowDefaults
	Roles                  []access.Assignment    `json:"roles,omitempty" doc:"Roles every job of the workflow has on the standard API, in addition to its own. Publication assigns them to wf:<workflow> with the rights of the person who publishes."`
	Prompts                map[string]string      `json:"prompts,omitempty" doc:"Named prompts override project prompts with the same name. A name starts with a letter, followed by letters, digits or hyphens, and may end with an extension such as .md. Commands, contexts and files read one with {prompt: name} or {prompt: {variable: name}}. Saved declarations preserve references; runs retain resolved copies."`
	MaxConcurrentRuns      int                    `json:"maxConcurrentRuns,omitempty" minimum:"0" doc:"Maximum started, unfinished runs of this workflow across elements. Zero is unlimited; publishing a lower limit does not stop existing runs."`
	MaxConcurrentGroupRuns int                    `json:"maxConcurrentGroupRuns,omitempty" minimum:"0" doc:"Maximum started, unfinished runs across this concurrency group and all elements. Zero is unlimited; workflows in the same group must declare the same limit."`
	ConcurrencyGroup       string                 `json:"concurrencyGroup,omitempty"`
	Aggregate              bool                   `json:"aggregate,omitempty"`
	Priority               int                    `json:"priority,omitempty"`
	Timeout                workflow.Duration      `json:"timeout,omitempty"`
	Steps                  []WorkflowStep         `json:"steps" doc:"May be empty in drafts and summaries. Publication requires at least one step."`
	Jobs                   map[string]WorkflowJob `json:"jobs"`
	Triggers               []TriggerSubscription  `json:"triggers,omitempty" doc:"Named triggers that start this workflow."`
	Reopens                *bool                  `json:"reopens,omitempty" doc:"false keeps a closed element closed when a run of this workflow is created for it. Omission reopens it."`
}

// TriggerSubscription names a trigger this workflow starts from. Endpoint and
// Trigger reference a published trigger definition's ID and one of its named
// triggers.
type TriggerSubscription struct {
	Endpoint string `json:"endpoint" minLength:"1"`
	Trigger  string `json:"trigger" minLength:"1"`
	Step     string `json:"step,omitempty" doc:"Starting step; omit for the workflow's first step."`
}

type WorkflowStep struct {
	WorkflowDefaults
	Name        string               `json:"name" minLength:"1"`
	Description string               `json:"description,omitempty" maxLength:"200" doc:"What the step does, in at most 200 characters. Publication requires it."`
	Jobs        []string             `json:"jobs,omitempty"`
	Before      string               `json:"before,omitempty" doc:"Runs before the main jobs; they start only after it succeeds."`
	After       string               `json:"after,omitempty" doc:"Runs after all main jobs succeed; supplies the step result."`
	Timeout     workflow.Duration    `json:"timeout,omitempty"`
	Transitions []WorkflowTransition `json:"transitions,omitempty"`
}

type WorkflowJob struct {
	Description string                   `json:"description,omitempty" maxLength:"200" doc:"What the job does, in at most 200 characters. Publication requires it."`
	Access      objects.Access           `json:"access,omitempty"`
	Roles       []access.Assignment      `json:"roles,omitempty" doc:"Roles the job has on the standard API, in addition to those of its workflow. Publication assigns them to wf:<workflow>:<job> with the rights of the person who publishes."`
	Timeout     workflow.Duration        `json:"timeout,omitempty"`
	Image       string                   `json:"image,omitempty"`
	Workdir     string                   `json:"workdir,omitempty" doc:"Absolute directory the job runs in. Omission keeps the image's working directory. Either directory is also the job's HOME and must be writable by the job's user; otherwise the job fails."`
	Commands    []definitions.Command    `json:"commands,omitempty"`
	Env         map[string]WorkflowValue `json:"env,omitempty" doc:"Environment destinations: literal text, {secret: name}, {variable: name} naming a variable of the definitions, or {parameter: name} naming a project parameter."`
	Files       map[string]WorkflowFile  `json:"files,omitempty" doc:"File destinations: literal text, {secret: name}, {variable: name}, {parameter: name}, {prompt: name}, {prompt: {variable: name}}, a list of text and prompt references joined in order by a blank line, or {resource: key}. A resource key ending with a slash places every resource under it, below the destination; a slash alone places them all. Secrets use 0600, resources are read-only and other files use 0644. Failure to place a resource stops the job. Other file write failures produce warnings."`
	// RunnerTags replace the inherited list; an empty list clears it.
	RunnerTags     []string           `json:"runnerTags,omitzero" doc:"Tags select configured pod settings such as volume mounts or node selectors. Each tag must contain 1 to 64 lowercase letters, digits or hyphens. The runner rejects unknown tags."`
	Compute        compute.Resources  `json:"compute,omitzero" doc:"CPU, memory and disk requests and limits as Kubernetes quantities. Each amount declared here replaces the inherited one; project defaults fill amounts left unset."`
	Context        definitions.Prompt `json:"context,omitempty" doc:"Prompt every agent command receives before its own, added after the inherited context: text, {prompt: name}, {prompt: {variable: name}} or a list of these."`
	InheritContext *bool              `json:"inheritContext,omitempty" doc:"Set to false to discard inherited context before adding this level's context."`
}

type WorkflowTransition struct {
	End       bool   `json:"end,omitempty" doc:"Finish this run successfully. Exclusive of step, workflow, continue, emits and loopLimit."`
	On        string `json:"on" minLength:"1" doc:"Named action emitted by the output job after a successful step."`
	Workflow  string `json:"workflow,omitempty" doc:"Destination workflow. Omit to continue within this run."`
	Step      string `json:"step,omitempty" doc:"Destination step. Required for a local transition; defaults to the first step when workflow is set."`
	Continue  bool   `json:"continue,omitempty" doc:"After starting another workflow, continue this run at its next step. Default ends this run successfully."`
	Emits     string `json:"emits,omitempty"`
	LoopLimit int    `json:"loopLimit,omitempty" minimum:"0"`
}

type workflowDefinitionResponse struct{ Body WorkflowDefinition }
type workflowDefinitionsInput struct {
	Limit   int    `query:"limit" default:"50" minimum:"1" maximum:"200"`
	Cursor  string `query:"cursor"`
	Summary bool   `query:"summary" doc:"Return each workflow with its name and description only, with empty steps and jobs and no settings. Read one workflow or the published definitions for the rest."`
}
type workflowDefinitionsResponse struct {
	Body struct {
		Items []WorkflowDefinition `json:"items"`
		Next  string               `json:"next,omitempty"`
	}
}

func (s *Server) mountWorkflowDefinitions(group huma.API) {
	mount(group, access.RunsGet, huma.Operation{OperationID: "read-run-workflow", Summary: "Read the workflow definition captured for a run", Method: http.MethodGet, Path: "/runs/{run}/workflow", Errors: refusals}, s.readRunWorkflow)
	mount(group, access.DefinitionsGet, huma.Operation{OperationID: "list-definitions-workflows", Summary: "List published workflow definitions", Method: http.MethodGet, Path: "/definitions/workflows", Errors: refusals}, s.listWorkflowDefinitions)
	mount(group, access.DefinitionsGet, huma.Operation{OperationID: "read-definitions-workflow", Summary: "Read a published workflow definition", Method: http.MethodGet, Path: "/definitions/workflows/{workflow}", Errors: refusals}, s.readWorkflowDefinition)
}

func (s *Server) listWorkflowDefinitions(ctx context.Context, in *workflowDefinitionsInput) (*workflowDefinitionsResponse, error) {
	page, err := s.opts.WorkflowDefinitions.ListWorkflows(ctx, workflow.WorkflowQuery{Limit: in.Limit, Cursor: in.Cursor})
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "list workflow definitions", err)
	}
	revisions := make(map[string]int64, len(page.Items))
	for _, definition := range page.Items {
		revisions[definition.ID] = definition.Revision
	}
	changes, err := s.opts.WorkflowDefinitions.WorkflowChanges(ctx, revisions)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read workflow definition changes", err)
	}
	for index := range page.Items {
		page.Items[index].LastChange = lastChange(changes, page.Items[index].ID)
		if in.Summary {
			full := page.Items[index].Definition
			page.Items[index].Definition = WorkflowSpec{Name: full.Name, Description: full.Description, Steps: []WorkflowStep{}, Jobs: map[string]WorkflowJob{}}
		}
	}
	out := &workflowDefinitionsResponse{}
	out.Body.Items, out.Body.Next = page.Items, page.Next
	return out, nil
}

func (s *Server) readWorkflowDefinition(ctx context.Context, in *workflowInput) (*workflowDefinitionResponse, error) {
	definition, err := s.opts.WorkflowDefinitions.GetWorkflow(ctx, in.Workflow)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read workflow definition", err)
	}
	changes, err := s.opts.WorkflowDefinitions.WorkflowChanges(ctx, map[string]int64{definition.ID: definition.Revision})
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read workflow definition changes", err)
	}
	definition.LastChange = lastChange(changes, definition.ID)
	return &workflowDefinitionResponse{Body: definition}, nil
}

// lastChange summarizes the version that last changed a definition, or
// returns nil when no version records its revision.
func lastChange(changes map[string]definitions.Version, id string) *DefinitionsVersionSummary {
	version, found := changes[id]
	if !found {
		return nil
	}
	summary := VersionSummary(version)
	return &summary
}

func (s *Server) readRunWorkflow(ctx context.Context, in *runInput) (*workflowDefinitionResponse, error) {
	definition, err := s.opts.WorkflowDefinitions.GetRunWorkflow(ctx, in.Run)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read run workflow", err)
	}
	return &workflowDefinitionResponse{Body: definition}, nil
}
