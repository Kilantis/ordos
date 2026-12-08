// Package store persists live execution records and progress in a migrated
// SQLite database. Each Log is bound to one attempt. Conditional writes deduplicate
// record batches and preserve the first contact time and outcome across retries.
package store

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"time"

	"code.kilantis.com/ordos/internal/db"
)

// Store owns the database and validated names shared by its attempt logs.
type Store struct {
	database             *db.Database
	logBatches, progress string
	runPolicy            string
	usage                string
	modelPrices          string
	refresh              string
	workerSettings       string
	runContext           string
}

// New uses a database migrated with Schema(prefix). Changing the prefix selects
// independent tables and migration history, not a renamed view of existing logs.
func New(database *db.Database, prefix string) (*Store, error) {
	if err := checkPrefix(prefix); err != nil {
		return nil, err
	}
	return &Store{database: database, logBatches: prefix + "job_log", progress: prefix + "job_progress", runPolicy: prefix + "run_log_policy", usage: prefix + "job_usage", modelPrices: prefix + "model_prices", refresh: prefix + "job_refresh_tokens", workerSettings: prefix + "worker_settings", runContext: prefix + "run_context"}, nil
}

//go:embed schema
var files embed.FS

// Schema returns prefixed SQL and a stable independent migration namespace.
// Use the same prefix with New and preserve applied migration contents.
func Schema(prefix string) (string, fs.FS, error) {
	if err := checkPrefix(prefix); err != nil {
		return "", nil, err
	}
	schema, err := fs.Sub(files, "schema")
	if err != nil {
		return "", nil, fmt.Errorf("read log schema: %w", err)
	}
	return "execution-store:" + prefix, schemaFS{FS: schema, prefix: prefix}, nil
}

// timeLayout preserves chronological text ordering with a fixed-width fraction.
// All values are written in UTC; trimming fractional zeros would break ordering.
const timeLayout = "2006-01-02T15:04:05.000000000Z07:00"

// formatTime uses the canonical UTC storage format.
func formatTime(at time.Time) string { return at.UTC().Format(timeLayout) }

// parseTime parses a stored timestamp and normalizes it to UTC.
func parseTime(text string) (time.Time, error) {
	at, err := time.Parse(timeLayout, text)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse timestamp %q: %w", text, err)
	}
	return at.UTC(), nil
}

// writeJSON encodes a value for a text column.
func writeJSON(value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("encode %T as JSON: %w", value, err)
	}
	return string(encoded), nil
}

// readJSON decodes a JSON text column.
func readJSON[T any](text string) (T, error) {
	var value T
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		return value, fmt.Errorf("decode %T: %w", value, err)
	}
	return value, nil
}

// DeleteRun removes every row this store holds for a run and its attempts:
// log batches, progress, usage reports, refresh credentials and captured worker
// settings, plus the run's context and log budget. It is used to erase an installation
// check, whose run leaves no trace once its report is settled.
//
// The archived log object belongs to storage and is removed by its owner.
// Deleting rows for a run with no records succeeds, so a partial cleanup can
// be retried.
func (s *Store) DeleteRun(ctx context.Context, runID string, executionIDs []string) error {
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		// Resolve bound attempts before removing progress, including attempts the
		// caller no longer knows about. These tables have no cascading foreign keys.
		for _, table := range []string{s.logBatches, s.usage, s.refresh, s.workerSettings} {
			if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE job_run IN (SELECT job_run FROM "+s.progress+" WHERE run_id = ?)", runID); err != nil {
				return fmt.Errorf("deleting attempt data from %s for run %s: %w", table, runID, err)
			}
		}
		for _, executionID := range executionIDs {
			statements := []struct {
				what string
				sql  string
			}{
				{"log records", "DELETE FROM " + s.logBatches + " WHERE job_run = ?"},
				{"usage reports", "DELETE FROM " + s.usage + " WHERE job_run = ?"},
				{"refresh credentials", "DELETE FROM " + s.refresh + " WHERE job_run = ?"},
				{"captured worker settings", "DELETE FROM " + s.workerSettings + " WHERE job_run = ?"},
				{"progress", "DELETE FROM " + s.progress + " WHERE job_run = ?"},
			}
			for _, statement := range statements {
				if _, err := tx.ExecContext(ctx, statement.sql, executionID); err != nil {
					return fmt.Errorf("deleting %s of attempt %s: %w", statement.what, executionID, err)
				}
			}
		}
		// Remove the remaining bound progress after its dependent rows.
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+s.progress+" WHERE run_id = ?", runID); err != nil {
			return fmt.Errorf("deleting attempt progress of run %s: %w", runID, err)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+s.runContext+" WHERE run_id=?", runID); err != nil {
			return fmt.Errorf("deleting context for run %s: %w", runID, err)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+s.runPolicy+" WHERE run_id = ?", runID); err != nil {
			return fmt.Errorf("deleting the log budget of run %s: %w", runID, err)
		}
		return nil
	})
}
