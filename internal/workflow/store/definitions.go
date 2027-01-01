package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/workflow"
)

// CreateWorkflow inserts revision one without replacing an existing definition.
func (s *Store[J]) CreateWorkflow(ctx context.Context, id string, spec workflow.Spec[J]) error {
	encoded, err := writeJSON(spec)
	if err != nil {
		return fmt.Errorf("writing the workflow %s: %w", id, err)
	}
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		if err := s.checkDestinations(ctx, tx, id, spec); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx,
			"INSERT INTO "+s.tables.workflows+" (id, spec) VALUES (?, ?)",
			id, encoded)
		if db.ConflictOf(err) == db.UniqueConflict {
			return workflow.ErrWorkflowExists
		}
		if err != nil {
			return fmt.Errorf("writing the workflow %s: %w", id, err)
		}
		if err := s.checkConcurrencyLimits(ctx, tx); err != nil {
			return err
		}
		return s.checkDefinitions(ctx, tx)
	})
}

// UpdateWorkflow preserves pause status and rejects a concurrent publication.
func (s *Store[J]) UpdateWorkflow(ctx context.Context, id string, expectedRevision int64, spec workflow.Spec[J]) error {
	encoded, err := writeJSON(spec)
	if err != nil {
		return fmt.Errorf("writing workflow %s: %w", id, err)
	}
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		if err := s.checkRevision(ctx, tx, id, expectedRevision); err != nil {
			return err
		}
		if err := s.checkDestinations(ctx, tx, id, spec); err != nil {
			return err
		}
		if err := s.checkDependents(ctx, tx, id, &spec); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx,
			"UPDATE "+s.tables.workflows+" SET spec = ?, revision = revision + 1 WHERE id = ? AND revision = ?",
			encoded, id, expectedRevision)
		if err != nil {
			return fmt.Errorf("updating workflow %s: %w", id, err)
		}
		if err := s.checkConcurrencyLimits(ctx, tx); err != nil {
			return err
		}
		return s.checkDefinitions(ctx, tx)
	})
}

// DeleteWorkflow deletes a definition or returns ErrNoWorkflow if absent.
func (s *Store[J]) DeleteWorkflow(ctx context.Context, id string, expectedRevision int64) error {
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		if err := s.checkRevision(ctx, tx, id, expectedRevision); err != nil {
			return err
		}
		if err := s.checkDependents(ctx, tx, id, nil); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, "DELETE FROM "+s.tables.workflows+" WHERE id = ? AND revision = ?", id, expectedRevision)
		if db.ConflictOf(err) == db.ForeignKeyConflict {
			return referenceFault("id", "a workflow without dependent declarations", id)
		}
		if err != nil {
			return fmt.Errorf("deleting workflow %s: %w", id, err)
		}
		deleted, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("checking deletion of workflow %s: %w", id, err)
		}
		if deleted == 0 {
			return workflow.ErrNoWorkflow
		}
		return s.checkDefinitions(ctx, tx)
	})
}

// GetWorkflow loads a definition and status or returns ErrNoWorkflow. It reads
// the definitions version in the same transaction, so the version contains the
// definition returned.
func (s *Store[J]) GetWorkflow(ctx context.Context, id string) (workflow.Workflow[J], error) {
	var definition workflow.Workflow[J]
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		row := tx.QueryRowContext(ctx,
			"SELECT id, revision, spec, paused, reserved FROM "+s.tables.workflows+" WHERE id = ?", id)
		loaded, err := scanWorkflow[J](row)
		if errors.Is(err, sql.ErrNoRows) {
			return workflow.ErrNoWorkflow
		}
		if err != nil {
			return fmt.Errorf("reading the workflow %s: %w", id, err)
		}
		if !loaded.Reserved && s.definitionsVersion != nil {
			loaded.DefinitionsVersion, err = s.definitionsVersion(ctx, tx)
			if err != nil {
				return fmt.Errorf("reading the definitions version of the workflow %s: %w", id, err)
			}
		}
		definition = loaded
		return nil
	})
	if err != nil {
		return workflow.Workflow[J]{}, err
	}
	return definition, nil
}

// ListWorkflows returns definitions in original insertion order.
func (s *Store[J]) ListWorkflows(ctx context.Context, q workflow.WorkflowQuery) (workflow.Page[workflow.Workflow[J]], error) {
	if err := checkLimit(q.Limit); err != nil {
		return workflow.Page[workflow.Workflow[J]]{}, err
	}
	from, err := after(q.Cursor)
	if err != nil {
		return workflow.Page[workflow.Workflow[J]]{}, err
	}
	query := "SELECT rowid, id, revision, spec, paused, reserved FROM " + s.tables.workflows + " WHERE rowid > ?"
	values := []any{from}
	if len(q.IDs) > 0 {
		query += " AND id IN (" + placeholders(len(q.IDs)) + ")"
		for _, id := range q.IDs {
			values = append(values, id)
		}
	}
	query += " ORDER BY rowid LIMIT ?"
	values = append(values, q.Limit+1)

	var page workflow.Page[workflow.Workflow[J]]
	err = s.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, query, values...)
		if err != nil {
			return fmt.Errorf("reading the workflows: %w", err)
		}
		defer rows.Close()

		page.Items = nil
		var last int64
		for rows.Next() {
			if len(page.Items) == q.Limit {
				page.Next = strconv.FormatInt(last, 10)
				return nil
			}
			var row int64
			var revision int64
			var id, spec string
			var paused, reserved bool
			if err := rows.Scan(&row, &id, &revision, &spec, &paused, &reserved); err != nil {
				return fmt.Errorf("reading a workflow: %w", err)
			}
			definition, err := makeWorkflow[J](id, revision, spec, paused, reserved)
			if err != nil {
				return err
			}
			page.Items = append(page.Items, definition)
			last = row
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("reading the workflows: %w", err)
		}
		return nil
	})
	if err != nil {
		return workflow.Page[workflow.Workflow[J]]{}, err
	}
	return page, nil
}

// SetWorkflowPaused updates pause status or returns ErrNoWorkflow.
func (s *Store[J]) SetWorkflowPaused(ctx context.Context, id string, paused bool, at time.Time) error {
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx,
			"UPDATE "+s.tables.workflows+" SET paused = ? WHERE id = ?", paused, id)
		if err != nil {
			return fmt.Errorf("updating pause status for workflow %s: %w", id, err)
		}
		updated, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("checking pause update for workflow %s: %w", id, err)
		}
		if updated == 0 {
			return workflow.ErrNoWorkflow
		}
		return s.refreshPausedTimings(ctx, tx, id, at)
	})
}

// scanWorkflow reads one row as a workflow.
func scanWorkflow[J any](row interface{ Scan(...any) error }) (workflow.Workflow[J], error) {
	var id, spec string
	var revision int64
	var paused, reserved bool
	if err := row.Scan(&id, &revision, &spec, &paused, &reserved); err != nil {
		return workflow.Workflow[J]{}, err
	}
	return makeWorkflow[J](id, revision, spec, paused, reserved)
}

// makeWorkflow decodes a definition and combines it with the status columns.
func makeWorkflow[J any](id string, revision int64, spec string, paused, reserved bool) (workflow.Workflow[J], error) {
	definition, err := readJSON[workflow.Spec[J]](spec)
	if err != nil {
		return workflow.Workflow[J]{}, fmt.Errorf("the workflow %s: %w", id, err)
	}
	return workflow.Workflow[J]{
		ID:       id,
		Revision: revision,
		Spec:     definition,
		Status:   workflow.WorkflowStatus{Paused: paused},
		Reserved: reserved,
	}, nil
}

// PutReservedWorkflow publishes a definition the server owns. Revisions advance
// only when the specification changes, so a restart with the same definition
// leaves existing runs and their snapshots untouched.
//
// If an operator workflow already uses this ID, publication fails to avoid
// replacing a workflow ordos may be running.
func (s *Store[J]) PutReservedWorkflow(ctx context.Context, id string, spec workflow.Spec[J]) error {
	encoded, err := writeJSON(spec)
	if err != nil {
		return fmt.Errorf("writing the reserved workflow %s: %w", id, err)
	}
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		var reserved bool
		err := tx.QueryRowContext(ctx, "SELECT reserved FROM "+s.tables.workflows+" WHERE id = ?", id).Scan(&reserved)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("reading the workflow %s: %w", id, err)
		}
		if err == nil && !reserved {
			return fmt.Errorf("the workflow %s is published by an operator and cannot become reserved", id)
		}
		if err := s.checkDestinations(ctx, tx, id, spec); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx,
			"INSERT INTO "+s.tables.workflows+" (id, spec, reserved) VALUES (?, ?, 1)"+
				" ON CONFLICT(id) DO UPDATE SET spec = excluded.spec, revision = revision + 1 WHERE spec <> excluded.spec",
			id, encoded)
		if err != nil {
			return fmt.Errorf("writing the reserved workflow %s: %w", id, err)
		}
		if err := s.checkConcurrencyLimits(ctx, tx); err != nil {
			return err
		}
		return s.checkDefinitions(ctx, tx)
	})
}
