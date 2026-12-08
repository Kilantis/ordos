package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"code.kilantis.com/ordos/internal/corpus"
)

// CaptureRunContextTx belongs to the run creation transaction, including handovers.
func (s *Store) CaptureRunContextTx(ctx context.Context, tx *sql.Tx, runID string, languages corpus.Languages) error {
	normalized, err := languages.Normalize()
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(normalized)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO "+s.runContext+" (run_id,languages) VALUES (?,?)", runID, string(encoded))
	return err
}

func (s *Store) RunLanguages(ctx context.Context, runID string) (corpus.Languages, error) {
	var languages corpus.Languages
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		var encoded string
		if err := tx.QueryRowContext(ctx, "SELECT languages FROM "+s.runContext+" WHERE run_id=?", runID).Scan(&encoded); err != nil {
			return err
		}
		return json.Unmarshal([]byte(encoded), &languages)
	})
	if err != nil {
		return corpus.Languages{}, fmt.Errorf("read context for run %s: %w", runID, err)
	}
	return languages, nil
}
