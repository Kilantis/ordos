package workflow

import (
	"context"
	"errors"
	"fmt"
)

// AddWorkflow validates and saves a workflow with a new identifier.
// Invalid definitions are rejected without writing anything.
func (e *Engine[J]) AddWorkflow(ctx context.Context, id string, spec Spec[J]) error {
	if err := e.CheckWorkflow(ctx, id, spec); err != nil {
		return err
	}
	if err := e.store.CreateWorkflow(ctx, id, spec); err != nil {
		if errors.Is(err, ErrWorkflowExists) {
			return &Refusal{Faults: []Fault{{Field: "id", Want: "an unused workflow identifier", Got: quote(id)}}}
		}
		return fmt.Errorf("writing the workflow %s: %w", id, err)
	}
	return nil
}

// UpdateWorkflow validates and replaces an existing workflow definition.
// Existing runs keep the definition captured at creation, including queued runs.
func (e *Engine[J]) UpdateWorkflow(ctx context.Context, id string, expectedRevision int64, spec Spec[J]) error {
	if err := e.CheckWorkflow(ctx, id, spec); err != nil {
		return err
	}
	if err := e.store.UpdateWorkflow(ctx, id, expectedRevision, spec); err != nil {
		return fmt.Errorf("writing the workflow %s: %w", id, err)
	}
	return nil
}

// DeleteWorkflow rejects workflows referenced by another workflow's transition
// or by an unfinished run. Keeping active workflows preserves their operational
// pause controls and their place in scheduler queries.
func (e *Engine[J]) DeleteWorkflow(ctx context.Context, id string, expectedRevision int64) error {
	if err := e.store.DeleteWorkflow(ctx, id, expectedRevision); err != nil {
		return fmt.Errorf("deleting workflow %s: %w", id, err)
	}
	return nil
}

// GetWorkflow returns the workflow with the given identifier.
func (e *Engine[J]) GetWorkflow(ctx context.Context, id string) (Workflow[J], error) {
	definition, err := e.store.GetWorkflow(ctx, id)
	if err != nil {
		return Workflow[J]{}, fmt.Errorf("reading the workflow %s: %w", id, err)
	}
	return definition, nil
}

// GetRunWorkflow returns the definition captured at run creation. Its pause
// status remains operational and reflects the published workflow definition.
func (e *Engine[J]) GetRunWorkflow(ctx context.Context, runID string) (Workflow[J], error) {
	definition, err := e.store.GetRunWorkflow(ctx, runID)
	if err != nil {
		return Workflow[J]{}, fmt.Errorf("reading the definition of run %s: %w", runID, err)
	}
	return definition, nil
}

// ListWorkflows returns a page of published workflow definitions.
func (e *Engine[J]) ListWorkflows(ctx context.Context, q WorkflowQuery) (Page[Workflow[J]], error) {
	if err := checkLimit(q.Limit); err != nil {
		return Page[Workflow[J]]{}, err
	}
	page, err := e.store.ListWorkflows(ctx, q)
	if err != nil {
		return Page[Workflow[J]]{}, fmt.Errorf("reading the workflows: %w", err)
	}
	return page, nil
}

// PauseWorkflow prevents its runs from starting or advancing.
// Running jobs are not interrupted.
func (e *Engine[J]) PauseWorkflow(ctx context.Context, id string) error {
	return e.setWorkflowPaused(ctx, id, true)
}

// ResumeWorkflow allows its runs to start and advance again.
func (e *Engine[J]) ResumeWorkflow(ctx context.Context, id string) error {
	return e.setWorkflowPaused(ctx, id, false)
}

// setWorkflowPaused writes whether a workflow is paused.
func (e *Engine[J]) setWorkflowPaused(ctx context.Context, id string, paused bool) error {
	if err := e.store.SetWorkflowPaused(ctx, id, paused, e.now()); err != nil {
		return fmt.Errorf("updating the pause status of workflow %s: %w", id, err)
	}
	return nil
}
