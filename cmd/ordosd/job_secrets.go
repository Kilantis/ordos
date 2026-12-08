package main

import (
	"context"
	"slices"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/workflow"
)

func (p *jobsPort) ReadSecret(ctx context.Context, executionID, name string) (string, error) {
	attempt, err := p.server.engine.GetJobRun(ctx, executionID)
	if err != nil {
		return "", err
	}
	if attempt.Status.State != workflow.JobRunRunning && attempt.Status.State != workflow.JobRunInterrupting {
		return "", api.Refuse(api.Forbidden, "secrets require a running job")
	}
	if !slices.Contains(attempt.Spec.Job.SecretNames(), name) {
		return "", api.Refuse(api.Forbidden, "secret is not authorized for this job")
	}
	captured, err := p.server.launcher.attemptValues(executionID, attempt.Spec.Job)
	if err != nil {
		return "", err
	}
	value, found := captured.Secrets[name]
	if !found {
		return "", api.Refuse(api.NotFound, "secret is unavailable")
	}
	return value, nil
}

// ReadVariable permits version variables and project variables declared by the job.
func (p *jobsPort) ReadVariable(ctx context.Context, executionID, name string) (string, error) {
	attempt, err := p.server.engine.GetJobRun(ctx, executionID)
	if err != nil {
		return "", err
	}
	if attempt.Status.State != workflow.JobRunRunning && attempt.Status.State != workflow.JobRunInterrupting {
		return "", api.Refuse(api.Forbidden, "variables require a running job")
	}
	if _, versioned := attempt.Spec.Job.VersionVariables[name]; !versioned && !slices.Contains(attempt.Spec.Job.VariableNames(), name) {
		return "", api.Refuse(api.Forbidden, "variable is not authorized for this job")
	}
	captured, err := p.server.launcher.attemptValues(executionID, attempt.Spec.Job)
	if err != nil {
		return "", err
	}
	value, found := captured.Variables[name]
	if !found {
		return "", api.Refuse(api.NotFound, "variable is unavailable")
	}
	return value, nil
}
