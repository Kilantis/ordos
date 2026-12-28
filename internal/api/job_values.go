package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
)

type jobValueInput struct {
	JobRunID string `path:"jobRun"`
	Name     string `query:"name" required:"true"`
}

type jobValueOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Value string `json:"value"`
	}
}

// mountJobValues serves the values a job's declaration names, by kind.
func (s *Server) mountJobValues(group *huma.Group) {
	for _, kind := range []struct {
		noun, description string
		read              func(jobs Jobs, ctx context.Context, executionID, name string) (string, error)
	}{
		{"secret", "Return a secret the job's declaration names.", Jobs.ReadSecret},
		{"parameter", "Return a project parameter the job's declaration names, as it was when the attempt started.", Jobs.ReadParameter},
		{"variable", "Return a variable of the definitions the job's declaration names, with the value its run captured.", Jobs.ReadVariable},
	} {
		huma.Register(group, huma.Operation{
			OperationID: "read-job-" + kind.noun, Summary: "Read an authorized job " + kind.noun, Description: kind.description,
			Method: http.MethodGet, Path: "/{jobRun}/" + kind.noun, Errors: refusals,
		}, func(ctx context.Context, in *jobValueInput) (*jobValueOutput, error) {
			value, err := kind.read(s.opts.Jobs, ctx, in.JobRunID, in.Name)
			if err != nil {
				return nil, translateError(ctx, s.opts.Log, "read job "+kind.noun, err)
			}
			out := &jobValueOutput{CacheControl: "no-store"}
			out.Body.Value = value
			return out, nil
		})
	}
}
