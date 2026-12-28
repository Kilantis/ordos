package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"code.kilantis.com/ordos/internal/execution"
	"code.kilantis.com/ordos/internal/execution/protocol"
)

// ErrBatchOrder means a bound log skipped its next expected batch number.
var ErrBatchOrder = errors.New("log batches must arrive in sequence")

// BindRun associates an attempt with the run's shared retention budget. Rebinding
// an open attempt updates the run policy; a closed attempt never changes it.
// An attempt cannot change runs. Existing live
// batches initialize offsets. Previously archived content remains untouched.
func (s *Store) BindRun(ctx context.Context, executionID, runID string, maxBytes int64) error {
	if executionID == "" || runID == "" || maxBytes <= 0 {
		return errors.New("log retention requires execution, run and positive byte limit")
	}
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO "+s.progress+" (job_run) VALUES (?) ON CONFLICT DO NOTHING", executionID); err != nil {
			return err
		}
		var current sql.NullString
		var archived, closed bool
		if err := tx.QueryRowContext(ctx, "SELECT run_id, log_archived, log_closed FROM "+s.progress+" WHERE job_run = ?", executionID).Scan(&current, &archived, &closed); err != nil {
			return err
		}
		if current.Valid && current.String != runID {
			return errors.New("execution log is already bound to another run")
		}
		if current.Valid && (closed || archived) {
			return nil
		}
		var previousLimit int64
		if err := tx.QueryRowContext(ctx, "SELECT max_bytes FROM "+s.runPolicy+" WHERE run_id = ?", runID).Scan(&previousLimit); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if current.Valid && previousLimit == maxBytes {
			return nil
		}
		if !current.Valid {
			if _, err := tx.ExecContext(ctx, "UPDATE "+s.progress+" SET run_id = ?, last_batch = (SELECT COALESCE(MAX(number), 0) FROM "+s.logBatches+" WHERE job_run = ?), next_record = (SELECT COALESCE(SUM(json_array_length(records)), 0) FROM "+s.logBatches+" WHERE job_run = ?) WHERE job_run = ?", runID, executionID, executionID, executionID); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO "+s.runPolicy+" (run_id, max_bytes) VALUES (?, ?) ON CONFLICT(run_id) DO UPDATE SET max_bytes = excluded.max_bytes", runID, maxBytes); err != nil {
			return err
		}
		if archived {
			return nil
		}
		return s.Log(executionID).trimRun(ctx, tx, runID, maxBytes)
	})
}

func (l *Log) addBound(ctx context.Context, tx *sql.Tx, batch protocol.Batch, encoded string) (bound, added bool, err error) {
	var runID sql.NullString
	var last int
	var closed bool
	err = tx.QueryRowContext(ctx, "SELECT run_id, last_batch, log_closed OR log_archived FROM "+l.progress+" WHERE job_run = ?", l.jobRun).Scan(&runID, &last, &closed)
	if errors.Is(err, sql.ErrNoRows) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	if !runID.Valid {
		return false, false, nil
	}
	if batch.Number > 0 && batch.Number <= last {
		return true, false, nil
	}
	if closed {
		return true, false, execution.ErrLogClosed
	}
	if batch.Number != last+1 {
		return true, false, fmt.Errorf("batch %d, expected %d: %w", batch.Number, last+1, ErrBatchOrder)
	}
	if len(batch.Records) == 0 {
		return true, false, errors.New("log batch must contain records")
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO "+l.logBatches+" (job_run, number, records, bytes) VALUES (?, ?, ?, ?)", l.jobRun, batch.Number, encoded, encodedBatchBytes(encoded, len(batch.Records))); err != nil {
		return true, false, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE "+l.progress+" SET last_batch = ?, next_record = next_record + ? WHERE job_run = ?", batch.Number, len(batch.Records), l.jobRun); err != nil {
		return true, false, err
	}
	var maximum int64
	if err := tx.QueryRowContext(ctx, "SELECT max_bytes FROM "+l.runPolicy+" WHERE run_id = ?", runID.String).Scan(&maximum); err != nil {
		return true, false, err
	}
	return true, true, l.trimRun(ctx, tx, runID.String, maximum)
}

// Compact nonempty JSON arrays occupy one byte more than their JSONL records.
// Go string length counts bytes, including UTF-8 and JSON escaping.
func encodedBatchBytes(encoded string, count int) int64 {
	if count == 0 {
		return 0
	}
	return int64(len(encoded) - 1)
}

func (l *Log) trimRun(ctx context.Context, tx *sql.Tx, runID string, maximum int64) error {
	var total int64
	join := " FROM " + l.logBatches + " AS batch JOIN " + l.progress + " AS progress ON progress.job_run = batch.job_run WHERE progress.run_id = ? AND progress.log_archived = 0"
	if err := tx.QueryRowContext(ctx, "SELECT COALESCE(SUM(batch.bytes), 0)"+join, runID).Scan(&total); err != nil {
		return err
	}
	for total > maximum {
		var executionID, encoded string
		var number int
		if err := tx.QueryRowContext(ctx, "SELECT batch.job_run, batch.number, batch.records"+join+" ORDER BY batch.rowid LIMIT 1", runID).Scan(&executionID, &number, &encoded); err != nil {
			return err
		}
		var records []json.RawMessage
		if err := json.Unmarshal([]byte(encoded), &records); err != nil {
			return err
		}
		removed := 0
		for removed < len(records) && total > maximum {
			total -= int64(len(records[removed]) + 1)
			removed++
		}
		if removed == len(records) {
			if _, err := tx.ExecContext(ctx, "DELETE FROM "+l.logBatches+" WHERE job_run = ? AND number = ?", executionID, number); err != nil {
				return err
			}
		} else {
			tail, err := json.Marshal(records[removed:])
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE "+l.logBatches+" SET records = ?, bytes = ? WHERE job_run = ? AND number = ?", string(tail), encodedBatchBytes(string(tail), len(records)-removed), executionID, number); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE "+l.progress+" SET first_record = first_record + ? WHERE job_run = ?", removed, executionID); err != nil {
			return err
		}
	}
	return nil
}

// Close prevents new batches without publishing an archive. Retention may still
// remove old records while other attempts of the run continue producing logs.
func (l *Log) Close(ctx context.Context) error {
	return l.CloseWith(ctx, nil)
}

// CloseWith closes related streams in the transaction that stops new batches.
func (l *Log) CloseWith(ctx context.Context, closeStreams func(context.Context, *sql.Tx, string) error) error {
	return l.database.Write(ctx, func(tx *sql.Tx) error {
		if closeStreams != nil {
			if err := closeStreams(ctx, tx, l.jobRun); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO "+l.progress+" (job_run, log_closed) VALUES (?, 1) ON CONFLICT(job_run) DO UPDATE SET log_closed = 1", l.jobRun)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM "+l.refresh+" WHERE job_run = ?", l.jobRun)
		return err
	})
}

func (l *Log) IsClosed(ctx context.Context) (bool, error) {
	var closed bool
	err := l.database.Read(ctx, func(tx *sql.Tx) (err error) {
		closed, err = l.IsClosedTx(ctx, tx)
		return err
	})
	return closed, err
}

func (l *Log) IsClosedTx(ctx context.Context, tx *sql.Tx) (closed bool, err error) {
	err = tx.QueryRowContext(ctx, "SELECT log_closed FROM "+l.progress+" WHERE job_run = ?", l.jobRun).Scan(&closed)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return closed, err
}

// PendingArchiveRuns returns runs with closed logs awaiting publication or cleanup.
func (s *Store) PendingArchiveRuns(ctx context.Context, after string, limit int) ([]string, error) {
	if limit < 1 {
		return nil, errors.New("archive run page limit must be positive")
	}
	var runs []string
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT DISTINCT run_id FROM "+s.progress+" AS progress WHERE run_id > ? AND log_closed = 1 AND (log_archived = 0 OR EXISTS (SELECT 1 FROM "+s.logBatches+" AS batch WHERE batch.job_run = progress.job_run)) ORDER BY run_id LIMIT ?", after, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var run string
			if err := rows.Scan(&run); err != nil {
				return err
			}
			runs = append(runs, run)
		}
		return rows.Err()
	})
	return runs, err
}
