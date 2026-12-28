package api

import (
	"context"
	"net/http"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/objects"
	"github.com/danielgtaylor/huma/v2"
)

type Execution struct {
	Attempt
	Trial    bool                  `json:"trial,omitempty" doc:"Whether this execution belongs to a trial."`
	Run      string                `json:"run"`
	Workflow string                `json:"workflow"`
	Element  Element               `json:"element"`
	Image    string                `json:"image"`
	Access   objects.Access        `json:"access" doc:"Context grants for this attempt, including the names it can read through injection or prompt selection."`
	Commands []definitions.Command `json:"commands,omitempty"`
}
type Executions interface {
	GetExecution(context.Context, string) (Execution, error)
}
type executionOutput struct{ Body Execution }

func (s *Server) mountExecutions(group huma.API) {
	if s.opts.Executions == nil {
		return
	}
	mount(group, access.RunsGet, huma.Operation{
		OperationID: "read-run-job",
		Summary:     "Read a job execution's captured instructions and usage",
		Description: "A job execution belonging to another run is not found.",
		Method:      http.MethodGet, Path: "/runs/{run}/jobs/{job}", Errors: refusals,
	}, s.readExecution)
}
func (s *Server) readExecution(ctx context.Context, in *RunJobInput) (*executionOutput, error) {
	if err := s.requireRunJob(ctx, in.Run, in.Job); err != nil {
		return nil, err
	}
	item, err := s.opts.Executions.GetExecution(ctx, in.Job)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read the run's job execution", err)
	}
	if s.opts.Reporting != nil {
		summary, err := s.opts.Reporting.Summary(ctx, "", in.Job)
		if err != nil {
			return nil, translateError(ctx, s.opts.Log, "summarize the run's job execution", err)
		}
		item.Usage = &summary
	}
	return &executionOutput{Body: item}, nil
}
