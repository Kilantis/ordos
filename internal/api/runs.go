package api

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"code.kilantis.com/ordos/internal/runlistprofile"
	"code.kilantis.com/ordos/internal/workflow"
)

// StartRun is the operator request to create a run. The CLI accepts the workflow,
// element, event name and inline content, but not priority or an artifact key.
type StartRun struct {
	Workflow string    `json:"workflow" minLength:"1" doc:"The workflow to run."`
	Element  Element   `json:"element" doc:"Target element, requiring both type and identifier for concurrency checks."`
	Event    *RunEvent `json:"event,omitempty" doc:"Optional input event associated with the run."`
	Priority *int      `json:"priority,omitempty" doc:"Queue priority. Omission uses the workflow default. Zero is an explicit priority."`
}

// RunEvent contains caller-supplied input. Object addresses and provenance are
// assigned by the server, not accepted from the caller.
type RunEvent struct {
	Name    string `json:"name,omitempty"`
	Content string `json:"content,omitempty" maxLength:"65536"`
}

// RunList is a page of matching runs.
type RunList struct {
	Runs []Run  `json:"runs" doc:"Matching runs in requested order; text search prioritizes element and run ID matches. Runs in a list omit their events: read a run to obtain them."`
	Next string `json:"next,omitempty" doc:"Continuation cursor, omitted on the final page. Reusing it with different filters is rejected."`
}

type startRunInput struct {
	Body StartRun
}

type runOutput struct {
	Body Run
}

type runListInput struct {
	Q        string `query:"q" maxLength:"512" doc:"Literal case-insensitive substring of element type/ID, run ID or workflow ID. Element and run ID matches sort before workflow-only matches. Percent and underscore are literal characters."`
	Sort     string `query:"sort" enum:"created,workflow,state,element" doc:"Sort runs by creation time, workflow ID, element type/ID or state. Omission keeps newest insertion order."`
	Order    string `query:"order" enum:"asc,desc" doc:"Sort direction. Defaults to descending for created and ascending for workflow/state/element. Requires sort."`
	Workflow string `query:"workflow" doc:"Filter by workflow identifier."`
	Element  string `query:"element" doc:"Target element type. Must be supplied together with id."`
	ID       string `query:"id" doc:"Target element identifier. Must be supplied together with element."`
	// Exploded arrays use state=running&state=queued. Keep runtime decoding and
	// OpenAPI aligned so multiple states are not silently lost.
	State     []string  `query:"state,explode" enum:"queued,running,paused,succeeded,failed,cancelled" doc:"Filter by any matching state. Repeat the parameter for multiple states."`
	EndedFrom time.Time `query:"endedFrom" doc:"Inclusive RFC3339 timestamp. Selects runs that ended at or after it."`
	EndedTo   time.Time `query:"endedTo" doc:"Exclusive RFC3339 timestamp. Selects runs that ended before it."`
	Limit     int       `query:"limit" minimum:"1" maximum:"200" default:"50" doc:"Maximum runs per page."`
	Cursor    string    `query:"cursor" doc:"Continuation cursor from the previous page."`
}

type runListOutput struct {
	Body RunList
}

type runInput struct {
	Run string `path:"run" doc:"Run ID."`
}

// StopStep distinguishes omitted grace, which uses the run's captured setting, from
// explicit zero. The runtime applies its minimum grace period in either case.
type StopStep struct {
	Grace *string `json:"grace,omitempty" doc:"Stop grace, such as 20s or 2m. Omission uses the run's captured setting. Explicit 0s requests zero grace, subject to the runtime's one-second minimum."`
}

type stepInput struct {
	Run  string `path:"run" doc:"The run the step belongs to."`
	Step string `path:"step" doc:"Step name within the workflow."`
	// An omitted body selects default stopping behavior.
	Body *StopStep
}

// emptyResponse returns an empty JSON object for commands with no result fields,
// preserving JSON decoding behavior for clients of these routes.
type emptyResponse struct {
	Body struct{}
}

// startRun creates a workflow run for the requested element.
func (s *Server) startRun(ctx context.Context, in *startRunInput) (*runOutput, error) {
	request := workflow.RunRequest{
		WorkflowID: in.Body.Workflow,
		Element:    workflow.Element{Type: in.Body.Element.Type, ID: in.Body.Element.ID},
		Priority:   in.Body.Priority,
	}
	if event := in.Body.Event; event != nil {
		request.Events = []workflow.Event{{Name: event.Name, Content: event.Content, At: s.opts.Now().UTC(), Source: workflow.EventSource{Kind: "operator"}}}
	}
	run, err := s.opts.Engine.CreateRun(ctx, request)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "start the run", err)
	}
	return &runOutput{Body: showRun(run)}, nil
}

// listRuns returns one page using a cursor bound to the requested filters.
func (s *Server) listRuns(ctx context.Context, in *runListInput) (*runListOutput, error) {
	trace := runlistprofile.From(ctx)
	if trace != nil {
		trace.HandlerStarted = time.Now()
		trace.Limit = in.Limit
		defer func() { trace.HandlerFinished = time.Now() }()
	}
	if in.Sort == "" && in.Order != "" {
		return nil, Refuse(InvalidArgument, "field order: requires sort")
	}
	if in.Q != "" && in.Sort == "" {
		in.Sort = "created"
	}
	if !in.EndedFrom.IsZero() && !in.EndedTo.IsZero() && !in.EndedFrom.Before(in.EndedTo) {
		return nil, Refuse(InvalidArgument, "fields endedFrom and endedTo: endedFrom must precede endedTo")
	}
	q := workflow.RunQuery{Text: in.Q, Sort: in.Sort, Order: in.Order, WorkflowID: in.Workflow, EndedFrom: in.EndedFrom, EndedTo: in.EndedTo, Limit: in.Limit, NewestFirst: true}
	if q.Sort != "" && q.Order == "" {
		q.Order = "asc"
		if q.Sort == "created" {
			q.Order = "desc"
		}
	}
	switch {
	case in.Element != "" && in.ID != "":
		q.Element = &workflow.Element{Type: in.Element, ID: in.ID}
	case in.Element != "" || in.ID != "":
		// The engine accepts exact element identities, not type-only or ID-only
		// filters. Reject partial identities instead of changing their meaning.
		return nil, Refuse(InvalidArgument,
			"fields element and id: provide both filters or neither")
	}
	for _, state := range in.State {
		q.States = append(q.States, workflow.RunState(state))
	}
	queryKey, err := runQueryKey(q)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read the runs", err)
	}
	position, err := decodeCursor(in.Cursor, queryKey)
	if err != nil {
		return nil, err
	}
	q.Cursor = position
	var storeStarted time.Time
	if trace != nil {
		storeStarted = time.Now()
	}
	page, err := s.opts.Engine.ListRuns(ctx, q)
	if trace != nil {
		trace.Store = time.Since(storeStarted)
		trace.Count = len(page.Items)
	}
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read the runs", err)
	}
	shown := RunList{Runs: make([]Run, 0, len(page.Items)), Next: encodeCursor(queryKey, page.Next)}
	for _, run := range page.Items {
		// A list shows runs, not their inputs: read one run for its events.
		item := showRun(run)
		item.Events = nil
		shown.Runs = append(shown.Runs, item)
	}
	return &runListOutput{Body: shown}, nil
}

// runQueryKey serializes query fields for cursor matching. Delimiter-joined
// values can collide: type a with ID b/c and type a/b with ID c both form a/b/c.
// JSON preserves field boundaries and automatically includes future query fields.
// Exclude limit because changing page size does not change row position, and
// exclude cursor because it is stored separately from query identity.
func runQueryKey(q workflow.RunQuery) (string, error) {
	q.Limit, q.Cursor = 0, ""
	encoded, err := json.Marshal(q)
	if err != nil {
		return "", fmt.Errorf("encoding run query for cursor validation: %w", err)
	}
	return string(encoded), nil
}

// readRun returns current run state together with a compact summary of what the
// run executed. The full job executions have their own paginated route.
func (s *Server) readRun(ctx context.Context, in *runInput) (*runOutput, error) {
	run, err := s.opts.Engine.GetRun(ctx, in.Run)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read the run", err)
	}
	shown := showRun(run)
	jobRuns, err := s.runJobRuns(ctx, run.ID)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "summarize the run's steps", err)
	}
	shown.Workflow.Steps = showRunWorkflowSteps(run, jobRuns)
	if s.opts.Reporting != nil {
		summary, err := s.opts.Reporting.Summary(ctx, run.ID, "")
		if err != nil {
			return nil, translateError(ctx, s.opts.Log, "summarize run usage", err)
		}
		shown.Usage = &summary
	}
	return &runOutput{Body: shown}, nil
}

// stopRun cancels the run.
func (s *Server) stopRun(ctx context.Context, in *runInput) (*emptyResponse, error) {
	if err := s.opts.Engine.CancelRun(ctx, in.Run); err != nil {
		return nil, translateError(ctx, s.opts.Log, "stop the run", err)
	}
	return &emptyResponse{}, nil
}

func (s *Server) pauseRun(ctx context.Context, in *runInput) (*emptyResponse, error) {
	if err := s.opts.Engine.PauseRun(ctx, in.Run); err != nil {
		return nil, translateError(ctx, s.opts.Log, "pause the run", err)
	}
	return &emptyResponse{}, nil
}

// resumeRun resumes a paused run.
func (s *Server) resumeRun(ctx context.Context, in *runInput) (*emptyResponse, error) {
	if err := s.opts.Engine.ResumeRun(ctx, in.Run); err != nil {
		return nil, translateError(ctx, s.opts.Log, "resume the run", err)
	}
	return &emptyResponse{}, nil
}

// forgetRunHistory deletes the run's object, knowledge and memory attribution.
// It preserves the run and the resources themselves.
func (s *Server) forgetRunHistory(ctx context.Context, in *runInput) (*emptyResponse, error) {
	// Check that the run exists, even if it has no recorded activity.
	if _, err := s.opts.Engine.GetRun(ctx, in.Run); err != nil {
		return nil, translateError(ctx, s.opts.Log, "forget run history", err)
	}
	if err := s.opts.Objects.ForgetRun(ctx, in.Run); err != nil {
		return nil, s.objectError(ctx, err)
	}
	if err := s.opts.Corpus.ForgetRunActivity(ctx, in.Run); err != nil {
		return nil, s.knowledgeError(ctx, err, true)
	}
	return &emptyResponse{}, nil
}

// stopStep stops active jobs using the requested or default grace period.
func (s *Server) stopStep(ctx context.Context, in *stepInput) (*emptyResponse, error) {
	request := StopStep{}
	if in.Body != nil {
		request = *in.Body
	}
	grace, err := parseGrace(request.Grace)
	if err != nil {
		return nil, err
	}
	if err := s.opts.Engine.StopStep(ctx, in.Run, in.Step, grace); err != nil {
		return nil, translateError(ctx, s.opts.Log, "stop the step", err)
	}
	return &emptyResponse{}, nil
}

// parseGrace preserves nil/default versus explicit zero and uses the declaration
// duration parser so API and YAML accept the same duration syntax.
func parseGrace(value *string) (*time.Duration, error) {
	if value == nil {
		return nil, nil
	}
	var duration workflow.Duration
	if err := duration.UnmarshalText([]byte(*value)); err != nil {
		return nil, Refusef(InvalidArgument, "field grace: %s", err.Error())
	}
	grace := duration.AsDuration()
	return &grace, nil
}
