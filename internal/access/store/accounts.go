package store

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
	"fmt"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/access"
)

func (s *Store) GetIdentity(ctx context.Context, id, kind string) (access.Identity, error) {
	var account access.Identity
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, "SELECT id,kind,name,enabled,public_id FROM "+s.identities+" WHERE id=? AND kind=?", id, kind).Scan(&account.ID, &account.Kind, &account.Name, &account.Enabled, &account.PublicID)
		if errors.Is(err, sql.ErrNoRows) {
			return access.ErrNoIdentity
		}
		if err != nil {
			return err
		}
		account.Roles, err = s.assignmentsTx(ctx, tx, access.AccountPrincipal(account.Kind, account.ID))
		return err
	})
	return account, err
}

func (s *Store) UpdateIdentity(ctx context.Context, id, kind string, patch access.IdentityPatch) error {
	if patch.Name != nil && (!utf8.ValidString(*patch.Name) || utf8.RuneCountInString(*patch.Name) > 200) {
		return fmt.Errorf("%w: name must contain at most 200 characters", access.ErrInvalidIdentity)
	}
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		return s.keepAdministrator(ctx, tx, func() error {
			result, err := tx.ExecContext(ctx, "UPDATE "+s.identities+" SET name=COALESCE(?,name),enabled=COALESCE(?,enabled) WHERE id=? AND kind=?", patch.Name, patch.Enabled, id, kind)
			if err := requireRow(result, err); err != nil {
				return err
			}
			if patch.Enabled == nil || *patch.Enabled {
				return nil
			}
			return s.revokeSessionsTx(ctx, tx, id)
		})
	})
}

func (s *Store) GetKey(ctx context.Context, account, id string) (access.ServiceKey, error) {
	key := access.ServiceKey{ID: id}
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		var public []byte
		if err := tx.QueryRowContext(ctx, "SELECT public_key FROM "+s.keys+" WHERE account_id=? AND key_id=?", account, id).Scan(&public); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return access.ErrNoIdentity
			}
			return err
		}
		var err error
		key.PublicKey, err = access.EncodeServicePublicKey(ed25519.PublicKey(public))
		return err
	})
	return key, err
}

// GetServiceAccountByPublicID resolves a public JWKS address without accepting a login.
func (s *Store) GetServiceAccountByPublicID(ctx context.Context, publicID string) (access.Identity, error) {
	var account access.Identity
	if publicID == "" {
		return account, access.ErrNoIdentity
	}
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, "SELECT id,kind,name,enabled,public_id FROM "+s.identities+" WHERE public_id=? AND kind='service'", publicID).Scan(&account.ID, &account.Kind, &account.Name, &account.Enabled, &account.PublicID)
		if errors.Is(err, sql.ErrNoRows) {
			return access.ErrNoIdentity
		}
		if err != nil {
			return err
		}
		account.Roles, err = s.assignmentsTx(ctx, tx, access.AccountPrincipal(account.Kind, account.ID))
		return err
	})
	return account, err
}
