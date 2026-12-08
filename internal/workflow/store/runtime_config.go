package store

import (
	"context"
	"database/sql"
	"errors"

	"code.kilantis.com/ordos/internal/workflow"
)

func (s *Store[J]) GetRunConfig(ctx context.Context, id string) (workflow.Config, bool, error) {
	return s.readConfig(ctx, "run", id)
}
func (s *Store[J]) GetJobRunConfig(ctx context.Context, id string) (workflow.Config, bool, error) {
	return s.readConfig(ctx, "job", id)
}

func (s *Store[J]) readConfig(ctx context.Context, kind, id string) (workflow.Config, bool, error) {
	var value workflow.Config
	var found bool
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		var encoded string
		err := tx.QueryRowContext(ctx, "SELECT value FROM "+s.tables.runtimeConfig+" WHERE kind=? AND id=?", kind, id).Scan(&encoded)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		value, err = readJSON[workflow.Config](encoded)
		found = err == nil
		return err
	})
	return value, found, err
}

func (s *Store[J]) captureConfig(ctx context.Context, tx *sql.Tx, kind, id string, config []workflow.Config) error {
	if len(config) == 0 {
		return nil
	}
	encoded, err := writeJSON(config[0])
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO "+s.tables.runtimeConfig+"(kind,id,value) VALUES(?,?,?) ON CONFLICT(kind,id) DO NOTHING", kind, id, encoded)
	return err
}
