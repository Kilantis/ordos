package store

import (
	"context"
	"database/sql"
	"fmt"

	"golang.org/x/crypto/bcrypt"

	"code.kilantis.com/ordos/internal/access"
)

// InitializeAdministrator creates the first account once, in the same transaction as its marker.
// The marker survives account deletion and prevents startup from restoring old credentials.
func (s *Store) InitializeAdministrator(ctx context.Context, id, password string) error {
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		table := s.identities + "_initialization"
		var done bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM "+table+")").Scan(&done); err != nil {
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
			if len(password) < 12 || len(password) > 72 {
				return fmt.Errorf("initial-password must contain 12 to 72 bytes")
			}
			hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, "INSERT INTO "+s.identities+" (id,kind,roles,password) VALUES (?,'user',?,?)", id, `["operator"]`, hash)
			if err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO "+table+" VALUES (1)")
		return err
	})
}
