package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/access"
)

// PutRegistry stores or replaces the credential for one registry host.
// Replacing a credential takes effect on the next image pull: credentials are
// resolved when a job launches, not captured with the run. Fails with
// access.ErrNoRegistry unless the host already has a credential, or
// allowMissing is set to create it.
func (v *Vault) PutRegistry(ctx context.Context, host, username, password, actor string, allowMissing bool) error {
	host = strings.ToLower(strings.TrimSpace(host))
	if err := access.CheckRegistry(host, username, password); err != nil {
		return err
	}
	sealed := v.seal("registry", host, []byte(password))
	return v.database.Write(ctx, func(tx *sql.Tx) error {
		if allowMissing {
			_, err := tx.ExecContext(ctx,
				"INSERT INTO "+v.prefix+"auth_registries(host,username,ciphertext,updated_at) VALUES(?,?,?,?)"+
					" ON CONFLICT(host) DO UPDATE SET username=excluded.username,ciphertext=excluded.ciphertext,updated_at=excluded.updated_at",
				host, username, sealed, time.Now().UnixNano())
			if err != nil {
				return err
			}
		} else {
			result, err := tx.ExecContext(ctx, "UPDATE "+v.prefix+"auth_registries SET username=?,ciphertext=?,updated_at=? WHERE host=?", username, sealed, time.Now().UnixNano(), host)
			if err != nil {
				return err
			}
			count, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if count == 0 {
				return access.ErrNoRegistry
			}
		}
		return v.audit(ctx, tx, actor, "registry.put", host)
	})
}

// DeleteRegistry removes a credential, returning ErrNoRegistry if the host has
// none. Images from that host are pulled anonymously afterwards.
func (v *Vault) DeleteRegistry(ctx context.Context, host, actor string) error {
	host = strings.ToLower(strings.TrimSpace(host))
	return v.database.Write(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, "DELETE FROM "+v.prefix+"auth_registries WHERE host=?", host)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count == 0 {
			return access.ErrNoRegistry
		}
		return v.audit(ctx, tx, actor, "registry.delete", host)
	})
}

// ListRegistries pages configured hosts in name order, without their passwords.
func (v *Vault) ListRegistries(ctx context.Context, query access.CredentialQuery) ([]access.RegistryMetadata, error) {
	if query.Limit < 1 || query.Limit > 200 {
		return nil, access.ErrInvalidRegistry
	}
	direction, comparison := "ASC", ">"
	if query.Descending {
		direction, comparison = "DESC", "<"
	}
	out := []access.RegistryMetadata{}
	err := v.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx,
			"SELECT host,username,updated_at FROM "+v.prefix+"auth_registries WHERE (?='' OR host"+comparison+"?) AND instr(lower(host),lower(?))>0 ORDER BY host "+direction+" LIMIT ?", query.After, query.After, query.Filter, query.Limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item access.RegistryMetadata
			var at int64
			if err := rows.Scan(&item.Host, &item.Username, &at); err != nil {
				return err
			}
			item.UpdatedAt = time.Unix(0, at).UTC()
			out = append(out, item)
		}
		return rows.Err()
	})
	return out, err
}

// ResolveRegistries returns every credential, including its password, for the
// launch path. Callers must not put these values in errors, logs or container
// specifications.
func (v *Vault) ResolveRegistries(ctx context.Context) ([]access.RegistryCredential, error) {
	var resolved []access.RegistryCredential
	err := v.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT host,username,ciphertext FROM "+v.prefix+"auth_registries ORDER BY host")
		if err != nil {
			return err
		}
		defer rows.Close()
		resolved = nil
		for rows.Next() {
			var host, username string
			var sealed []byte
			if err := rows.Scan(&host, &username, &sealed); err != nil {
				return err
			}
			password, err := v.open("registry", host, sealed)
			if err != nil {
				return fmt.Errorf("registry %s: %w", host, err)
			}
			resolved = append(resolved, access.RegistryCredential{Host: host, Username: username, Password: string(password)})
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return resolved, nil
}
