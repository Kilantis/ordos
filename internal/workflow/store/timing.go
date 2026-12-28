package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"code.kilantis.com/ordos/internal/workflow"
)

// GetRunTiming projects durable counters to at without writing on every sweep.
func (s *Store[J]) GetRunTiming(ctx context.Context, id string, at time.Time) (workflow.RunTiming, error) {
	var timing workflow.RunTiming
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		var err error
		timing, err = s.readRunTiming(ctx, tx, id)
		if err != nil {
			return err
		}
		timing.Elapse(at)
		return nil
	})
	return timing, err
}

func (s *Store[J]) readRunTiming(ctx context.Context, tx *sql.Tx, id string) (workflow.RunTiming, error) {
	var encoded string
	err := tx.QueryRowContext(ctx, "SELECT COALESCE(t.value, '{}') FROM "+s.tables.runs+
		" r LEFT JOIN "+s.tables.runTiming+" t ON t.run = r.id WHERE r.id = ?", id).Scan(&encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return workflow.RunTiming{}, workflow.ErrNoRun
	}
	if err != nil {
		return workflow.RunTiming{}, err
	}
	return readJSON[workflow.RunTiming](encoded)
}

// refreshRunTiming follows the state mutation in its transaction. The previous
// activity interval ends at the same instant that the new one is established.
func (s *Store[J]) refreshRunTiming(ctx context.Context, tx *sql.Tx, id string, at time.Time) error {
	timing, err := s.readRunTiming(ctx, tx, id)
	if err != nil {
		return err
	}
	var state workflow.RunState
	var entry int
	var paused bool
	err = tx.QueryRowContext(ctx, "SELECT r.state, r.step_entry, COALESCE(w.paused, 0) AND NOT "+onTrial("r")+" OR "+
		"(COALESCE(w.reserved, 0) = 0 AND COALESCE((SELECT value = 'true' FROM "+s.tables.engineState+" WHERE name = 'paused'), 0)) "+
		"FROM "+s.tables.runs+" r LEFT JOIN "+s.tables.workflows+" w ON w.id = r.workflow WHERE r.id = ?", id).
		Scan(&state, &entry, &paused)
	if errors.Is(err, sql.ErrNoRows) {
		return workflow.ErrNoRun
	}
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, "SELECT state, started_at, start_not_before FROM "+s.tables.jobRuns+
		" WHERE run = ? AND step_entry = ? AND state IN ('queued', 'running', 'interrupting')", id, entry)
	if err != nil {
		return err
	}
	var attempts []workflow.JobRunStatus
	for rows.Next() {
		var status workflow.JobRunStatus
		var started sql.NullString
		var notBefore string
		if err := rows.Scan(&status.State, &started, &notBefore); err != nil {
			rows.Close()
			return err
		}
		status.StartedAt, err = parseNullableTime(started)
		if err != nil {
			rows.Close()
			return err
		}
		status.StartNotBefore, err = parseTime(notBefore)
		if err != nil {
			rows.Close()
			return err
		}
		attempts = append(attempts, status)
	}
	err = errors.Join(rows.Err(), rows.Close())
	if err != nil {
		return err
	}
	timing.Refresh(at, state, entry, paused, attempts)
	encoded, err := writeJSON(timing)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO "+s.tables.runTiming+" (run, value) VALUES (?, ?) "+
		"ON CONFLICT(run) DO UPDATE SET value = excluded.value", id, encoded)
	return err
}

func (s *Store[J]) refreshAttemptTiming(ctx context.Context, tx *sql.Tx, id string, at time.Time) error {
	var run string
	if err := tx.QueryRowContext(ctx, "SELECT run FROM "+s.tables.jobRuns+" WHERE id = ?", id).Scan(&run); err != nil {
		return err
	}
	return s.refreshRunTiming(ctx, tx, run, at)
}

func (s *Store[J]) refreshPausedTimings(ctx context.Context, tx *sql.Tx, workflowID string, at time.Time) error {
	query := "SELECT id FROM " + s.tables.runs + " WHERE state IN ('running', 'paused')"
	var args []any
	if workflowID != "" {
		query += " AND workflow = ?"
		args = append(args, workflowID)
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = errors.Join(rows.Err(), rows.Close())
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.refreshRunTiming(ctx, tx, id, at); err != nil {
			return err
		}
	}
	return nil
}
