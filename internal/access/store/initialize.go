package store

import (
	"context"
	"database/sql"
	"fmt"

	"code.kilantis.com/ordos/internal/access"
)

// Initialized reports whether the first administrator was set up, even if
// that account was later removed.
func (s *Store) Initialized(ctx context.Context) (bool, error) {
	var done bool
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		return s.initialized(ctx, tx, &done)
	})
	return done, err
}

func (s *Store) initialized(ctx context.Context, tx *sql.Tx, done *bool) error {
	return tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM "+s.identities+"_initialization)").Scan(done)
}

// InitializeAdministrator creates the first account once, in the same transaction as its marker.
// The marker survives account deletion and prevents startup from restoring old credentials.
func (s *Store) InitializeAdministrator(ctx context.Context, id, password string) error {
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		table := s.identities + "_initialization"
		var done bool
		if err := s.initialized(ctx, tx, &done); err != nil {
			return err
		}
		if done {
			return nil
		}
		var existing bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM "+s.identities+")").Scan(&existing); err != nil {
			return err
		}
		if !existing {
			if err := access.CheckIdentityID(id); err != nil {
				return err
			}
			hash, err := hashPassword(password)
			if err != nil {
				return fmt.Errorf("initial password: %w", err)
			}
			if err := s.createIdentityTx(ctx, tx, access.Identity{ID: id, Kind: "user", Enabled: true}, hash); err != nil {
				return err
			}
			if _, err := s.addAssignmentTx(ctx, tx, id, access.Assignment{Role: access.RoleOperator}, id); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO "+table+" VALUES (1)")
		return err
	})
}
