package store

import (
	"context"
	"database/sql"
	"errors"

	"code.kilantis.com/ordos/internal/workflow"
)

// runCapacitySQL uses the candidate run r and its published workflow w.
// Paused runs count only after they started. Group membership remains captured
// by each run; a group no longer declared keeps its captured limit. Trials are
// neither limited nor counted: only the project's capacity bounds them.
func (s *Store[J]) runCapacitySQL() string {
	workflowLimit := "COALESCE(json_extract(w.spec, '$.MaxConcurrentRuns'), 0)"
	groupLimit := "COALESCE((SELECT json_extract(g.spec, '$.MaxConcurrentGroupRuns') FROM " + s.tables.workflows + " g" +
		" WHERE COALESCE(NULLIF(json_extract(g.spec, '$.ConcurrencyGroup'), ''), g.id) = r.group_name LIMIT 1)," +
		" json_extract(r.workflow_spec, '$.MaxConcurrentGroupRuns'), 0)"
	active := " AND active.started_at IS NOT NULL AND active.state IN ('running', 'paused') AND NOT " + onTrial("active")
	return "(" + onTrial("r") + " OR (" + workflowLimit + " = 0 OR (SELECT COUNT(*) FROM " + s.tables.runs +
		" active WHERE active.workflow = r.workflow" + active + ") < " + workflowLimit + ") AND (" +
		groupLimit + " = 0 OR (SELECT COUNT(*) FROM " + s.tables.runs +
		" active WHERE active.group_name = r.group_name" + active + ") < " + groupLimit + "))"
}

// The write transaction serializes this check with other starts and completions.
func (s *Store[J]) checkRunCapacity(ctx context.Context, tx *sql.Tx, id string) error {
	var state workflow.RunState
	var available bool
	err := tx.QueryRowContext(ctx, "SELECT r.state, "+s.runCapacitySQL()+" FROM "+s.tables.runs+
		" r LEFT JOIN "+s.tables.workflows+" w ON w.id = r.workflow WHERE r.id = ?", id).Scan(&state, &available)
	if errors.Is(err, sql.ErrNoRows) {
		return workflow.ErrNoRun
	}
	if err != nil {
		return err
	}
	if state != workflow.RunQueued {
		return workflow.ErrRunLeftQueue
	}
	if !available {
		return workflow.ErrRunLimitReached
	}
	return nil
}

func (s *Store[J]) checkConcurrencyLimits(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, "SELECT id, spec FROM "+s.tables.workflows)
	if err != nil {
		return err
	}
	defer rows.Close()
	definitions := make(map[string]workflow.Spec[J])
	for rows.Next() {
		var id, encoded string
		if err := rows.Scan(&id, &encoded); err != nil {
			return err
		}
		spec, err := readJSON[workflow.Spec[J]](encoded)
		if err != nil {
			return err
		}
		definitions[id] = spec
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return workflow.CheckConcurrencyLimits(definitions)
}
