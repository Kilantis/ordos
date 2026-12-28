package main

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/execution/protocol"
	executionstore "code.kilantis.com/ordos/internal/execution/store"
	"code.kilantis.com/ordos/internal/workflow"
)

// IdentifyJob trusts the token for its execution alone: the attempt says which
// job of which workflow it is.
func (p *jobsPort) IdentifyJob(ctx context.Context, job access.Job) (access.Caller, error) {
	var caller access.Caller
	err := p.server.database.Read(ctx, func(tx *sql.Tx) error {
		attempt, err := p.server.workflows.GetJobRunTx(ctx, tx, job.Execution)
		if err != nil {
			return err
		}
		if attempt.Status.State.IsTerminal() {
			return errJobEnded
		}
		identity := jobIdentity(attempt)
		caller = access.Caller{ID: access.WorkflowPrincipal(identity.Workflow, identity.Name), Proof: access.ByJobToken, Job: identity}
		caller.Roles, caller.Grants, err = p.server.identities.JobGrantsTx(ctx, tx, identity.Workflow, identity.Name)
		return err
	})
	return caller, err
}

// jobIdentity is what the token of an attempt says.
func jobIdentity(attempt workflow.JobRun[definitions.Job]) access.Job {
	spec := attempt.Spec
	return access.Job{Execution: attempt.ID, Run: spec.RunID, Workflow: spec.WorkflowID, Element: spec.Element.String(), Step: spec.StepName, Name: spec.JobName}
}

func (p *jobsPort) RecordCall(ctx context.Context, job access.Job, call activity.Call) error {
	return p.server.activity.Add(ctx, standardCaller(job, nil), call)
}

// standardCaller attributes a request on the standard API to its job.
func standardCaller(job access.Job, group *activity.Group) activity.Caller {
	return activity.Caller{RunID: job.Run, JobRunID: job.Execution, API: activity.Standard, Group: group}
}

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
	token, err := p.server.launcher.signer.Issue(jobIdentity(attempt), at)
	if err != nil {
		return protocol.JobToken{}, err
	}
	return protocol.JobToken{Token: token, ExpiresAt: time.Unix(at.Add(access.JobTokenLifetime).Unix(), 0)}, nil
}
