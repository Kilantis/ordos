package store

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"slices"

	"code.kilantis.com/ordos/internal/workflow"
)

// ReplaceDefinitionsTx publishes a complete candidate through the caller's transaction.
// The caller removes external references first and restores them before commit.
// Validation sees the complete candidate, so mutually dependent workflows can
// be introduced together. Existing run snapshots and pause states are preserved.
//
// Reserved definitions belong to the server, not to this candidate: they are
// neither replaced nor deleted, and a candidate naming one is refused so a
// publication cannot take over the identifier.
func (s *Store[J]) ReplaceDefinitionsTx(ctx context.Context, tx *sql.Tx, definitions map[string]workflow.Spec[J]) error {
	for _, id := range slices.Sorted(maps.Keys(definitions)) {
		var reserved bool
		err := tx.QueryRowContext(ctx, "SELECT reserved FROM "+s.tables.workflows+" WHERE id = ?", id).Scan(&reserved)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil && reserved {
			return referenceFault("workflows", "identifiers that the server does not reserve", id)
		}
	}
	rows, err := tx.QueryContext(ctx, "SELECT id FROM "+s.tables.workflows+" WHERE reserved = 0")
	if err != nil {
		return err
	}
	var previous []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		previous = append(previous, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range slices.Sorted(maps.Keys(definitions)) {
		encoded, err := writeJSON(definitions[id])
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO "+s.tables.workflows+" (id, spec) VALUES (?, ?) ON CONFLICT(id) DO UPDATE SET spec = excluded.spec, revision = revision + 1 WHERE spec <> excluded.spec", id, encoded)
		if err != nil {
			return err
		}
	}
	for _, id := range previous {
		if _, exists := definitions[id]; exists {
			continue
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+s.tables.workflows+" WHERE id = ?", id); err != nil {
			return err
		}
	}
	for _, id := range previous {
		var replacement *workflow.Spec[J]
		if spec, exists := definitions[id]; exists {
			replacement = &spec
		}
		if err := s.checkDependents(ctx, tx, id, replacement); err != nil {
			return err
		}
	}
	for _, id := range slices.Sorted(maps.Keys(definitions)) {
		if err := s.checkDestinations(ctx, tx, id, definitions[id]); err != nil {
			return err
		}
	}
	if err := s.checkConcurrencyLimits(ctx, tx); err != nil {
		return err
	}
	return s.checkDefinitions(ctx, tx)
}
