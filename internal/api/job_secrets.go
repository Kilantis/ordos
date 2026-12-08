package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
)

type jobSecretInput struct {
	JobRunID string `path:"jobRun"`
	Name     string `query:"name" required:"true"`
}
type jobSecretOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Value string `json:"value"`
	}
}

func (s *Server) mountWorkerSecrets(group *huma.Group) {
	huma.Register(group, huma.Operation{
		OperationID: "read-job-secret", Summary: "Read an authorized job secret",
		Method: http.MethodGet, Path: "/{jobRun}/secret", Errors: refusals,
	}, func(ctx context.Context, in *jobSecretInput) (*jobSecretOutput, error) {
		value, err := s.opts.Jobs.ReadSecret(ctx, in.JobRunID, in.Name)
		if err != nil {
			return nil, translateError(ctx, s.opts.Log, "read job secret", err)
		}
		out := &jobSecretOutput{CacheControl: "no-store"}
		out.Body.Value = value
		return out, nil
	})
}
