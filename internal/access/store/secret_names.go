package store

import (
	"context"
	"database/sql"
)

// ResolveSecretNames decrypts only the secrets needed by this operation.
func (v *Vault) ResolveSecretNames(ctx context.Context, names []string) (map[string]string, error) {
	values := make(map[string]string, len(names))
	err := v.database.Read(ctx, func(tx *sql.Tx) error {
		for _, name := range names {
			if _, exists := values[name]; exists {
				continue
			}
			value, err := v.readSecret(ctx, tx, name)
			if err != nil {
				return err
			}
			values[name] = value
		}
		return nil
	})
	return values, err
}
