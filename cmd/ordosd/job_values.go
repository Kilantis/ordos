package main

import (
	"context"
	"slices"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/workflow"
)

func (p *jobsPort) ReadSecret(ctx context.Context, executionID, name string) (string, error) {
	return p.readValue(ctx, executionID, "secret", name, definitions.Job.SecretNames, func(values attemptValues) map[string]string { return values.Secrets })
}

func (p *jobsPort) ReadParameter(ctx context.Context, executionID, name string) (string, error) {
	return p.readValue(ctx, executionID, "parameter", name, definitions.Job.ParameterNames, func(values attemptValues) map[string]string { return values.Parameters })
}

func (p *jobsPort) ReadVariable(ctx context.Context, executionID, name string) (string, error) {
	return p.readValue(ctx, executionID, "variable", name, definitions.Job.VariableNames, func(values attemptValues) map[string]string { return values.Variables })
}

// readValue gives a running job a value its declaration names.
func (p *jobsPort) readValue(ctx context.Context, executionID, noun, name string, declared func(definitions.Job) []string, from func(attemptValues) map[string]string) (string, error) {
	attempt, err := p.server.engine.GetJobRun(ctx, executionID)
	if err != nil {
		return "", err
	}
	if attempt.Status.State != workflow.JobRunRunning && attempt.Status.State != workflow.JobRunInterrupting {
		return "", api.Refusef(api.Forbidden, "a %s requires a running job", noun)
	}
	if !slices.Contains(declared(attempt.Spec.Job), name) {
		return "", api.Refusef(api.Forbidden, "%s is not authorized for this job", noun)
	}
	values, err := p.server.launcher.attemptValues(executionID, attempt.Spec.Job)
	if err != nil {
		return "", err
	}
	value, found := from(values)[name]
	if !found {
		return "", api.Refusef(api.NotFound, "%s is unavailable", noun)
	}
	return value, nil
}
