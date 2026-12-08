package api

import (
	"context"
	"net/http"

	"code.kilantis.com/ordos/internal/execution/protocol"
	"github.com/danielgtaylor/huma/v2"
)

type renewJobTokenInput struct {
	JobRunID string `path:"jobRun"`
	Body     struct {
		RefreshToken string `json:"refreshToken" minLength:"43" maxLength:"43"`
	}
}

type jobTokenOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         protocol.JobToken
}

func (s *Server) mountJobTokenRenewal() {
	// An expired access token cannot authorize renewal. This route authenticates
	// only the separate, attempt-bound refresh credential in its request body.
	group := huma.NewGroup(s.api, workerRoutes)
	mountOpen(group, huma.Operation{
		OperationID: "renew-job-token", Summary: "Renew job access credentials",
		Method: http.MethodPost, Path: "/{jobRun}/token", MaxBodyBytes: 1024,
		Errors: refusals,
	}, s.renewJobToken)
}

func (s *Server) renewJobToken(ctx context.Context, in *renewJobTokenInput) (*jobTokenOutput, error) {
	token, err := s.opts.Jobs.RenewToken(ctx, in.JobRunID, in.Body.RefreshToken)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "renew job credentials", err)
	}
	return &jobTokenOutput{CacheControl: "no-store", Body: token}, nil
}
