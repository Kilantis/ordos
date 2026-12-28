//go:build integration

package store_test

import (
	"encoding/hex"
	"errors"
	"testing"

	"code.kilantis.com/ordos/internal/access"
)

func TestServicePublicIDSurvivesEditsAndKeyRotation(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	if err := s.CreateIdentity(ctx, access.Identity{ID: "builder", Kind: "service", Enabled: true}, ""); err != nil {
		t.Fatal(err)
	}
	original, err := s.GetIdentity(ctx, "builder", "service")
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := hex.DecodeString(original.PublicID)
	if err != nil || len(decoded) != 16 {
		t.Fatalf("public ID = %q", original.PublicID)
	}
	name := "Build service"
	if err := s.UpdateIdentity(ctx, "builder", "service", access.IdentityPatch{Name: &name}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"old", "new"} {
		_, public, err := access.GenerateServiceCredentials("builder", id)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.PutKey(ctx, "builder", id, public); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.DeleteKey(ctx, "builder", "old"); err != nil {
		t.Fatal(err)
	}
	current, err := s.GetServiceAccountByPublicID(ctx, original.PublicID)
	if err != nil || current.ID != "builder" || current.Name != name || current.PublicID != original.PublicID {
		t.Fatalf("account = %+v, %v", current, err)
	}
	for _, id := range []string{"builder", ""} {
		if _, err := s.GetServiceAccountByPublicID(ctx, id); !errors.Is(err, access.ErrNoIdentity) {
			t.Fatalf("accepted login %q: %v", id, err)
		}
	}
	if err := s.CreateIdentity(ctx, access.Identity{ID: "alice", Kind: "user", Enabled: true}, "administrator password"); err != nil {
		t.Fatal(err)
	}
	user, err := s.GetIdentity(ctx, "alice", "user")
	if err != nil || user.PublicID != "" {
		t.Fatalf("user = %+v, %v", user, err)
	}
	if _, err := s.GetServiceAccountByPublicID(ctx, "alice"); !errors.Is(err, access.ErrNoIdentity) {
		t.Fatalf("accepted user: %v", err)
	}
}
