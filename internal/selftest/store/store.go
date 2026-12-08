// Package store persists the latest installation check in one row. Only one
// check runs at a time and only its report is kept, so a new check replaces
// the previous report rather than accumulating history.
package store

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/selftest"
)

//go:embed schema
var schema embed.FS

// Schema returns SQL with prefixed table names and its own migration namespace.
// Use the same prefix with New.
func Schema(prefix string) (string, fs.FS, error) {
	if err := checkPrefix(prefix); err != nil {
		return "", nil, err
	}
	files, err := fs.Sub(schema, "schema")
	return "selftest-store:" + prefix, schemaFS{FS: files, prefix: prefix}, err
}

// ErrNoReport means no check has run on this installation.
var ErrNoReport = errors.New("no installation check has run")

// ErrCheckRunning prevents a new check from replacing the report of one
// that is still running.
var ErrCheckRunning = errors.New("an installation check is already running")

type Store struct {
	database *db.Database
	table    string
}

func New(database *db.Database, prefix string) (*Store, error) {
	if err := checkPrefix(prefix); err != nil {
		return nil, err
	}
	return &Store{database: database, table: prefix + "selftest_report"}, nil
}

// Begin records a starting check, refusing a second one while the stored report
// is still running. The conditional write arbitrates concurrent requests.
func (s *Store) Begin(ctx context.Context, report selftest.Report) error {
	encoded, err := json.Marshal(report)
	if err != nil {
		return fmt.Errorf("writing the check report: %w", err)
	}
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		current, err := s.read(ctx, tx)
		if err != nil && !errors.Is(err, ErrNoReport) {
			return err
		}
		if err == nil && !current.State.Terminal() {
			return ErrCheckRunning
		}
		_, err = tx.ExecContext(ctx,
			"INSERT INTO "+s.table+"(id,value) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET value=excluded.value",
			string(encoded))
		return err
	})
}

// Save replaces the stored report if it still describes the same check.
// A report replaced by a later check is left alone.
func (s *Store) Save(ctx context.Context, report selftest.Report) error {
	encoded, err := json.Marshal(report)
	if err != nil {
		return fmt.Errorf("writing the check report: %w", err)
	}
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		current, err := s.read(ctx, tx)
		if errors.Is(err, ErrNoReport) {
			return nil
		}
		if err != nil {
			return err
		}
		if current.ID != report.ID {
			return nil
		}
		_, err = tx.ExecContext(ctx, "UPDATE "+s.table+" SET value=? WHERE id=1", string(encoded))
		return err
	})
}

// Get returns the latest report, or ErrNoReport when none exists.
func (s *Store) Get(ctx context.Context) (selftest.Report, error) {
	var report selftest.Report
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		var err error
		report, err = s.read(ctx, tx)
		return err
	})
	return report, err
}

// Interrupt settles a report left running by a stopped server, so a restart
// neither blocks the next check nor claims one is still in progress. It returns
// the interrupted report, and ErrNoReport when nothing was in progress.
func (s *Store) Interrupt(ctx context.Context, at time.Time) (selftest.Report, error) {
	var report selftest.Report
	err := s.database.Write(ctx, func(tx *sql.Tx) error {
		current, err := s.read(ctx, tx)
		if err != nil {
			return err
		}
		if current.State.Terminal() {
			return ErrNoReport
		}
		current.State = selftest.Interrupted
		current.EndedAt = at
		for index := range current.Stages {
			if current.Stages[index].State == selftest.Pending {
				current.Stages[index].State = selftest.Skipped
			}
		}
		encoded, err := json.Marshal(current)
		if err != nil {
			return fmt.Errorf("writing the check report: %w", err)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE "+s.table+" SET value=? WHERE id=1", string(encoded)); err != nil {
			return err
		}
		report = current
		return nil
	})
	return report, err
}

func (s *Store) read(ctx context.Context, tx *sql.Tx) (selftest.Report, error) {
	var encoded string
	err := tx.QueryRowContext(ctx, "SELECT value FROM "+s.table+" WHERE id=1").Scan(&encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return selftest.Report{}, ErrNoReport
	}
	if err != nil {
		return selftest.Report{}, fmt.Errorf("reading the check report: %w", err)
	}
	var report selftest.Report
	if err := json.Unmarshal([]byte(encoded), &report); err != nil {
		return selftest.Report{}, fmt.Errorf("reading the check report: %w", err)
	}
	return report, nil
}
