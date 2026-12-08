package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	authstore "code.kilantis.com/ordos/internal/access/store"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/settings"
)

func prepareFiles(c settings.Settings) error {
	for _, dir := range []string{c.DataDirectory, filepath.Dir(c.Database.Path)} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
	}
	if c.Store.Disk != nil {
		if err := os.MkdirAll(c.Store.Disk.Path, 0700); err != nil {
			return err
		}
	}
	return nil
}

func recoverConfigured(ctx context.Context, c settings.Settings, user string) error {
	if c.InitialPassword == "" {
		return errors.New("initial-password is required for recovery")
	}
	database, err := db.Open(ctx, c.Database)
	if err != nil {
		return err
	}
	defer database.Close()
	if err := migrateInstallation(ctx, database); err != nil {
		return err
	}
	accounts, err := authstore.New(database, "ordos_")
	if err != nil {
		return err
	}
	return accounts.RecoverAdministrator(ctx, user, c.InitialPassword)
}
