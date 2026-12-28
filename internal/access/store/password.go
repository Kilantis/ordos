package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"golang.org/x/crypto/bcrypt"
)

// ResetPassword preserves roles and revokes all user sessions.
func (s *Store) ResetPassword(ctx context.Context, user, password string) error {
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		return s.setPasswordTx(ctx, tx, user, hash)
	})
}

func (s *Store) setPasswordTx(ctx context.Context, tx *sql.Tx, user string, hash []byte) error {
	result, err := tx.ExecContext(ctx, "UPDATE "+s.identities+" SET password=? WHERE id=? AND kind='user'", hash, user)
	if err := requireRow(result, err); err != nil {
		return err
	}
	return s.revokeSessionsTx(ctx, tx, user)
}

func (s *Store) revokeSessionsTx(ctx context.Context, tx *sql.Tx, account string) error {
	_, err := tx.ExecContext(ctx, "DELETE FROM "+s.sessions+" WHERE account_id=?", account)
	return err
}

// ChangeOwnPassword verifies the current password and revokes all sessions.
func (s *Store) ChangeOwnPassword(ctx context.Context, user, current, next string, now time.Time) error {
	if err := checkPassword(next); err != nil {
		return err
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
		return s.revokeSessionsTx(ctx, tx, user)
	})
}

// RecoverAdministrator is available only to local installation commands.
// Unlike password reset, it can recreate a deleted user and restore its role.
func (s *Store) RecoverAdministrator(ctx context.Context, user, password string) error {
	if err := access.CheckIdentityID(user); err != nil {
		return err
	}
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		err := s.createIdentityTx(ctx, tx, access.Identity{ID: user, Kind: "user", Enabled: true}, hash)
		if errors.Is(err, access.ErrIdentityExists) {
			if _, err := tx.ExecContext(ctx, "UPDATE "+s.identities+" SET enabled=1 WHERE id=? AND kind='user'", user); err != nil {
				return err
			}
			err = s.setPasswordTx(ctx, tx, user, hash)
		}
		if err != nil {
			return err
		}
		_, err = s.addAssignmentTx(ctx, tx, user, access.Assignment{Role: access.RoleOperator}, user)
		return err
	})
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

// An administrator is an enabled user who may change bindings.
func (s *Store) hasAdministratorTx(ctx context.Context, tx *sql.Tx) (bool, error) {
	bindings, err := s.bindingsTx(ctx, tx, "principal IN (SELECT id FROM "+s.identities+" WHERE kind='user' AND enabled=1)")
	if err != nil {
		return false, err
	}
	for _, binding := range bindings {
		grants, err := s.resolveGrantsTx(ctx, tx, binding.Roles)
		if err != nil {
			return false, err
		}
		if (access.Caller{Grants: grants}).Holds(access.IAMBindingsUpdate) {
			return true, nil
		}
	}
	return false, nil
}
