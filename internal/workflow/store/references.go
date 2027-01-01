package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"code.kilantis.com/ordos/internal/workflow"
)

// checkDestinations runs under the write transaction, so a concurrent deletion
// cannot invalidate references between validation and publication.
func (s *Store[J]) checkDestinations(ctx context.Context, tx *sql.Tx, id string, spec workflow.Spec[J]) error {
	for _, step := range spec.Steps {
		for i, transition := range step.Transitions {
			if transition.Workflow == "" || transition.Workflow == id {
				continue
			}
			var encoded string
			err := tx.QueryRowContext(ctx, "SELECT spec FROM "+s.tables.workflows+" WHERE id = ?", transition.Workflow).Scan(&encoded)
			field := fmt.Sprintf("steps.%s.transitions[%d]", step.Name, i)
			if errors.Is(err, sql.ErrNoRows) {
				return referenceFault(field+".workflow", "a declared destination workflow", transition.Workflow)
			}
			if err != nil {
				return fmt.Errorf("reading destination workflow %s: %w", transition.Workflow, err)
			}
			if transition.Step == "" {
				continue
			}
			destination, err := readJSON[workflow.Spec[J]](encoded)
			if err != nil {
				return err
			}
			if !hasStep(destination, transition.Step) {
				return referenceFault(field+".step", "a declared destination step", transition.Step)
			}
		}
	}
	return nil
}

// checkDependents protects published definitions and transitions from unfinished
// runs. Trials depend on no published definition.
// Nil replacement means deletion; otherwise only removed target steps are refused.
func (s *Store[J]) checkDependents(ctx context.Context, tx *sql.Tx, id string, replacement *workflow.Spec[J]) error {
	if replacement == nil {
		var exists bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+s.tables.runs+" WHERE workflow = ? AND NOT "+onTrial("")+" AND state IN ('queued', 'running', 'paused'))", id).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return referenceFault("id", "a workflow without unfinished runs", id)
		}
	}
	rows, err := tx.QueryContext(ctx,
		"SELECT id, spec, 'workflows' FROM "+s.tables.workflows+" WHERE id <> ?"+
			" UNION ALL SELECT id, workflow_spec, 'runs' FROM "+s.tables.runs+" WHERE workflow <> ? AND state IN ('queued', 'running', 'paused')", id, id)
	if err != nil {
		return fmt.Errorf("reading references to workflow %s: %w", id, err)
	}
	defer rows.Close()
	for rows.Next() {
		var owner, encoded, source string
		if err := rows.Scan(&owner, &encoded, &source); err != nil {
			return err
		}
		spec, err := readJSON[workflow.Spec[J]](encoded)
		if err != nil {
			return fmt.Errorf("reading definition %s: %w", owner, err)
		}
		for _, step := range spec.Steps {
			for i, transition := range step.Transitions {
				if transition.Workflow != id {
					continue
				}
				if replacement != nil && (transition.Step == "" || hasStep(*replacement, transition.Step)) {
					continue
				}
				field := fmt.Sprintf("%s.%s.steps.%s.transitions[%d].workflow", source, owner, step.Name, i)
				return referenceFault(field, "a workflow without incoming transitions to the removed destination", id)
			}
		}
	}
	return rows.Err()
}

func hasStep[J any](spec workflow.Spec[J], name string) bool {
	for _, step := range spec.Steps {
		if step.Name == name {
			return true
		}
	}
	return false
}

func referenceFault(field, want, got string) error {
	return &workflow.Refusal{Faults: []workflow.Fault{{Field: field, Want: want, Got: fmt.Sprintf("%q", got)}}}
}

func (s *Store[J]) checkRevision(ctx context.Context, tx *sql.Tx, id string, expected int64) error {
	var revision int64
	err := tx.QueryRowContext(ctx, "SELECT revision FROM "+s.tables.workflows+" WHERE id = ?", id).Scan(&revision)
	if errors.Is(err, sql.ErrNoRows) {
		return workflow.ErrNoWorkflow
	}
	if err != nil {
		return fmt.Errorf("reading workflow %s revision: %w", id, err)
	}
	if revision != expected {
		return workflow.ErrWorkflowChanged
	}
	return nil
}
