package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
)

type jobVariableInput struct {
	JobRunID string `path:"jobRun"`
	Name     string `query:"name" required:"true"`
}
type jobVariableOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Value string `json:"value"`
	}
}

func (s *Server) mountWorkerVariables(group *huma.Group) {
	huma.Register(group, huma.Operation{
		OperationID: "read-job-variable", Summary: "Read an authorized job variable",
		Method: http.MethodGet, Path: "/{jobRun}/variable", Errors: refusals,
	}, func(ctx context.Context, in *jobVariableInput) (*jobVariableOutput, error) {
		value, err := s.opts.Jobs.ReadVariable(ctx, in.JobRunID, in.Name)
		if err != nil {
			return nil, translateError(ctx, s.opts.Log, "read job variable", err)
		}
		out := &jobVariableOutput{CacheControl: "no-store"}
		out.Body.Value = value
		return out, nil
	})
}
