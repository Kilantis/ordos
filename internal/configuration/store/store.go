// Package store persists runtime settings in one transactionally updated row.
package store

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"

	"code.kilantis.com/ordos/internal/configuration"
	"code.kilantis.com/ordos/internal/db"
)

//go:embed schema
var schema embed.FS

func Schema(prefix string) (string, fs.FS, error) {
	if err := checkPrefix(prefix); err != nil {
		return "", nil, err
	}
	files, err := fs.Sub(schema, "schema")
	return "configuration-store:" + prefix, schemaFS{FS: files, prefix: prefix}, err
}

type Store struct {
	database *db.Database
	table    string
	update   func(context.Context, *sql.Tx, configuration.Settings) error
}

func New(database *db.Database, prefix string) (*Store, error) {
	if err := checkPrefix(prefix); err != nil {
		return nil, err
	}
	return &Store{database: database, table: prefix + "runtime_settings"}, nil
}

// SetUpdater installs related SQL changes before serving requests. The callback
// runs inside Patch's transaction; its failure also rolls back the settings.
func (s *Store) SetUpdater(update func(context.Context, *sql.Tx, configuration.Settings) error) {
	s.update = update
}

// Get seeds defaults on the first read and preserves them across restarts.
func (s *Store) Get(ctx context.Context) (configuration.Settings, error) {
	var result configuration.Settings
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		var err error
		result, err = s.read(ctx, tx)
		return err
	})
	if errors.Is(err, sql.ErrNoRows) {
		err = s.database.Write(ctx, func(tx *sql.Tx) error {
			var err error
			result, err = s.read(ctx, tx)
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			result = configuration.Defaults()
			return s.write(ctx, tx, result)
		})
	}
	return result, err
}

func (s *Store) Patch(ctx context.Context, patch configuration.Patch) (configuration.Settings, error) {
	var result configuration.Settings
	err := s.database.Write(ctx, func(tx *sql.Tx) error {
		current, err := s.read(ctx, tx)
		if errors.Is(err, sql.ErrNoRows) {
			current = configuration.Defaults()
		} else if err != nil {
			return err
		}
		result, err = patch.Apply(current)
		if err != nil {
			return err
		}
		if err = s.write(ctx, tx, result); err != nil {
			return err
		}
		if s.update != nil {
			return s.update(ctx, tx, result)
		}
		return nil
	})
	return result, err
}

func (s *Store) read(ctx context.Context, tx *sql.Tx) (configuration.Settings, error) {
	var encoded string
	err := tx.QueryRowContext(ctx, "SELECT value FROM "+s.table+" WHERE id=1").Scan(&encoded)
	if err != nil {
		return configuration.Settings{}, err
	}
	result := configuration.Defaults()
	if err = json.Unmarshal([]byte(encoded), &result); err != nil {
		return configuration.Settings{}, fmt.Errorf("reading runtime settings: %w", err)
	}
	return result, result.Check()
}

func (s *Store) write(ctx context.Context, tx *sql.Tx, value configuration.Settings) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO "+s.table+"(id,value) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET value=excluded.value", string(encoded))
	return err
}

// GetTx reads settings in the caller's transaction when capturing run context.
func (s *Store) GetTx(ctx context.Context, tx *sql.Tx) (configuration.Settings, error) {
	value, err := s.read(ctx, tx)
	if errors.Is(err, sql.ErrNoRows) {
		return configuration.Defaults(), nil
	}
	return value, err
}
