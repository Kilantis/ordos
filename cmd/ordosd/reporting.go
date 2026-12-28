package main

import (
	"context"
	"errors"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/execution"
	executionstore "code.kilantis.com/ordos/internal/execution/store"
	"code.kilantis.com/ordos/internal/workflow"
)

type modelPricesPort struct{ store *executionstore.Store }

func (p *modelPricesPort) PutModelPrice(ctx context.Context, price execution.ModelPrice, allowMissing bool) error {
	return priceError(p.store.PutModelPrice(ctx, price, allowMissing))
}
func (p *modelPricesPort) GetModelPrice(ctx context.Context, model string) (execution.ModelPrice, error) {
	price, err := p.store.GetModelPrice(ctx, model)
	return price, priceError(err)
}
func (p *modelPricesPort) DeleteModelPrice(ctx context.Context, model string) error {
	return priceError(p.store.DeleteModelPrice(ctx, model))
}
func (p *modelPricesPort) ListModelPrices(ctx context.Context, after string, limit int) ([]execution.ModelPrice, error) {
	return p.store.ListModelPrices(ctx, after, limit)
}
func priceError(err error) error {
	if errors.Is(err, executionstore.ErrNoModelPrice) {
		return api.Refuse(api.NotFound, "model tariff not found")
	}
	return err
}

type executionsPort struct{ server *server }

func (p *executionsPort) GetExecution(ctx context.Context, id string) (api.Execution, error) {
	attempt, err := p.server.engine.GetJobRun(ctx, id)
	if err != nil {
		return api.Execution{}, err
	}
	subject, err := subjectOf(ctx, p.server.engine, attempt.Spec)
	if err != nil {
		return api.Execution{}, err
	}
	item := api.Execution{
		Attempt: api.Attempt{
			ID:             attempt.ID,
			Step:           attempt.Spec.StepName,
			StepEntry:      attempt.Spec.StepEntry,
			Job:            attempt.Spec.JobName,
			Number:         attempt.Spec.Attempt,
			State:          string(attempt.Status.State),
			Slot:           attempt.Status.Slot,
			StateSince:     attempt.Status.StateSince,
			StartNotBefore: attempt.Status.StartNotBefore,
			StartedAt:      attempt.Status.StartedAt,
			EndedAt:        attempt.Status.EndedAt,
		},
		Trial:    attempt.Spec.Element.Type == workflow.TrialElementType,
		Run:      attempt.Spec.RunID,
		Workflow: attempt.Spec.WorkflowID,
		Element:  api.Element{Type: subject.Type, ID: subject.ID},
		Image:    attempt.Spec.Job.Image,
		Access:   attempt.Spec.Job.ContextAccess(),
		Commands: attempt.Spec.Job.Commands,
	}
	result := attempt.Status.Result
	if result.Action != "" || result.OutputContent != "" || result.Failure.Kind != "" || result.Detail != "" {
		item.Result = &api.Result{Action: result.Action, Output: result.OutputContent, Failure: string(result.Failure.Kind), ExitCode: result.Failure.ExitCode, Detail: result.Detail}
	}
	return item, nil
}
