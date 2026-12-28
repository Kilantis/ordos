package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"code.kilantis.com/ordos/internal/workflow"
)

// ListStartableRuns returns queued trials and runs of unpaused workflows in
// effective-arrival order, breaking ties by insertion order. Filter eligibility before the limit so
// paused work and occupied groups cannot consume the entire candidate page.
//
// The stored effective-arrival key includes the workflow's priority offset,
// so indexed ordering needs no per-round recalculation.
func (s *Store[J]) ListStartableRuns(ctx context.Context, at time.Time, limit int) ([]workflow.Run, error) {
	return s.listStartableRuns(ctx, at, limit, false)
}

// ListStartableReservedRuns selects the same eligible runs for reserved
// workflows, which the ordinary lane excludes.
func (s *Store[J]) ListStartableReservedRuns(ctx context.Context, at time.Time, limit int) ([]workflow.Run, error) {
	return s.listStartableRuns(ctx, at, limit, true)
}

func (s *Store[J]) listStartableRuns(ctx context.Context, _ time.Time, limit int, reserved bool) ([]workflow.Run, error) {
	if err := checkLimit(limit); err != nil {
		return nil, err
	}
	lane := " AND COALESCE(w.reserved, 0) = 0"
	if reserved {
		lane = " AND w.reserved = 1"
	}
	var eligible []workflow.Run
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx,
			"SELECT "+prefix(runColumns, "r")+" FROM "+s.tables.runs+" r"+
				" LEFT JOIN "+s.tables.workflows+" w ON w.id = r.workflow"+
				" WHERE r.state = ? AND ("+onTrial("r")+" OR w.paused = 0) AND r.pending_end IS NULL"+lane+
				" AND NOT EXISTS (SELECT 1 FROM "+s.tables.runs+" active"+
				" WHERE active.lock = r.group_name || '|' || r.element_type || '/' || r.element_id"+
				" AND active.state IN ('running', 'paused'))"+
				" AND "+s.runCapacitySQL()+
				" ORDER BY r.effective_arrival, r.rowid LIMIT ?",
			string(workflow.RunQueued), limit)
		if err != nil {
			return fmt.Errorf("reading the runs that could start: %w", err)
		}
		defer rows.Close()

		eligible = nil
		for rows.Next() {
			run, err := scanRun(rows)
			if err != nil {
				return fmt.Errorf("reading a run that could start: %w", err)
			}
			eligible = append(eligible, run)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("reading the runs that could start: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return eligible, nil
}

// ListStartableJobRuns returns queued attempts whose backoff has elapsed, from
// running trials and runs of unpaused workflows. It orders by parent effective arrival,
// then attempt insertion. The scheduler queries these before starting new runs.
// Eligibility filters precede the limit to avoid wasting available capacity.
func (s *Store[J]) ListStartableJobRuns(ctx context.Context, at time.Time, limit int) ([]workflow.JobRun[J], error) {
	return s.listStartableJobRuns(ctx, at, limit, false)
}

// ListStartableReservedJobRuns selects the same eligible attempts for reserved
// workflows, which the ordinary lane excludes.
func (s *Store[J]) ListStartableReservedJobRuns(ctx context.Context, at time.Time, limit int) ([]workflow.JobRun[J], error) {
	return s.listStartableJobRuns(ctx, at, limit, true)
}

func (s *Store[J]) listStartableJobRuns(ctx context.Context, at time.Time, limit int, reserved bool) ([]workflow.JobRun[J], error) {
	if err := checkLimit(limit); err != nil {
		return nil, err
	}
	lane := " AND COALESCE(w.reserved, 0) = 0"
	if reserved {
		lane = " AND w.reserved = 1"
	}
	var eligible []workflow.JobRun[J]
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx,
			"SELECT "+prefix(jobRunColumns, "j")+" FROM "+s.tables.jobRuns+" j"+
				" JOIN "+s.tables.runs+" r ON r.id = j.run"+
				" LEFT JOIN "+s.tables.workflows+" w ON w.id = r.workflow"+
				" WHERE j.state = ? AND r.state = ? AND ("+onTrial("r")+" OR w.paused = 0) AND r.pending_end IS NULL"+lane+
				" AND j.start_not_before <= ?"+
				" ORDER BY r.effective_arrival, j.rowid LIMIT ?",
			string(workflow.JobRunQueued), string(workflow.RunRunning), formatTime(at), limit)
		if err != nil {
			return fmt.Errorf("reading the job runs that could start: %w", err)
		}
		defer rows.Close()

		eligible = nil
		for rows.Next() {
			attempt, err := scanJobRun[J](rows)
			if err != nil {
				return fmt.Errorf("reading a job run that could start: %w", err)
			}
			eligible = append(eligible, attempt)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("reading the job runs that could start: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return eligible, nil
}

// ListTakenSlots returns occupied slots. Terminal states release occupancy while
// retaining historical slot numbers, so the query filters by attempt state.
func (s *Store[J]) ListTakenSlots(ctx context.Context) ([]int, error) {
	var slots []int
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx,
			"SELECT slot FROM "+s.tables.jobRuns+" WHERE slot IS NOT NULL AND state IN ("+
				placeholders(len(holdingSlot))+")", states(holdingSlot)...)
		if err != nil {
			return fmt.Errorf("listing occupied slots: %w", err)
		}
		defer rows.Close()

		slots = nil
		for rows.Next() {
			var slot int
			if err := rows.Scan(&slot); err != nil {
				return fmt.Errorf("scanning occupied slot: %w", err)
			}
			slots = append(slots, slot)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("listing occupied slots: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return slots, nil
}

// CountRuns counts requested states, omitting states with no matching runs.
func (s *Store[J]) CountRuns(ctx context.Context, wanted []workflow.RunState) (map[workflow.RunState]int, error) {
	counts := make(map[workflow.RunState]int, len(wanted))
	if len(wanted) == 0 {
		return counts, nil
	}
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx,
			"SELECT state, count(*) FROM "+s.tables.runs+" WHERE state IN ("+
				placeholders(len(wanted))+") GROUP BY state", states(wanted)...)
		if err != nil {
			return fmt.Errorf("counting the runs: %w", err)
		}
		defer rows.Close()

		clear(counts)
		for rows.Next() {
			var state string
			var count int
			if err := rows.Scan(&state, &count); err != nil {
				return fmt.Errorf("counting the runs: %w", err)
			}
			counts[workflow.RunState(state)] = count
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("counting the runs: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return counts, nil
}

// IsReservedRun reports whether a run's workflow belongs to the server.
// A run whose definition has since been deleted is not reserved.
func (s *Store[J]) IsReservedRun(ctx context.Context, id string) (bool, error) {
	var reserved bool
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx,
			"SELECT COALESCE(w.reserved, 0) FROM "+s.tables.runs+" r"+
				" LEFT JOIN "+s.tables.workflows+" w ON w.id = r.workflow WHERE r.id = ?", id).Scan(&reserved)
		if errors.Is(err, sql.ErrNoRows) {
			reserved = false
			return nil
		}
		return err
	})
	if err != nil {
		return false, fmt.Errorf("reading whether the run %s is reserved: %w", id, err)
	}
	return reserved, nil
}

// onTrial tells trials from the runs of published workflows in SQL. The table
// is the alias of the runs, or empty when the statement reads no other table.
func onTrial(table string) string {
	if table != "" {
		table += "."
	}
	return table + "element_type = '" + workflow.TrialElementType + "'"
}
