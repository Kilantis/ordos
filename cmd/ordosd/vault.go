package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"code.kilantis.com/ordos/internal/access"
	authstore "code.kilantis.com/ordos/internal/access/store"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/settings"
)

// openVault rotates the master key when requested. On ordinary startup, the
// existing signing keys let us check the master key before creating new keys.
func openVault(ctx context.Context, database *db.Database, config settings.Settings, log *slog.Logger) (*authstore.Vault, error) {
	vault, err := authstore.NewVault(database, "ordos_", config.MasterKey)
	if err != nil {
		return nil, err
	}
	if len(config.PreviousMasterKey) > 0 {
		replaced, err := vault.ReplaceMasterKey(ctx, config.PreviousMasterKey)
		if errors.Is(err, authstore.ErrUnreadable) {
			return nil, fmt.Errorf("%s: neither master-key nor previous-master-key decrypts every stored credential: %w", config.SecretsFile, err)
		}
		if err != nil {
			return nil, fmt.Errorf("replacing the master key: %w", err)
		}
		log.Info("master-key encrypts every stored credential; remove previous-master-key", "reencrypted", replaced)
	}
	_, _, err = vault.SigningKeys(ctx)
	if errors.Is(err, authstore.ErrUnreadable) {
		return nil, fmt.Errorf("%s: field master-key: it does not decrypt the stored credentials; after changing it, set previous-master-key to the former key: %w", config.SecretsFile, err)
	}
	if err != nil && !errors.Is(err, access.ErrNoSigningKey) {
		return nil, err
	}
	if err := vault.EnsureSigningKey(ctx); err != nil {
		return nil, err
	}
	if err := vault.EnsureWorkloadKey(ctx); err != nil {
		return nil, err
	}
	return vault, nil
}
