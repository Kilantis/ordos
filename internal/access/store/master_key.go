package store

import (
	"context"
	"crypto/cipher"
	"database/sql"
	"errors"
	"fmt"
)

// ErrUnreadable reports a stored credential that the key cannot decrypt.
var ErrUnreadable = errors.New("cannot decrypt stored credential")

// sealedTables lists every table with values encrypted under the master key.
// The kind and the identifying column authenticate each value.
var sealedTables = []struct{ name, column, kind string }{
	{"auth_secrets", "key", "secret"},
	{"auth_attempt_secrets", "execution_id", "attempt"},
	{"auth_registries", "host", "registry"},
	{"auth_signing_keys", "id", "signing"},
	{"auth_workload_keys", "id", "workload"},
}

// sealedPage bounds the values held in memory while replacing the master key.
const sealedPage = 200

// ReplaceMasterKey re-encrypts credentials that still use the previous key
// and returns the number changed. If neither key can decrypt a credential,
// the transaction rolls back changes across all tables.
func (v *Vault) ReplaceMasterKey(ctx context.Context, previous []byte) (int, error) {
	former, err := newAEAD(previous)
	if err != nil {
		return 0, err
	}
	replaced := 0
	err = v.database.Write(ctx, func(tx *sql.Tx) error {
		for _, table := range sealedTables {
			count, err := v.replaceTable(ctx, tx, former, table.name, table.column, table.kind)
			if err != nil {
				return err
			}
			replaced += count
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return replaced, nil
}

func (v *Vault) replaceTable(ctx context.Context, tx *sql.Tx, former cipher.AEAD, table, column, kind string) (int, error) {
	replaced, after := 0, ""
	for {
		page, err := v.sealedAfter(ctx, tx, table, column, after)
		if err != nil {
			return 0, err
		}
		for _, item := range page {
			after = item.id
			if _, err := v.open(kind, item.id, item.ciphertext); err == nil {
				continue
			}
			plain, err := v.openWith(former, kind, item.id, item.ciphertext)
			if err != nil {
				return 0, fmt.Errorf("%s %q: %w", kind, item.id, err)
			}
			if _, err := tx.ExecContext(ctx, "UPDATE "+v.prefix+table+" SET ciphertext=? WHERE "+column+"=?", v.seal(kind, item.id, plain), item.id); err != nil {
				return 0, err
			}
			replaced++
		}
		if len(page) < sealedPage {
			return replaced, nil
		}
	}
}

type sealedValue struct {
	id         string
	ciphertext []byte
}

func (v *Vault) sealedAfter(ctx context.Context, tx *sql.Tx, table, column, after string) ([]sealedValue, error) {
	rows, err := tx.QueryContext(ctx, "SELECT "+column+",ciphertext FROM "+v.prefix+table+" WHERE "+column+">? ORDER BY "+column+" LIMIT ?", after, sealedPage)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var page []sealedValue
	for rows.Next() {
		var item sealedValue
		if err := rows.Scan(&item.id, &item.ciphertext); err != nil {
			return nil, err
		}
		page = append(page, item)
	}
	return page, rows.Err()
}
