package main

import (
	"context"
	"time"

	"code.kilantis.com/ordos/internal/access"
	authstore "code.kilantis.com/ordos/internal/access/store"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/workflow"
	"github.com/go-jose/go-jose/v4"
)

// workloadPort checks the attempt's lifecycle before issuing an external identity.
type workloadPort struct {
	*authstore.Vault
	server *server
	issuer string
}

func (p *workloadPort) IssueIdentityToken(ctx context.Context, job access.Job, audience string, now time.Time) (string, time.Time, error) {
	attempt, err := p.server.engine.GetJobRun(ctx, job.Execution)
	if err != nil {
		return "", time.Time{}, err
	}
	if attempt.Status.State != workflow.JobRunRunning && attempt.Status.State != workflow.JobRunInterrupting {
		return "", time.Time{}, api.Refuse(api.Forbidden, "identity tokens require a running job")
	}
	return p.Vault.IssueIdentityToken(ctx, p.issuer, jobIdentity(attempt), audience, now)
}

func (p *workloadPort) JWKS(ctx context.Context) (jose.JSONWebKeySet, error) {
	return p.Vault.WorkloadJWKS(ctx)
}
