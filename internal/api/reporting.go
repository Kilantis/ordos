package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/reporting"
	"github.com/danielgtaylor/huma/v2"
)

type Reporting interface {
	Usage(context.Context, reporting.Query) (reporting.UsagePage, error)
	Statistics(context.Context, reporting.Query, bool) (reporting.StatisticsPage, error)
	Elements(context.Context, reporting.ElementQuery) (reporting.ElementPage, error)
	Summary(context.Context, string, string) (reporting.UsageSummary, error)
	UsageRecords(context.Context, string, int64, int) ([]reporting.UsageRecord, int64, error)
	ExecutionSummaries(context.Context, []string) (map[string]reporting.UsageSummary, error)
}
type reportQuery struct {
	From        time.Time `query:"from" doc:"Inclusive RFC3339 timestamp. Omission includes all recorded history."`
	To          time.Time `query:"to" doc:"Exclusive RFC3339 timestamp."`
	Time        string    `query:"time" enum:"created,ended" doc:"Run statistics only: the run timestamp that from, to and day or hour grouping use. Omission means created; ended selects completed runs only."`
	Workflow    string    `query:"workflow"`
	ElementType string    `query:"elementType"`
	ElementID   string    `query:"elementId"`
	Run         []string  `query:"run,explode" maxItems:"200" doc:"Repeatable; selects any of the given runs."`
	RunState    []string  `query:"runState,explode" enum:"queued,running,paused,succeeded,failed,cancelled" doc:"Usage statistics only. Repeatable; selects reports whose run is currently in one of these states."`
	Execution   string    `query:"execution"`
	Model       string    `query:"model"`
	GroupBy     string    `query:"groupBy" enum:"workflow,element,model,day,hour,step,job,run,arm" doc:"Omission aggregates the whole selection. day and hour keys are the local date (YYYY-MM-DD) and hour (YYYY-MM-DDTHH) in timeZone. run is accepted by usage statistics only. arm requires an experiment."`
	Experiment  string    `query:"experiment" doc:"With groupBy=arm, the experiment whose arms to compare. The runs outside it and trials are left out."`
	TimeZone    string    `query:"timeZone" default:"UTC" doc:"IANA time zone of day and hour keys, such as Europe/Paris."`
	Limit       int       `query:"limit" default:"50" minimum:"1" maximum:"200"`
	Cursor      string    `query:"cursor"`
}

// query checks the parameters for kind (usage, runs or jobs) and returns the
// cursor key that binds a continuation to every filter.
func (in reportQuery) query(kind string) (reporting.Query, string, error) {
	q := reporting.Query{From: in.From, To: in.To, Workflow: in.Workflow, ElementType: in.ElementType, ElementID: in.ElementID, Runs: in.Run, Execution: in.Execution, Model: in.Model, RunStates: in.RunState, Time: in.Time, TimeZone: in.TimeZone, GroupBy: in.GroupBy, Experiment: in.Experiment, Limit: in.Limit}
	var err error
	if kind == "usage" {
		err = q.CheckUsage()
	} else {
		err = q.CheckStatistics(kind == "jobs")
	}
	if err != nil {
		return q, "", Refuse(InvalidArgument, err.Error())
	}
	binding := q
	binding.Limit = 0
	data, _ := json.Marshal(binding)
	key := kind + ":" + string(data)
	position, err := decodeCursor(in.Cursor, key)
	if err != nil {
		return q, key, err
	}
	q.After = position
	return q, key, nil
}

type usageStatisticsOutput struct{ Body reporting.UsagePage }
type stateStatisticsOutput struct{ Body reporting.StatisticsPage }

func (s *Server) mountReporting(group huma.API) {
	if s.opts.Reporting == nil {
		return
	}
	mount(group, access.StatisticsUsageGet, huma.Operation{OperationID: "query-usage", Summary: "Aggregate measurements, tokens and historical costs", Description: "Usage is selected by server acceptance time, in [from,to); runState selects reports by their run's current state. Prices are retained per report. Different prices and currencies remain separate; unpriced consumption is explicit. cached-input is subtracted from input to avoid double counting. Older reports without timestamps remain available when no time filter is supplied.", Method: http.MethodGet, Path: "/statistics/usage", Errors: refusals}, s.queryUsage)
	mount(group, access.StatisticsRunsGet, huma.Operation{OperationID: "query-run-statistics", Summary: "Aggregate run states and active durations", Description: "Select runs by creation time, or by end time with time=ended. Counts describe current states, not reconstructed historical states. Duration statistics use completed runs' persisted active time, excluding drained pauses and idle resource waits.", Method: http.MethodGet, Path: "/statistics/runs", Errors: refusals}, s.queryRunStatistics)
	mount(group, access.StatisticsJobsGet, huma.Operation{OperationID: "query-job-statistics", Summary: "Aggregate attempt states, retries and durations", Description: "Select attempts by their start time. Duration statistics describe completed attempts from startedAt to endedAt; each retry is counted separately.", Method: http.MethodGet, Path: "/statistics/jobs", Errors: refusals}, s.queryJobStatistics)
	mount(group, access.ElementsList, huma.Operation{OperationID: "query-elements", Summary: "List elements", Description: "One row per element record, latest activity first. Run filters (from, to, workflow, state) select the elements with at least one matching run; the figures of a row describe all its runs. Search matches part of the element's type/id or title. ASCII letters match either case.", Method: http.MethodGet, Path: "/elements", Errors: refusals}, s.queryElements)
}
func (s *Server) queryUsage(ctx context.Context, in *reportQuery) (*usageStatisticsOutput, error) {
	q, key, err := in.query("usage")
	if err != nil {
		return nil, err
	}
	page, err := s.opts.Reporting.Usage(ctx, q)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "query usage", err)
	}
	page.Next = encodeCursor(key, page.Next)
	return &usageStatisticsOutput{Body: page}, nil
}
func (s *Server) queryRunStatistics(ctx context.Context, in *reportQuery) (*stateStatisticsOutput, error) {
	return s.queryStateStatistics(ctx, in, false)
}
func (s *Server) queryJobStatistics(ctx context.Context, in *reportQuery) (*stateStatisticsOutput, error) {
	return s.queryStateStatistics(ctx, in, true)
}
func (s *Server) queryStateStatistics(ctx context.Context, in *reportQuery, jobs bool) (*stateStatisticsOutput, error) {
	kind := "runs"
	if jobs {
		kind = "jobs"
	}
	q, key, err := in.query(kind)
	if err != nil {
		return nil, err
	}
	page, err := s.opts.Reporting.Statistics(ctx, q, jobs)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "query state statistics", err)
	}
	page.Next = encodeCursor(key, page.Next)
	return &stateStatisticsOutput{Body: page}, nil
}

type elementsQuery struct {
	From        time.Time `query:"from"`
	To          time.Time `query:"to"`
	Workflow    string    `query:"workflow"`
	ElementType string    `query:"elementType"`
	ElementID   string    `query:"elementId"`
	Search      string    `query:"search" maxLength:"200"`
	State       []string  `query:"state,explode" enum:"queued,running,paused,succeeded,failed,cancelled"`
	Status      string    `query:"status" enum:"open,closed" doc:"Omission selects open and closed elements."`
	Limit       int       `query:"limit" default:"50" minimum:"1" maximum:"200"`
	Cursor      string    `query:"cursor"`
}
type elementsOutput struct{ Body reporting.ElementPage }

func (s *Server) queryElements(ctx context.Context, in *elementsQuery) (*elementsOutput, error) {
	q := reporting.ElementQuery{Query: reporting.Query{From: in.From, To: in.To, Workflow: in.Workflow, ElementType: in.ElementType, ElementID: in.ElementID, Limit: in.Limit}, Search: in.Search, States: in.State, Status: in.Status}
	if err := q.Query.Check(); err != nil {
		return nil, Refuse(InvalidArgument, err.Error())
	}
	binding := q
	binding.Limit = 0
	data, _ := json.Marshal(binding)
	key := "elements:" + string(data)
	after, err := decodeCursor(in.Cursor, key)
	if err != nil {
		return nil, err
	}
	q.After = after
	page, err := s.opts.Reporting.Elements(ctx, q)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "query elements", err)
	}
	page.Next = encodeCursor(key, page.Next)
	return &elementsOutput{Body: page}, nil
}

// ElementPathInput identifies the element owning a nested resource.
type ElementPathInput struct {
	Type string `path:"type"`
	ID   string `path:"id"`
}
