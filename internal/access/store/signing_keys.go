package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"code.kilantis.com/ordos/internal/access"
)

// EnsureSigningKey initializes an empty registry once. It never rotates an
// existing installation's active key during startup.
func (v *Vault) EnsureSigningKey(ctx context.Context) error {
	return v.database.Write(ctx, func(tx *sql.Tx) error {
		var id string
		err := tx.QueryRowContext(ctx, "SELECT id FROM "+v.prefix+"auth_signing_keys WHERE retired_at IS NULL").Scan(&id)
		if err == nil {
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		_, err = v.rotateSigningKey(ctx, tx, "installation")
		return err
	})
}

func (v *Vault) rotateSigningKey(ctx context.Context, tx *sql.Tx, actor string) (access.SigningKeyMetadata, error) {
	key := make([]byte, 32)
	rand.Read(key)
	idBytes := make([]byte, 16)
	rand.Read(idBytes)
	now := time.Now().UTC()
	item := access.SigningKeyMetadata{ID: hex.EncodeToString(idBytes), Active: true, CreatedAt: now}
	if _, err := tx.ExecContext(ctx, "UPDATE "+v.prefix+"auth_signing_keys SET retired_at=? WHERE retired_at IS NULL", now.UnixNano()); err != nil {
		return item, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO "+v.prefix+"auth_signing_keys(id,ciphertext,created_at) VALUES(?,?,?)", item.ID, v.seal("signing", item.ID, key), now.UnixNano()); err != nil {
		return item, err
	}
	return item, v.audit(ctx, tx, actor, "signing-key.rotate", item.ID)
}

// RotateSigningKey changes the registry without managing a live signer.
// Servers use RotateSigningKeyring inside Signer.UpdateKeys instead.
func (v *Vault) RotateSigningKey(ctx context.Context, actor string) (access.SigningKeyMetadata, error) {
	out, _, _, err := v.RotateSigningKeyring(ctx, actor)
	return out, err
}

func (v *Vault) SigningKeys(ctx context.Context) (string, map[string][]byte, error) {
	var active string
	var keys map[string][]byte
	err := v.database.Read(ctx, func(tx *sql.Tx) error {
		var err error
		active, keys, err = v.signingKeys(ctx, tx)
		return err
	})
	return active, keys, err
}

func (v *Vault) signingKeys(ctx context.Context, tx *sql.Tx) (string, map[string][]byte, error) {
	active := ""
	keys := map[string][]byte{}
	rows, err := tx.QueryContext(ctx, "SELECT id,ciphertext,retired_at FROM "+v.prefix+"auth_signing_keys")
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var sealed []byte
		var retired sql.NullInt64
		if err := rows.Scan(&id, &sealed, &retired); err != nil {
			return "", nil, err
		}
		plain, err := v.open("signing", id, sealed)
		if err != nil {
			return "", nil, err
		}
		if len(plain) != 32 {
			return "", nil, fmt.Errorf("stored signing key must contain 32 bytes")
		}
		keys[id] = plain
		if !retired.Valid {
			active = id
		}
	}
	if err := rows.Err(); err != nil {
		return "", nil, err
	}
	if active == "" {
		return "", nil, access.ErrNoSigningKey
	}
	return active, keys, nil
}

func (v *Vault) ListSigningKeys(ctx context.Context, after string, limit int) ([]access.SigningKeyMetadata, error) {
	if limit < 1 || limit > 200 {
		return nil, access.ErrInvalidSecret
	}
	out := []access.SigningKeyMetadata{}
	err := v.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT id,created_at,retired_at FROM "+v.prefix+"auth_signing_keys WHERE id>? ORDER BY id LIMIT ?", after, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item access.SigningKeyMetadata
			var at int64
			var retired sql.NullInt64
			if err := rows.Scan(&item.ID, &at, &retired); err != nil {
				return err
			}
			item.CreatedAt = time.Unix(0, at).UTC()
			item.Active = !retired.Valid
			if retired.Valid {
				at := time.Unix(0, retired.Int64).UTC()
				item.RetiredAt = &at
			}
			out = append(out, item)
		}
		return rows.Err()
	})
	return out, err
}

func (v *Vault) DeleteSigningKey(ctx context.Context, id, actor string, force bool) error {
	_, _, err := v.DeleteSigningKeyring(ctx, id, actor, force)
	return err
}

func (v *Vault) deleteSigningKey(ctx context.Context, tx *sql.Tx, id, actor string, force bool) error {
	var retired sql.NullInt64
	err := tx.QueryRowContext(ctx, "SELECT retired_at FROM "+v.prefix+"auth_signing_keys WHERE id=?", id).Scan(&retired)
	if errors.Is(err, sql.ErrNoRows) {
		return access.ErrNoSigningKey
	}
	if err != nil {
		return err
	}
	if !retired.Valid || !force && time.Now().Before(time.Unix(0, retired.Int64).Add(access.JobTokenLifetime)) {
		return access.ErrSigningKeyInUse
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM "+v.prefix+"auth_signing_keys WHERE id=?", id); err != nil {
		return err
	}
	operation := "signing-key.delete"
	if force {
		operation = "signing-key.force-delete"
	}
	return v.audit(ctx, tx, actor, operation, id)
}

// RotateSigningKeyring returns validated key material from the transaction that
// performs rotation. Call inside Signer.UpdateKeys to publish it after commit.
func (v *Vault) RotateSigningKeyring(ctx context.Context, actor string) (access.SigningKeyMetadata, string, map[string][]byte, error) {
	var item access.SigningKeyMetadata
	var active string
	var keys map[string][]byte
	err := v.database.Write(ctx, func(tx *sql.Tx) error {
		var err error
		item, err = v.rotateSigningKey(ctx, tx, actor)
		if err != nil {
			return err
		}
		active, keys, err = v.signingKeys(ctx, tx)
		return err
	})
	return item, active, keys, err
}

// DeleteSigningKeyring validates the remaining keyring before committing removal.
func (v *Vault) DeleteSigningKeyring(ctx context.Context, id, actor string, force bool) (string, map[string][]byte, error) {
	var active string
	var keys map[string][]byte
	err := v.database.Write(ctx, func(tx *sql.Tx) error {
		if err := v.deleteSigningKey(ctx, tx, id, actor, force); err != nil {
			return err
		}
		var err error
		active, keys, err = v.signingKeys(ctx, tx)
		return err
	})
	return active, keys, err
}
