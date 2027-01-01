package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/workflow"
)

// AppendHistory inserts an event. History is read in insertion order, which may
// differ from event timestamps when concurrent operations record progress.
func (s *Store[J]) AppendHistory(ctx context.Context, runID string, entry workflow.HistoryEntry) error {
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		query := "INSERT INTO " + s.tables.runHistory + " (run, at, kind, step, step_entry, job_run, detail) SELECT ?, ?, ?, ?, ?, ?, ?"
		args := []any{runID, formatTime(entry.At), string(entry.Kind), entry.Step, entry.StepEntry, entry.JobRunID, entry.Detail}
		// A partial stop and its recovery describe the same operator action.
		if entry.Kind == workflow.HistoryStepStopped {
			query += " WHERE NOT EXISTS (SELECT 1 FROM " + s.tables.runHistory + " WHERE run = ? AND kind = ? AND step = ? AND step_entry = ?)"
			args = append(args, runID, string(entry.Kind), entry.Step, entry.StepEntry)
		}
		_, err := tx.ExecContext(ctx, query, args...)
		if err != nil {
			return fmt.Errorf("writing the history of the run %s: %w", runID, err)
		}
		return nil
	})
}

// ListHistory returns a page of history in insertion order.
func (s *Store[J]) ListHistory(ctx context.Context, runID string, q workflow.HistoryQuery) (workflow.Page[workflow.HistoryEntry], error) {
	if err := checkLimit(q.Limit); err != nil {
		return workflow.Page[workflow.HistoryEntry]{}, err
	}
	from, err := after(q.Cursor)
	if err != nil {
		return workflow.Page[workflow.HistoryEntry]{}, err
	}
	where := []string{"run = ?", "rowid > ?"}
	values := []any{runID, from}
	if len(q.Kinds) > 0 {
		where = append(where, "kind IN ("+placeholders(len(q.Kinds))+")")
		values = append(values, states(q.Kinds)...)
	}
	if q.ProblemsOnly {
		where = append(where, "(kind IN ('job-run-retried', 'timeout-hit', 'run-cancelled', 'run-paused', 'step-stopped') OR (kind IN ('job-run-ended', 'run-ended') AND detail != 'succeeded'))")
	}
	query := "SELECT rowid, at, kind, step, step_entry, job_run, detail FROM " + s.tables.runHistory +
		" WHERE " + strings.Join(where, " AND ") + " ORDER BY rowid LIMIT ?"
	values = append(values, q.Limit+1)

	var page workflow.Page[workflow.HistoryEntry]
	err = s.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, query, values...)
		if err != nil {
			return fmt.Errorf("reading the history of the run %s: %w", runID, err)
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
			var entry int
			var at, kind, step, jobRun, detail string
			if err := rows.Scan(&row, &at, &kind, &step, &entry, &jobRun, &detail); err != nil {
				return fmt.Errorf("scanning history entry for run %s: %w", runID, err)
			}
			timestamp, err := parseTime(at)
			if err != nil {
				return fmt.Errorf("the history of the run %s: %w", runID, err)
			}
			page.Items = append(page.Items, workflow.HistoryEntry{
				At:        timestamp,
				Kind:      workflow.HistoryKind(kind),
				Step:      step,
				StepEntry: entry,
				JobRunID:  jobRun,
				Detail:    detail,
			})
			last = row
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("reading the history of the run %s: %w", runID, err)
		}
		return nil
	})
	if err != nil {
		return workflow.Page[workflow.HistoryEntry]{}, err
	}
	return page, nil
}

// pausedName identifies the engine-wide pause setting.
const pausedName = "paused"

// IsPaused returns the persisted engine pause state, defaulting to false when
// the setting has never been written.
func (s *Store[J]) IsPaused(ctx context.Context) (bool, error) {
	var paused bool
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		var value string
		err := tx.QueryRowContext(ctx,
			"SELECT value FROM "+s.tables.engineState+" WHERE name = ?", pausedName).Scan(&value)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("reading engine pause status: %w", err)
		}
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("parsing engine pause status %q: %w", value, err)
		}
		paused = parsed
		return nil
	})
	if err != nil {
		return false, err
	}
	return paused, nil
}

// SetPaused updates the engine-wide pause setting.
func (s *Store[J]) SetPaused(ctx context.Context, paused bool, at time.Time) error {
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			"INSERT INTO "+s.tables.engineState+" (name, value) VALUES (?, ?)"+
				" ON CONFLICT(name) DO UPDATE SET value = excluded.value",
			pausedName, strconv.FormatBool(paused))
		if err != nil {
			return fmt.Errorf("updating engine pause status: %w", err)
		}
		return s.refreshPausedTimings(ctx, tx, "", at)
	})
}

// Check the workflow store contract at compile time.
var _ workflow.Store[string] = (*Store[string])(nil)
