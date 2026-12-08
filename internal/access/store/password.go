package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"golang.org/x/crypto/bcrypt"
)

// ResetPassword preserves roles and revokes all user sessions.
func (s *Store) ResetPassword(ctx context.Context, user, password string) error {
	if len(password) < 12 || len(password) > 72 {
		return fmt.Errorf("%w: password must contain 12 to 72 bytes", access.ErrInvalidIdentity)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, "UPDATE "+s.identities+" SET password=? WHERE id=? AND kind='user'", hash, user)
		if err := requireRow(result, err); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM "+s.sessions+" WHERE account_id=?", user)
		return err
	})
}

// ChangeOwnPassword verifies the current password and revokes all sessions.
func (s *Store) ChangeOwnPassword(ctx context.Context, user, current, next string, now time.Time) error {
	if len(next) < 12 || len(next) > 72 {
		return fmt.Errorf("%w: password must contain 12 to 72 bytes", access.ErrInvalidIdentity)
	}
	if err := s.logins.acquire(now); err != nil {
		return err
	}
	defer s.logins.release()
	var stored []byte
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT password FROM "+s.identities+" WHERE id=? AND kind='user'", user).Scan(&stored)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return access.ErrCredentials
	}
	if err != nil {
		return err
	}
	if bcrypt.CompareHashAndPassword(stored, []byte(current)) != nil {
		return access.ErrCredentials
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(next), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		// Refuse if another request has changed the password since verification.
		result, err := tx.ExecContext(ctx, "UPDATE "+s.identities+" SET password=? WHERE id=? AND kind='user' AND password=?", hash, user, stored)
		if err != nil {
			return err
		}
		changed, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if changed != 1 {
			return access.ErrCredentials
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM "+s.sessions+" WHERE account_id=?", user)
		return err
	})
}

// RecoverAdministrator is available only to local installation commands.
// Unlike password reset, it can recreate a deleted user and restore its role.
func (s *Store) RecoverAdministrator(ctx context.Context, user, password string) error {
	identity := access.Identity{ID: user, Kind: "user", Roles: []access.Role{access.RoleOperator}}
	err := s.SaveIdentity(ctx, identity, password, true)
	if errors.Is(err, access.ErrIdentityExists) {
		if err := s.SaveIdentity(ctx, identity, password, false); err != nil {
			return err
		}
		enabled := true
		return s.UpdateIdentity(ctx, user, "user", access.IdentityPatch{Enabled: &enabled})
	}
	return err
}

func (s *Store) HasAdministrator(ctx context.Context) (bool, error) {
	var found bool
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		var err error
		found, err = s.hasAdministratorTx(ctx, tx)
		return err
	})
	return found, err
}

func (s *Store) hasAdministratorTx(ctx context.Context, tx *sql.Tx) (bool, error) {
	rows, err := tx.QueryContext(ctx, "SELECT roles FROM "+s.identities+" WHERE kind='user' AND enabled=1")
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return false, err
		}
		var roles []access.Role
		if err := json.Unmarshal([]byte(data), &roles); err != nil {
			return false, err
		}
		manages, err := s.canManageIdentitiesTx(ctx, tx, roles)
		if err != nil {
			return false, err
		}
		if manages {
			return true, nil
		}
	}
	return false, rows.Err()
}
