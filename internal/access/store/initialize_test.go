//go:build integration

package store_test

import (
	"errors"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
)

func TestInitializationDoesNotRestoreCredentialsOrDeletedUser(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	if err := s.InitializeAdministrator(ctx, "admin", "short"); err == nil {
		t.Fatal("accepted an invalid initial password")
	}
	if err := s.InitializeAdministrator(ctx, "admin", "initial private password"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Login(ctx, "admin", "initial private password", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.RecoverAdministrator(ctx, "admin", "replacement private password"); err != nil {
		t.Fatal(err)
	}
	if err := s.InitializeAdministrator(ctx, "admin", "initial private password"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Login(ctx, "admin", "initial private password", time.Now()); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("initial password restored: %v", err)
	}
	if _, err := s.Login(ctx, "admin", "replacement private password", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.RecoverAdministrator(ctx, "backup", "backup private password"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteIdentity(ctx, "admin", "user"); err != nil {
		t.Fatal(err)
	}
	if err := s.InitializeAdministrator(ctx, "admin", "initial private password"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Login(ctx, "admin", "initial private password", time.Now()); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("deleted administrator restored: %v", err)
	}
}
