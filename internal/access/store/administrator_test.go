//go:build integration

package store_test

import (
	"errors"
	"testing"

	"code.kilantis.com/ordos/internal/access"
)

func TestAdministrator_LastUserCannotBeRemovedOrDemoted(t *testing.T) {
	s, _ := authStore(t)
	admin := access.Identity{ID: "admin", Kind: "user", Roles: []access.Role{access.RoleOperator}}
	if err := s.SaveIdentity(t.Context(), admin, "correct horse battery", true); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteIdentity(t.Context(), admin.ID, "user"); !errors.Is(err, access.ErrLastAdministrator) {
		t.Fatalf("delete = %v", err)
	}
	admin.Roles = []access.Role{access.RoleViewer}
	if err := s.SaveIdentity(t.Context(), admin, "", false); !errors.Is(err, access.ErrLastAdministrator) {
		t.Fatalf("demote = %v", err)
	}
	if err := s.RecoverAdministrator(t.Context(), "backup", "another correct password"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteIdentity(t.Context(), admin.ID, "user"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteIdentity(t.Context(), "backup", "user"); !errors.Is(err, access.ErrLastAdministrator) {
		t.Fatalf("backup delete = %v", err)
	}
}

func TestAdministrator_ConcurrentRemovalsKeepOne(t *testing.T) {
	s, _ := authStore(t)
	for _, id := range []string{"one", "two"} {
		if err := s.RecoverAdministrator(t.Context(), id, "correct horse battery"); err != nil {
			t.Fatal(err)
		}
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, id := range []string{"one", "two"} {
		go func() { <-start; results <- s.DeleteIdentity(t.Context(), id, "user") }()
	}
	close(start)
	success, refused := 0, 0
	for range 2 {
		err := <-results
		if err == nil {
			success++
		} else if errors.Is(err, access.ErrLastAdministrator) {
			refused++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || refused != 1 {
		t.Fatalf("success=%d refused=%d", success, refused)
	}
}
