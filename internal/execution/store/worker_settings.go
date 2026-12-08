package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// WorkerSettings is fixed when an attempt starts, including after recovery.
type WorkerSettings struct {
	LogFlushInterval time.Duration
	MaxRetryDelay    time.Duration
	CleanupTimeout   time.Duration
}

func (s *Store) CaptureWorkerSettings(ctx context.Context, id string, defaults WorkerSettings) (WorkerSettings, error) {
	if id == "" || defaults.MaxRetryDelay <= 0 || defaults.CleanupTimeout <= 0 || defaults.LogFlushInterval <= 0 {
		return WorkerSettings{}, errors.New("worker settings require an attempt and positive durations")
	}
	var captured WorkerSettings
	err := s.database.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO "+s.workerSettings+" (job_run,retry_delay,cleanup_timeout,log_flush_interval) VALUES (?,?,?,?) ON CONFLICT DO NOTHING", id, defaults.MaxRetryDelay, defaults.CleanupTimeout, defaults.LogFlushInterval); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, "SELECT retry_delay,cleanup_timeout,log_flush_interval FROM "+s.workerSettings+" WHERE job_run=?", id).Scan(&captured.MaxRetryDelay, &captured.CleanupTimeout, &captured.LogFlushInterval)
	})
	return captured, err
}
