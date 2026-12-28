package api

import (
	"context"
	"net/http"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/reporting"
	"github.com/danielgtaylor/huma/v2"
)

// Usage receives incremental worker measurements and serves operator reads.
type Usage interface {
	// RecordUsage accepts a report and returns warnings about it, such as a
	// counter the element type does not declare.
	RecordUsage(context.Context, string, protocol.UsageReport) ([]string, error)
	ListUsage(context.Context, string, int64, int) ([]protocol.UsageReport, int64, error)
}

type usageInput struct {
	JobRunID string `path:"jobRun"`
	Body     protocol.UsageReport
}

type usageQuery struct {
	RunJobInput
	After int64 `query:"after" minimum:"0" doc:"Arrival cursor returned as next by the previous page."`
	Limit int   `query:"limit" default:"50" minimum:"1" maximum:"200"`
}

type usageOutput struct {
	Body struct {
		Items []reporting.UsageRecord `json:"items" doc:"Incremental reports in arrival order: counts for generic measurements, or tokens with model and category counts. Aggregate the two kinds separately; reports are not cumulative totals."`
		Next  int64                   `json:"next" doc:"Cursor for the next page; unchanged when no reports remain."`
	}
}

func (s *Server) mountUsage(group huma.API) {
	mount(group, access.RunsGet, huma.Operation{
		OperationID: "list-run-job-usage",
		Summary:     "Read a job execution's raw usage reports",
		Description: "Return the incremental reports in arrival order, paged. This is not the summary embedded in the job execution itself. A job execution belonging to another run is not found.",
		Method:      http.MethodGet, Path: "/runs/{run}/jobs/{job}/usage", Errors: refusals,
	}, s.readUsage)
}
func (s *Server) mountWorkerUsage(group huma.API) {
	huma.Register(group, huma.Operation{OperationID: "report-usage", Summary: "Report incremental measurements or token consumption", Description: "Supply one of counts, values or tokens. Append a report from a running job. Retry the same ID and contents after a lost response, including after completion; changing an existing report is refused. New reports return 409 when usageMaxAttemptMiB is reached; accepted reports and their delivery retries are preserved.", Method: http.MethodPost, Path: "/{jobRun}/usage", Metadata: auditedAs(unaudited), MaxBodyBytes: 32 << 10, Errors: refusals}, s.receiveUsage)
}

type usageReceipt struct {
	Body struct {
		Warnings []string `json:"warnings,omitempty" doc:"Accepted names the element type does not declare, or declares in the other mode."`
	}
}

func (s *Server) receiveUsage(ctx context.Context, in *usageInput) (*usageReceipt, error) {
	if err := in.Body.Check(); err != nil {
		return nil, Refuse(InvalidArgument, err.Error())
	}
	warnings, err := s.opts.Usage.RecordUsage(ctx, in.JobRunID, in.Body)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "record usage", err)
	}
	out := &usageReceipt{}
	out.Body.Warnings = warnings
	return out, nil
}
func (s *Server) readUsage(ctx context.Context, in *usageQuery) (*usageOutput, error) {
	if err := s.requireRunJob(ctx, in.Run, in.Job); err != nil {
		return nil, err
	}
	if s.opts.Reporting != nil {
		out := &usageOutput{}
		var err error
		out.Body.Items, out.Body.Next, err = s.opts.Reporting.UsageRecords(ctx, in.Job, in.After, in.Limit)
		if err != nil {
			return nil, translateError(ctx, s.opts.Log, "read usage", err)
		}
		if out.Body.Items == nil {
			out.Body.Items = []reporting.UsageRecord{}
		}
		return out, nil
	}
	items, next, err := s.opts.Usage.ListUsage(ctx, in.Job, in.After, in.Limit)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read usage", err)
	}
	out := &usageOutput{}
	out.Body.Next = next
	for _, item := range items {
		out.Body.Items = append(out.Body.Items, reporting.UsageRecord{UsageReport: item})
	}
	if out.Body.Items == nil {
		out.Body.Items = []reporting.UsageRecord{}
	}
	return out, nil
}
