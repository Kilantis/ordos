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
		{"secret", "Return a secret declared by the job.", Jobs.ReadSecret},
		{"parameter", "Return the value of a declared project parameter when the attempt started.", Jobs.ReadParameter},
		{"variable", "Return the value the run captured for a declared variable.", Jobs.ReadVariable},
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
