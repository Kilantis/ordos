package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/workflow"
)

// jobRunColumns matches the scan order defined by jobRunRow.columns.
const jobRunColumns = "id, run, workflow, step, step_entry, job, attempt, element_type, element_id, " +
	"events, spec, state, state_since, start_not_before, started_at, ended_at, slot, result"

// CreateJobRuns inserts an atomic batch. The engine supplies queued attempts
// without slots. Uniqueness on run, step, entry, job, and attempt number rejects
// duplicate initialization or retries with ErrJobRunTaken and rolls back the batch.
func (s *Store[J]) CreateJobRuns(ctx context.Context, attempts []workflow.JobRun[J]) error {
	if len(attempts) == 0 {
		return nil
	}
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		return s.insertJobRuns(ctx, tx, attempts)
	})
}

// insertJobRuns shares the caller's transaction so step entry and its initial
// attempts either all persist or all roll back.
func (s *Store[J]) insertJobRuns(ctx context.Context, tx *sql.Tx, attempts []workflow.JobRun[J]) error {
	for _, attempt := range attempts {
		var allowed bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+s.tables.runs+" WHERE id = ? AND state NOT IN ('succeeded','failed','cancelled') AND pending_end IS NULL)", attempt.Spec.RunID).Scan(&allowed); err != nil {
			return err
		}
		if !allowed {
			return workflow.ErrRunMoved
		}
		events, err := writeJSON(attempt.Spec.Events)
		if err != nil {
			return fmt.Errorf("writing the job run %s: %w", attempt.ID, err)
		}
		spec, err := writeJSON(attempt.Spec.Job)
		if err != nil {
			return fmt.Errorf("writing the job run %s: %w", attempt.ID, err)
		}
		result, err := writeJSON(attempt.Status.Result)
		if err != nil {
			return fmt.Errorf("writing the job run %s: %w", attempt.ID, err)
		}
		_, err = tx.ExecContext(ctx,
			"INSERT INTO "+s.tables.jobRuns+" ("+jobRunColumns+")"+
				" VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			attempt.ID, attempt.Spec.RunID, attempt.Spec.WorkflowID, attempt.Spec.StepName,
			attempt.Spec.StepEntry, attempt.Spec.JobName,
			attempt.Spec.Attempt, attempt.Spec.Element.Type, attempt.Spec.Element.ID, events, spec,
			string(attempt.Status.State), formatTime(attempt.Status.StateSince),
			formatTime(attempt.Status.StartNotBefore),
			nullableTime(attempt.Status.StartedAt), nullableTime(attempt.Status.EndedAt),
			writeSlot(attempt.Status.Slot), result)
		if db.ConflictOf(err) == db.UniqueConflict {
			return workflow.ErrJobRunTaken
		}
		if err != nil {
			return fmt.Errorf("writing the job run %s: %w", attempt.ID, err)
		}
		if err := s.refreshRunTiming(ctx, tx, attempt.Spec.RunID, attempt.Status.StateSince); err != nil {
			return err
		}
	}
	return nil
}

// TakeSlot atomically assigns a slot and moves a queued attempt to creating.
// Slot conflicts return ErrSlotTaken; already-claimed attempts return
// ErrJobRunLeftQueue, and missing attempts return ErrNoJobRun.
func (s *Store[J]) TakeSlot(ctx context.Context, jobRunID string, slot int, at time.Time, config ...workflow.Config) error {
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx,
			"UPDATE "+s.tables.jobRuns+" SET slot = ?, state = ?, state_since = ? WHERE id = ? AND state = ? AND EXISTS (SELECT 1 FROM "+s.tables.runs+" WHERE id = "+s.tables.jobRuns+".run AND state = 'running' AND "+s.progressAllowedSQL()+")",
			slot, string(workflow.JobRunCreating), formatTime(at), jobRunID,
			string(workflow.JobRunQueued))
		if db.ConflictOf(err) == db.UniqueConflict {
			return workflow.ErrSlotTaken
		}
		if err != nil {
			return fmt.Errorf("claiming slot %d for job run %s: %w", slot, jobRunID, err)
		}
		updated, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("checking slot %d claim for job run %s: %w", slot, jobRunID, err)
		}
		if updated == 0 {
			// Distinguish a missing attempt from a concurrent claim.
			err := s.jobRunUpdateConflict(ctx, tx, jobRunID)
			if errors.Is(err, workflow.ErrJobRunMoved) {
				return workflow.ErrJobRunLeftQueue
			}
			return err
		}
		if err := s.captureConfig(ctx, tx, "job", jobRunID, config); err != nil {
			return err
		}
		return s.refreshAttemptTiming(ctx, tx, jobRunID, at)
	})
}

// GetJobRun loads an attempt or returns ErrNoJobRun.
func (s *Store[J]) GetJobRun(ctx context.Context, id string) (workflow.JobRun[J], error) {
	var attempt workflow.JobRun[J]
	err := s.database.Read(ctx, func(tx *sql.Tx) error { var err error; attempt, err = s.GetJobRunTx(ctx, tx, id); return err })
	return attempt, err
}

// GetJobRunTx reads the immutable attempt identity and current state in a caller transaction.
func (s *Store[J]) GetJobRunTx(ctx context.Context, tx *sql.Tx, id string) (workflow.JobRun[J], error) {
	row := tx.QueryRowContext(ctx, "SELECT "+jobRunColumns+" FROM "+s.tables.jobRuns+" WHERE id=?", id)
	attempt, err := scanJobRun[J](row)
	if errors.Is(err, sql.ErrNoRows) {
		return workflow.JobRun[J]{}, workflow.ErrNoJobRun
	}
	if err != nil {
		return workflow.JobRun[J]{}, fmt.Errorf("read job run %s: %w", id, err)
	}
	return attempt, nil
}

// ListJobRuns returns attempts in insertion order across pages. Attempt numbers
// reset on each step entry, so they cannot order attempts across loop iterations.
func (s *Store[J]) ListJobRuns(ctx context.Context, q workflow.JobRunQuery) (workflow.Page[workflow.JobRun[J]], error) {
	if err := checkLimit(q.Limit); err != nil {
		return workflow.Page[workflow.JobRun[J]]{}, err
	}
	from, err := after(q.Cursor)
	if err != nil {
		return workflow.Page[workflow.JobRun[J]]{}, err
	}
	where := []string{"rowid > ?"}
	values := []any{from}
	if q.RunID != "" {
		where = append(where, "run = ?")
		values = append(values, q.RunID)
	}
	if q.WorkflowID != "" {
		where = append(where, "workflow = ?")
		values = append(values, q.WorkflowID)
	}
	if q.StepName != "" {
		where = append(where, "step = ?")
		values = append(values, q.StepName)
	}
	if q.StepEntry != 0 {
		where = append(where, "step_entry = ?")
		values = append(values, q.StepEntry)
	}
	if len(q.States) > 0 {
		where = append(where, "state IN ("+placeholders(len(q.States))+")")
		values = append(values, states(q.States)...)
	}
	if len(q.IDs) > 0 {
		where = append(where, "id IN ("+placeholders(len(q.IDs))+")")
		for _, id := range q.IDs {
			values = append(values, id)
		}
	}
	query := "SELECT rowid, " + jobRunColumns + " FROM " + s.tables.jobRuns +
		" WHERE " + strings.Join(where, " AND ") + " ORDER BY rowid LIMIT ?"
	values = append(values, q.Limit+1)

	var page workflow.Page[workflow.JobRun[J]]
	err = s.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, query, values...)
		if err != nil {
			return fmt.Errorf("reading the job runs: %w", err)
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
			attempt, err := scanJobRunOfPage[J](rows, &row)
			if err != nil {
				return err
			}
			page.Items = append(page.Items, attempt)
			last = row
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("reading the job runs: %w", err)
		}
		return nil
	})
	if err != nil {
		return workflow.Page[workflow.JobRun[J]]{}, err
	}
	return page, nil
}

// UpdateJobRun applies non-nil fields only if the current state equals expectedState.
// A state mismatch returns ErrJobRunMoved without changing the attempt. Checking
// within the update prevents a concurrent completion from being overwritten.
func (s *Store[J]) UpdateJobRun(ctx context.Context, id string, expectedState workflow.JobRunState, u workflow.JobRunUpdate) error {
	if u.State != nil && u.StateSince == nil {
		return fmt.Errorf("changing job run %s state requires StateSince", id)
	}
	var set []string
	var values []any
	if u.State != nil {
		set = append(set, "state = ?")
		values = append(values, string(*u.State))
	}
	if u.StateSince != nil {
		set = append(set, "state_since = ?")
		values = append(values, formatTime(*u.StateSince))
	}
	if u.StartedAt != nil {
		set = append(set, "started_at = ?")
		values = append(values, nullableTime(*u.StartedAt))
	}
	if u.EndedAt != nil {
		set = append(set, "ended_at = ?")
		values = append(values, nullableTime(*u.EndedAt))
	}
	if u.Result != nil {
		encoded, err := writeJSON(*u.Result)
		if err != nil {
			return fmt.Errorf("writing the job run %s: %w", id, err)
		}
		set = append(set, "result = ?")
		values = append(values, encoded)
	}
	if len(set) == 0 {
		return nil
	}
	values = append(values, id, string(expectedState))
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx,
			"UPDATE "+s.tables.jobRuns+" SET "+strings.Join(set, ", ")+" WHERE id = ? AND state = ?", values...)
		if db.ConflictOf(err) == db.UniqueConflict {
			return workflow.ErrSlotTaken
		}
		if err != nil {
			return fmt.Errorf("writing the job run %s: %w", id, err)
		}
		updated, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("writing the job run %s: %w", id, err)
		}
		if updated == 0 {
			// Diagnose the failed condition after the protected write.
			return s.jobRunUpdateConflict(ctx, tx, id)
		}
		if u.State != nil && u.State.IsTerminal() && s.finalizeJob != nil {
			if err := s.finalizeJob(ctx, tx, id, *u.State); err != nil {
				return err
			}
		}
		if u.StateSince != nil {
			return s.refreshAttemptTiming(ctx, tx, id, *u.StateSince)
		}
		return nil
	})
}

// jobRunUpdateConflict distinguishes a missing attempt from a state mismatch.
func (s *Store[J]) jobRunUpdateConflict(ctx context.Context, tx *sql.Tx, id string) error {
	var state string
	err := tx.QueryRowContext(ctx, "SELECT state FROM "+s.tables.jobRuns+" WHERE id = ?", id).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return workflow.ErrNoJobRun
	}
	if err != nil {
		return fmt.Errorf("reading the state of the job run %s: %w", id, err)
	}
	return workflow.ErrJobRunMoved
}

// writeSlot represents an unassigned slot as SQL NULL.
func writeSlot(slot int) any {
	if slot <= 0 {
		return nil
	}
	return slot
}

// jobRunRow shares the scan layout between single-record and
// paginated reads, before decoding JSON and nullable timestamps.
type jobRunRow struct {
	id, run, workflowID, step            string
	stepEntry                            int
	job                                  string
	attempt                              int
	elementType, elementID, events, spec string
	state, stateSince, startNotBefore    string
	started, ended                       sql.NullString
	slot                                 sql.NullInt64
	result                               string
}

// columns returns scan destinations in jobRunColumns order.
func (r *jobRunRow) columns() []any {
	return []any{
		&r.id, &r.run, &r.workflowID, &r.step, &r.stepEntry, &r.job, &r.attempt,
		&r.elementType, &r.elementID, &r.events, &r.spec,
		&r.state, &r.stateSince, &r.startNotBefore, &r.started, &r.ended, &r.slot, &r.result,
	}
}

// makeJobRun decodes an attempt's JSON fields and timestamps.
func makeJobRun[J any](r jobRunRow) (workflow.JobRun[J], error) {
	events, err := readJSON[[]workflow.Event](r.events)
	if err != nil {
		return workflow.JobRun[J]{}, fmt.Errorf("the job run %s: %w", r.id, err)
	}
	spec, err := readJSON[J](r.spec)
	if err != nil {
		return workflow.JobRun[J]{}, fmt.Errorf("the job run %s: %w", r.id, err)
	}
	result, err := readJSON[workflow.Result](r.result)
	if err != nil {
		return workflow.JobRun[J]{}, fmt.Errorf("the job run %s: %w", r.id, err)
	}
	since, err := parseTime(r.stateSince)
	if err != nil {
		return workflow.JobRun[J]{}, fmt.Errorf("the job run %s: %w", r.id, err)
	}
	notBefore, err := parseTime(r.startNotBefore)
	if err != nil {
		return workflow.JobRun[J]{}, fmt.Errorf("the job run %s: %w", r.id, err)
	}
	started, err := parseNullableTime(r.started)
	if err != nil {
		return workflow.JobRun[J]{}, fmt.Errorf("the job run %s: %w", r.id, err)
	}
	ended, err := parseNullableTime(r.ended)
	if err != nil {
		return workflow.JobRun[J]{}, fmt.Errorf("the job run %s: %w", r.id, err)
	}
	return workflow.JobRun[J]{
		ID: r.id,
		Spec: workflow.JobRunSpec[J]{
			RunID:      r.run,
			WorkflowID: r.workflowID,
			StepName:   r.step,
			StepEntry:  r.stepEntry,
			JobName:    r.job,
			Attempt:    r.attempt,
			Element:    workflow.Element{Type: r.elementType, ID: r.elementID},
			Events:     events,
			Job:        spec,
		},
		Status: workflow.JobRunStatus{
			State:          workflow.JobRunState(r.state),
			StateSince:     since,
			StartNotBefore: notBefore,
			StartedAt:      started,
			EndedAt:        ended,
			Slot:           int(r.slot.Int64),
			Result:         result,
		},
	}, nil
}

// scanJobRunOfPage decodes an attempt and writes its pagination row ID.
func scanJobRunOfPage[J any](rows *sql.Rows, rowID *int64) (workflow.JobRun[J], error) {
	var record jobRunRow
	if err := rows.Scan(append([]any{rowID}, record.columns()...)...); err != nil {
		return workflow.JobRun[J]{}, fmt.Errorf("reading a job run: %w", err)
	}
	return makeJobRun[J](record)
}

// scanJobRun reads one row as an attempt.
func scanJobRun[J any](row interface{ Scan(...any) error }) (workflow.JobRun[J], error) {
	var record jobRunRow
	if err := row.Scan(record.columns()...); err != nil {
		return workflow.JobRun[J]{}, err
	}
	return makeJobRun[J](record)
}
