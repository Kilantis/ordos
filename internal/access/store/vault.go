package store

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/db"
)

// Vault encrypts secret values with an installation key kept outside the
// database. It also stores project variables, which are not credentials and
// stay in clear text, so one attempt captures both kinds in one transaction.
// Configure deletion checks before serving requests.
type Vault struct {
	database            *db.Database
	prefix              string
	aead                cipher.AEAD
	deleteCheck         func(context.Context, *sql.Tx, string) error
	variableDeleteCheck func(context.Context, *sql.Tx, string) error
	variableCreateCheck func(context.Context, *sql.Tx, string) error
}

func NewVault(database *db.Database, prefix string, masterKey []byte) (*Vault, error) {
	if err := checkPrefix(prefix); err != nil {
		return nil, err
	}
	if len(masterKey) != 32 {
		return nil, fmt.Errorf("master key must contain exactly 32 bytes")
	}
	block, err := aes.NewCipher(masterKey)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Vault{database: database, prefix: prefix, aead: aead}, nil
}

func (v *Vault) SetSecretDeleteCheck(check func(context.Context, *sql.Tx, string) error) {
	v.deleteCheck = check
}

func (v *Vault) seal(kind, key string, value []byte) []byte {
	nonce := make([]byte, v.aead.NonceSize())
	rand.Read(nonce)
	return v.aead.Seal(nonce, nonce, value, []byte(v.prefix+kind+"\x00"+key))
}

func (v *Vault) open(kind, key string, sealed []byte) ([]byte, error) {
	n := v.aead.NonceSize()
	if len(sealed) < n {
		return nil, fmt.Errorf("cannot decrypt stored credential")
	}
	plain, err := v.aead.Open(nil, sealed[:n], sealed[n:], []byte(v.prefix+kind+"\x00"+key))
	if err != nil {
		return nil, fmt.Errorf("cannot decrypt stored credential")
	}
	return plain, nil
}

func (v *Vault) audit(ctx context.Context, tx *sql.Tx, actor, operation, key string) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO "+v.prefix+"auth_secret_audit(actor,operation,key,at) VALUES(?,?,?,?)", actor, operation, key, time.Now().UnixNano())
	return err
}

// PutSecret creates or replaces a secret. Fails with access.ErrNoSecret
// unless the key already exists, or allowMissing is set to create it.
func (v *Vault) PutSecret(ctx context.Context, key, value, actor string, allowMissing bool) error {
	if err := access.CheckSecret(key, value); err != nil {
		return err
	}
	sealed := v.seal("secret", key, []byte(value))
	return v.database.Write(ctx, func(tx *sql.Tx) error {
		if allowMissing {
			_, err := tx.ExecContext(ctx, "INSERT INTO "+v.prefix+"auth_secrets(key,ciphertext,updated_at) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET ciphertext=excluded.ciphertext,updated_at=excluded.updated_at", key, sealed, time.Now().UnixNano())
			if err != nil {
				return err
			}
		} else {
			result, err := tx.ExecContext(ctx, "UPDATE "+v.prefix+"auth_secrets SET ciphertext=?,updated_at=? WHERE key=?", sealed, time.Now().UnixNano(), key)
			if err != nil {
				return err
			}
			count, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if count == 0 {
				return access.ErrNoSecret
			}
		}
		return v.audit(ctx, tx, actor, "secret.put", key)
	})
}

func (v *Vault) DeleteSecret(ctx context.Context, key, actor string) error {
	return v.database.Write(ctx, func(tx *sql.Tx) error {
		if v.deleteCheck != nil {
			if err := v.deleteCheck(ctx, tx, key); err != nil {
				return err
			}
		}
		result, err := tx.ExecContext(ctx, "DELETE FROM "+v.prefix+"auth_secrets WHERE key=?", key)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count == 0 {
			return access.ErrNoSecret
		}
		return v.audit(ctx, tx, actor, "secret.delete", key)
	})
}

func (v *Vault) ListSecrets(ctx context.Context, query access.CredentialQuery) ([]access.SecretMetadata, error) {
	if query.Limit < 1 || query.Limit > 200 {
		return nil, access.ErrInvalidSecret
	}
	direction, comparison := "ASC", ">"
	if query.Descending {
		direction, comparison = "DESC", "<"
	}
	out := []access.SecretMetadata{}
	err := v.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT key,updated_at FROM "+v.prefix+"auth_secrets WHERE (?='' OR key"+comparison+"?) AND instr(lower(key),lower(?))>0 ORDER BY key "+direction+" LIMIT ?", query.After, query.After, query.Filter, query.Limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item access.SecretMetadata
			var at int64
			if err := rows.Scan(&item.Key, &at); err != nil {
				return err
			}
			item.UpdatedAt = time.Unix(0, at).UTC()
			out = append(out, item)
		}
		return rows.Err()
	})
	return out, err
}

func (v *Vault) readSecret(ctx context.Context, tx *sql.Tx, key string) (string, error) {
	var sealed []byte
	err := tx.QueryRowContext(ctx, "SELECT ciphertext FROM "+v.prefix+"auth_secrets WHERE key=?", key).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", access.ErrNoSecret
	}
	if err != nil {
		return "", err
	}
	plain, err := v.open("secret", key, sealed)
	return string(plain), err
}

// ResolveSecrets is an internal resolver; management APIs expose only metadata.
func (v *Vault) ResolveSecrets(ctx context.Context) (map[string]string, error) {
	var out map[string]string
	err := v.database.Read(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = v.ResolveSecretsTx(ctx, tx)
		return err
	})
	return out, err
}

// ResolveSecretsTx resolves values within a declaration validation transaction.
func (v *Vault) ResolveSecretsTx(ctx context.Context, tx *sql.Tx) (map[string]string, error) {
	out := map[string]string{}
	rows, err := tx.QueryContext(ctx, "SELECT key,ciphertext FROM "+v.prefix+"auth_secrets")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var sealed []byte
		if err := rows.Scan(&key, &sealed); err != nil {
			return nil, err
		}
		plain, err := v.open("secret", key, sealed)
		if err != nil {
			return nil, err
		}
		out[key] = string(plain)
	}
	return out, rows.Err()
}

func (v *Vault) ListAudit(ctx context.Context, query access.AuditQuery) ([]access.SecretAudit, error) {
	if query.Limit < 1 || query.Limit > 200 {
		return nil, access.ErrInvalidSecret
	}
	direction, comparison := "ASC", ">"
	if query.Descending {
		direction, comparison = "DESC", "<"
	}
	out := []access.SecretAudit{}
	err := v.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT id,actor,operation,key,at FROM "+v.prefix+"auth_secret_audit WHERE (?=0 OR id"+comparison+"?) AND instr(lower(key),lower(?))>0 AND instr(lower(actor),lower(?))>0 AND (?='' OR operation=?) ORDER BY id "+direction+" LIMIT ?", query.After, query.After, query.Resource, query.Actor, query.Operation, query.Operation, query.Limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a access.SecretAudit
			var at int64
			if err := rows.Scan(&a.ID, &a.Actor, &a.Operation, &a.Key, &at); err != nil {
				return err
			}
			a.At = time.Unix(0, at).UTC()
			out = append(out, a)
		}
		return rows.Err()
	})
	return out, err
}
