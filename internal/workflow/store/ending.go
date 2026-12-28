package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"code.kilantis.com/ordos/internal/workflow"
)

func (s *Store[J]) GetRunEnding(ctx context.Context, id string) (*workflow.RunEnding, error) {
	var ending *workflow.RunEnding
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		var err error
		ending, err = s.readRunEnding(ctx, tx, id)
		return err
	})
	return ending, err
}

func (s *Store[J]) readRunEnding(ctx context.Context, tx *sql.Tx, id string) (*workflow.RunEnding, error) {
	var encoded sql.NullString
	err := tx.QueryRowContext(ctx, "SELECT pending_end FROM "+s.tables.runs+" WHERE id = ?", id).Scan(&encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, workflow.ErrNoRun
	}
	if err != nil || !encoded.Valid {
		return nil, err
	}
	ending, err := readJSON[workflow.RunEnding](encoded.String)
	return &ending, err
}

func (s *Store[J]) RequestRunEnd(ctx context.Context, id string, expectedEntry int, ending workflow.RunEnding) (workflow.RunEnding, error) {
	if !ending.State.IsTerminal() {
		return workflow.RunEnding{}, fmt.Errorf("run ending requires a terminal state")
	}
	encoded, err := writeJSON(ending)
	if err != nil {
		return workflow.RunEnding{}, err
	}
	err = s.database.Write(ctx, func(tx *sql.Tx) error {
		var state workflow.RunState
		var entry int
		if err := tx.QueryRowContext(ctx, "SELECT state, step_entry FROM "+s.tables.runs+" WHERE id = ?", id).Scan(&state, &entry); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return workflow.ErrNoRun
			}
			return err
		}
		if state.IsTerminal() {
			return workflow.ErrRunEnded
		}
		previous, err := s.readRunEnding(ctx, tx, id)
		if err != nil {
			return err
		}
		if previous != nil {
			ending = *previous
			return nil
		}
		if expectedEntry >= 0 && entry != expectedEntry {
			return workflow.ErrRunMoved
		}
		_, err = tx.ExecContext(ctx, "UPDATE "+s.tables.runs+" SET pending_end = ? WHERE id = ?", encoded, id)
		return err
	})
	return ending, err
}

// progressAllowedSQL is evaluated inside the write that admits new work.
//
// ordos pause does not stop reserved runs: verifying an installation must
// remain possible while admission of ordinary work is closed. A workflow's own
// pause still applies, so an operator can stop the reserved workflow itself. A
// trial follows only ordos pause.
func (s *Store[J]) progressAllowedSQL() string {
	reserved := "EXISTS (SELECT 1 FROM " + s.tables.workflows + " w WHERE w.id = " + s.tables.runs + ".workflow AND w.reserved = 1)"
	projectRunning := "NOT EXISTS (SELECT 1 FROM " + s.tables.engineState + " WHERE name = 'paused' AND value = 'true')"
	return "pending_end IS NULL AND (" + projectRunning + " OR " + reserved + ") AND (" + onTrial("") + " OR NOT EXISTS (SELECT 1 FROM " + s.tables.workflows + " w WHERE w.id = " + s.tables.runs + ".workflow AND w.paused = 1))"
}
