package main

import (
	"context"
	"errors"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/execution/protocol"
	executionstore "code.kilantis.com/ordos/internal/execution/store"
	"code.kilantis.com/ordos/internal/workflow"
)

type usagePort struct{ server *server }

func (p *usagePort) RecordUsage(ctx context.Context, executionID string, report protocol.UsageReport) ([]string, error) {
	attempt, err := p.server.engine.GetJobRun(ctx, executionID)
	if err != nil {
		return nil, err
	}
	accepting := attempt.Status.State == workflow.JobRunRunning || attempt.Status.State == workflow.JobRunInterrupting
	err = p.server.executions.RecordUsage(ctx, executionID, report, accepting, p.server.operational().UsageMaxAttemptMiB<<20)
	if errors.Is(err, executionstore.ErrUsageConflict) || errors.Is(err, executionstore.ErrUsageClosed) || errors.Is(err, executionstore.ErrUsageFull) {
		return nil, api.Refuse(api.Conflict, err.Error())
	}
	if err != nil {
		return nil, err
	}
	return p.server.counterWarnings(ctx, attempt.Spec.Element.Type, report)
}
func (p *usagePort) ListUsage(ctx context.Context, executionID string, after int64, limit int) ([]protocol.UsageReport, int64, error) {
	if _, err := p.server.engine.GetJobRun(ctx, executionID); err != nil {
		return nil, after, err
	}
	return p.server.executions.ListUsage(ctx, executionID, after, limit)
}
