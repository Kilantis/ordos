package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/execution"
	"code.kilantis.com/ordos/internal/execution/protocol"
)

// Log persists records and progress for one attempt.
type Log struct {
	database             *db.Database
	logBatches, progress string
	runPolicy            string
	refresh              string
	// jobRun scopes every query and update to this attempt.
	jobRun string
}

// Log binds access to an attempt using this store's validated table names.
func (s *Store) Log(jobRun string) *Log {
	return &Log{database: s.database, jobRun: jobRun, logBatches: s.logBatches, progress: s.progress, runPolicy: s.runPolicy, refresh: s.refresh}
}

// Add inserts a record batch and reports whether it is new. Duplicate attempt
// and batch numbers are ignored, preserving the first batch when a worker
// retries delivery. Closed logs refuse new batches. Bound logs retain their last
// accepted number after trimming or archival; unbound logs identify duplicates
// from live rows.
func (l *Log) Add(ctx context.Context, batch protocol.Batch) (added bool, err error) {
	records, err := writeJSON(batch.Records)
	if err != nil {
		return false, fmt.Errorf("encode attempt %s log batch %d: %w", l.jobRun, batch.Number, err)
	}
	err = l.database.Write(ctx, func(tx *sql.Tx) error {
		var bound bool
		var err error
		bound, added, err = l.addBound(ctx, tx, batch, records)
		if bound || err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx,
			"INSERT INTO "+l.logBatches+" (job_run, number, records, bytes) SELECT ?, ?, ?, ?"+
				" WHERE NOT EXISTS (SELECT 1 FROM "+l.progress+" WHERE job_run = ? AND log_closed = 1)"+
				" ON CONFLICT(job_run, number) DO NOTHING",
			l.jobRun, batch.Number, records, encodedBatchBytes(records, len(batch.Records)), l.jobRun)
		if err != nil {
			return fmt.Errorf("store attempt %s log batch %d: %w", l.jobRun, batch.Number, err)
		}
		changed, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("check attempt %s log batch %d: %w", l.jobRun, batch.Number, err)
		}
		added = changed > 0
		if !added {
			var duplicate bool
			if err := tx.QueryRowContext(ctx,
				"SELECT EXISTS (SELECT 1 FROM "+l.logBatches+" WHERE job_run = ? AND number = ?)",
				l.jobRun, batch.Number).Scan(&duplicate); err != nil {
				return fmt.Errorf("read attempt %s log batch %d: %w", l.jobRun, batch.Number, err)
			}
			if !duplicate {
				return fmt.Errorf("store attempt %s log batch %d: %w", l.jobRun, batch.Number, execution.ErrLogClosed)
			}
		}
		return nil
	})
	return added && err == nil, err
}

// Records returns all records in batch-number order.
func (l *Log) Records(ctx context.Context) ([]protocol.Record, error) {
	var records []protocol.Record
	err := l.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx,
			"SELECT records FROM "+l.logBatches+" WHERE job_run = ? ORDER BY number", l.jobRun)
		if err != nil {
			return fmt.Errorf("read attempt %s records: %w", l.jobRun, err)
		}
		defer rows.Close()

		records = nil
		for rows.Next() {
			var encoded string
			if err := rows.Scan(&encoded); err != nil {
				return fmt.Errorf("scan attempt %s log batch: %w", l.jobRun, err)
			}
			batch, err := readJSON[[]protocol.Record](encoded)
			if err != nil {
				return fmt.Errorf("decode attempt %s log batch: %w", l.jobRun, err)
			}
			records = append(records, batch...)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("iterate attempt %s records: %w", l.jobRun, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return records, nil
}

// DeleteRecords removes live records and preserves the archive offset.
// For a bound log without an archive, it advances the offset past the deleted records.
// Repeated cleanup succeeds even when the log is empty.
func (l *Log) DeleteRecords(ctx context.Context) error {
	return l.database.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE "+l.progress+" SET first_record = next_record WHERE job_run = ? AND run_id IS NOT NULL AND log_archived = 0", l.jobRun); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+l.logBatches+" WHERE job_run = ?", l.jobRun); err != nil {
			return fmt.Errorf("delete attempt %s live records: %w", l.jobRun, err)
		}
		return nil
	})
}

// RecordContact records the first worker contact time. A conditional upsert preserves
// the original timestamp across retries and concurrent servers, preventing a
// later contact from resetting startup timeout measurement.
func (l *Log) RecordContact(ctx context.Context, at time.Time) error {
	return l.database.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			"INSERT INTO "+l.progress+" (job_run, first_contact_at) VALUES (?, ?)"+
				" ON CONFLICT(job_run) DO UPDATE SET first_contact_at = excluded.first_contact_at"+
				" WHERE "+l.progress+".first_contact_at IS NULL",
			l.jobRun, formatTime(at))
		if err != nil {
			return fmt.Errorf("record attempt %s first contact: %w", l.jobRun, err)
		}
		return nil
	})
}

// RecordOutcome records the first outcome, returning execution.ErrOutcomeRecorded for later reports.
// The conditional write resolves concurrent reports without a read-then-write race.
func (l *Log) RecordOutcome(ctx context.Context, outcome protocol.Outcome) error {
	encoded, err := writeJSON(outcome)
	if err != nil {
		return fmt.Errorf("encode attempt %s outcome: %w", l.jobRun, err)
	}
	return l.database.Write(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx,
			"INSERT INTO "+l.progress+" (job_run, outcome) VALUES (?, ?)"+
				" ON CONFLICT(job_run) DO UPDATE SET outcome = excluded.outcome"+
				" WHERE "+l.progress+".outcome IS NULL",
			l.jobRun, encoded)
		if err != nil {
			return fmt.Errorf("record attempt %s outcome: %w", l.jobRun, err)
		}
		changed, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("check attempt %s outcome update: %w", l.jobRun, err)
		}
		if changed == 0 {
			return fmt.Errorf("record attempt %s outcome: %w", l.jobRun, execution.ErrOutcomeRecorded)
		}
		return nil
	})
}

// RecordAction replaces the current action until outcome reporting or completion.
func (l *Log) RecordAction(ctx context.Context, action protocol.Action) error {
	return l.database.Write(ctx, func(tx *sql.Tx) error { return l.RecordActionTx(ctx, tx, action) })
}

// RecordActionTx lets the caller record the action and its activity together.
func (l *Log) RecordActionTx(ctx context.Context, tx *sql.Tx, action protocol.Action) error {
	encoded, err := writeJSON(action)
	if err != nil {
		return fmt.Errorf("encode attempt %s action: %w", l.jobRun, err)
	}
	result, err := tx.ExecContext(ctx,
		"INSERT INTO "+l.progress+" (job_run, action) VALUES (?, ?)"+
			" ON CONFLICT(job_run) DO UPDATE SET action = excluded.action"+
			" WHERE "+l.progress+".outcome IS NULL AND "+l.progress+".actions_closed = 0 AND "+l.progress+".log_closed = 0",
		l.jobRun, encoded)
	if err != nil {
		return fmt.Errorf("record attempt %s action: %w", l.jobRun, err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed == 0 {
		return execution.ErrActionsClosed
	}
	return nil
}

// CloseActions returns the last action and prevents further changes atomically.
// Completion reads this frozen value before recording the attempt's result.
func (l *Log) CloseActions(ctx context.Context) (*protocol.Action, error) {
	var action *protocol.Action
	err := l.database.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "INSERT INTO "+l.progress+" (job_run, actions_closed) VALUES (?, 1)"+
			" ON CONFLICT(job_run) DO UPDATE SET actions_closed = 1", l.jobRun)
		if err != nil {
			return err
		}
		var encoded sql.NullString
		if err := tx.QueryRowContext(ctx, "SELECT action FROM "+l.progress+" WHERE job_run = ?", l.jobRun).Scan(&encoded); err != nil {
			return err
		}
		if encoded.Valid {
			value, err := readJSON[protocol.Action](encoded.String)
			if err != nil {
				return err
			}
			action = &value
		}
		return nil
	})
	return action, err
}

// RecordArtifactError stores the latest artifact-storage error. Replacing the previous error
// gives operators the current failure without accumulating repeated retry errors.
func (l *Log) RecordArtifactError(ctx context.Context, message string) error {
	return l.database.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			"INSERT INTO "+l.progress+" (job_run, artifact_error) VALUES (?, ?)"+
				" ON CONFLICT(job_run) DO UPDATE SET artifact_error = excluded.artifact_error",
			l.jobRun, message)
		if err != nil {
			return fmt.Errorf("record attempt %s storage error: %w", l.jobRun, err)
		}
		return nil
	})
}

// MarkArchived marks the attempt's log as available in artifact storage.
func (l *Log) MarkArchived(ctx context.Context) error {
	return l.database.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			"INSERT INTO "+l.progress+" (job_run, log_archived) VALUES (?, 1)"+
				" ON CONFLICT(job_run) DO UPDATE SET log_archived = 1",
			l.jobRun)
		if err != nil {
			return fmt.Errorf("mark attempt %s log archived: %w", l.jobRun, err)
		}
		return nil
	})
}

// Progress returns recorded milestones. An absent row returns zero progress:
// no contact time, outcome, storage error, or archived log has been recorded.
func (l *Log) Progress(ctx context.Context) (execution.Progress, error) {
	var status execution.Progress
	err := l.database.Read(ctx, func(tx *sql.Tx) error {
		var firstContact, outcomeJSON, actionJSON sql.NullString
		row := tx.QueryRowContext(ctx,
			"SELECT first_contact_at, outcome, action, artifact_error, log_archived FROM "+l.progress+" WHERE job_run = ?", l.jobRun)
		err := row.Scan(&firstContact, &outcomeJSON, &actionJSON, &status.ArtifactError, &status.LogArchived)
		if errors.Is(err, sql.ErrNoRows) {
			status = execution.Progress{}
			return nil
		}
		if err != nil {
			return fmt.Errorf("read attempt %s progress: %w", l.jobRun, err)
		}
		if firstContact.Valid {
			at, err := parseTime(firstContact.String)
			if err != nil {
				return fmt.Errorf("decode attempt %s first contact: %w", l.jobRun, err)
			}
			status.FirstContactAt = at
		}
		if outcomeJSON.Valid {
			outcome, err := readJSON[protocol.Outcome](outcomeJSON.String)
			if err != nil {
				return fmt.Errorf("decode attempt %s outcome: %w", l.jobRun, err)
			}
			status.Outcome = &outcome
		}
		if actionJSON.Valid {
			action, err := readJSON[protocol.Action](actionJSON.String)
			if err != nil {
				return fmt.Errorf("decode attempt %s action: %w", l.jobRun, err)
			}
			status.Action = &action
		}
		return nil
	})
	if err != nil {
		return execution.Progress{}, err
	}
	return status, nil
}

var (
	_ execution.ArchiveLog = (*Log)(nil)
)
