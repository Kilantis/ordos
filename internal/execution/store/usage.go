package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"code.kilantis.com/ordos/internal/execution/protocol"
)

var (
	ErrUsageConflict = errors.New("usage report ID already contains different measurements")
	ErrUsageClosed   = errors.New("new usage reports require a running job")
	ErrUsageFull     = errors.New("usage storage limit reached for this attempt")
)

// RecordUsage deduplicates before checking acceptance, so a lost response can
// be retried after completion. Accepting reflects the current workflow state;
// log closure additionally prevents new writes during runtime finalization.
// The byte budget includes captured tariffs. Accepted reports are never pruned;
// retries do not consume the budget again, including after its limit is reduced.
func (s *Store) RecordUsage(ctx context.Context, executionID string, report protocol.UsageReport, accepting bool, maxBytes int64) error {
	if maxBytes <= 0 {
		return errors.New("usage byte limit must be positive")
	}
	if err := report.Check(); err != nil {
		return err
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		return err
	}
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		var previous string
		err := tx.QueryRowContext(ctx, "SELECT report FROM "+s.usage+" WHERE job_run = ? AND report_id = ?", executionID, report.ID).Scan(&previous)
		if err == nil {
			stored, err := decodeUsage(previous)
			if err != nil {
				return err
			}
			canonical, err := json.Marshal(stored)
			if err != nil {
				return err
			}
			if string(canonical) != string(encoded) {
				return ErrUsageConflict
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if !accepting {
			return ErrUsageClosed
		}
		var closed bool
		err = tx.QueryRowContext(ctx, "SELECT log_closed FROM "+s.progress+" WHERE job_run = ?", executionID).Scan(&closed)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if closed {
			return ErrUsageClosed
		}
		var pricing *string
		if report.Tokens != nil {
			var tariff string
			err := tx.QueryRowContext(ctx, "SELECT tariff FROM "+s.modelPrices+" WHERE model=?", report.Tokens.Model).Scan(&tariff)
			if err == nil {
				pricing = &tariff
			} else if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		size := int64(len(encoded))
		if pricing != nil {
			size += int64(len(*pricing))
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO "+s.progress+"(job_run) VALUES (?) ON CONFLICT DO NOTHING", executionID); err != nil {
			return err
		}
		updated, err := tx.ExecContext(ctx, "UPDATE "+s.progress+" SET usage_bytes=usage_bytes+? WHERE job_run=? AND usage_bytes<=?", size, executionID, maxBytes-size)
		if err != nil {
			return err
		}
		count, err := updated.RowsAffected()
		if err != nil {
			return err
		}
		if count == 0 {
			return ErrUsageFull
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO "+s.usage+" (job_run,report_id,report,recorded_at,pricing) VALUES (?, ?, ?, ?, ?)", executionID, report.ID, string(encoded), formatTime(time.Now()), pricing)
		return err
	})
}

// ListUsage pages incremental reports in their persisted arrival order. Next is
// an absolute cursor and remains unchanged when the requested page is empty.
func (s *Store) ListUsage(ctx context.Context, executionID string, after int64, limit int) (reports []protocol.UsageReport, next int64, err error) {
	if after < 0 || limit < 1 || limit > 200 {
		return nil, after, errors.New("usage offset must be nonnegative and limit between 1 and 200")
	}
	next = after
	err = s.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT sequence,report FROM "+s.usage+" WHERE job_run = ? AND sequence > ? ORDER BY sequence LIMIT ?", executionID, after, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var encoded string
			if err := rows.Scan(&next, &encoded); err != nil {
				return err
			}
			report, err := decodeUsage(encoded)
			if err != nil {
				return err
			}
			reports = append(reports, report)
		}
		return rows.Err()
	})
	return
}

// Earlier reports put model beside counts. Preserve all their categories under
// tokens when reading; stored IDs and arrival cursors do not change.
func decodeUsage(encoded string) (protocol.UsageReport, error) {
	var stored struct {
		ID     string          `json:"id"`
		Model  string          `json:"model"`
		Counts json.RawMessage `json:"counts"`
	}
	if err := json.Unmarshal([]byte(encoded), &stored); err != nil {
		return protocol.UsageReport{}, err
	}
	if stored.Model != "" {
		var counts map[string]int64
		if err := json.Unmarshal(stored.Counts, &counts); err != nil {
			return protocol.UsageReport{}, err
		}
		return protocol.UsageReport{ID: stored.ID, Usage: protocol.Usage{Tokens: &protocol.TokenUsage{Model: stored.Model, Counts: counts}}}, nil
	}
	var report protocol.UsageReport
	err := json.Unmarshal([]byte(encoded), &report)
	return report, err
}
