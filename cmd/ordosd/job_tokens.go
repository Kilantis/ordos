package main

import (
	"context"
	"errors"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/execution/protocol"
	executionstore "code.kilantis.com/ordos/internal/execution/store"
)

func (p *jobsPort) RenewToken(ctx context.Context, executionID, refreshToken string) (protocol.JobToken, error) {
	at := time.Now().UTC()
	if err := p.server.executions.RenewRefresh(ctx, executionID, refreshToken, at); err != nil {
		if errors.Is(err, executionstore.ErrRefreshRefused) {
			return protocol.JobToken{}, api.Refuse(api.Forbidden, "job credential renewal refused")
		}
		return protocol.JobToken{}, err
	}
	attempt, err := p.server.engine.GetJobRun(ctx, executionID)
	if err != nil {
		return protocol.JobToken{}, err
	}
	spec := attempt.Spec
	token, err := p.server.launcher.signer.Issue(access.Job{
		Execution: executionID, Run: spec.RunID, Workflow: spec.WorkflowID, Element: spec.Element.String(), Step: spec.StepName, Name: spec.JobName,
	}, at)
	if err != nil {
		return protocol.JobToken{}, err
	}
	return protocol.JobToken{Token: token, ExpiresAt: time.Unix(at.Add(access.JobTokenLifetime).Unix(), 0)}, nil
}
