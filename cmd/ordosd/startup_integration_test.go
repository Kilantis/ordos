//go:build integration

package main

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	authstore "code.kilantis.com/ordos/internal/access/store"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/settings"
)

// Startup fixtures use the same configuration reader and preparation as the command.
func startupFixture(t *testing.T) (string, settings.Settings) {
	t.Helper()
	dir := t.TempDir()
	text := strings.ReplaceAll(validConfig, "data/", filepath.Join(dir, "data")+"/") +
		"data-directory: " + filepath.Join(dir, "data") + "\n" +
		"secrets-file: " + filepath.Join(dir, "secrets.yaml") + "\n"
	for name, content := range map[string]string{
		"config.yaml":  text,
		"secrets.yaml": validSecrets + "initial-password: initial private password\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	config, err := settings.ReadFile(filepath.Join(dir, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := prepareFiles(config); err != nil {
		t.Fatal(err)
	}
	s, err := open(t.Context(), dir, config, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	accounts, err := authstore.New(s.database, "ordos_")
	if err != nil {
		t.Fatal(err)
	}
	if err := accounts.InitializeAdministrator(t.Context(), config.InitialAdmin, config.InitialPassword); err != nil {
		t.Fatal(err)
	}
	return dir, config
}

func TestConfiguredRecoveryRestoresAdministratorAndRevokesSessions(t *testing.T) {
	dir, config := startupFixture(t)
	database, err := db.Open(t.Context(), config.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	accounts, err := authstore.New(database, "ordos_")
	if err != nil {
		t.Fatal(err)
	}
	login, err := accounts.Login(t.Context(), "admin", config.InitialPassword, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"recover-admin", "admin", "--config", filepath.Join(dir, "config.yaml")}); err != nil {
		t.Fatal(err)
	}
	if _, err := accounts.Authenticate(t.Context(), login.Token, login.CSRF, true, true, time.Now()); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("recovery retained the old session: %v", err)
	}
	// Local corruption or an old database can have no administrator despite API guards.
	recoverySQL(t, database, "DELETE FROM ordos_auth_identities")
	if err := accounts.InitializeAdministrator(t.Context(), "admin", config.InitialPassword); err != nil {
		t.Fatal(err)
	}
	if ready, err := accounts.HasAdministrator(t.Context()); err != nil || ready {
		t.Fatalf("startup recreated deleted administrator: %v", err)
	}
	if err := run([]string{"recover-admin", "restored", "--config", filepath.Join(dir, "config.yaml")}); err != nil {
		t.Fatal(err)
	}
	if _, err := accounts.Login(t.Context(), "restored", config.InitialPassword, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestStartupRejectsMissingOrInvalidConfigurationBeforeWritingData(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := run(nil); err == nil {
		t.Fatal("missing config accepted")
	}
	if err := os.WriteFile("config.yaml", []byte("listen: []\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run(nil); err == nil {
		t.Fatal("invalid config accepted")
	}
	if _, err := os.Stat("data"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid configuration created data: %v", err)
	}
}
