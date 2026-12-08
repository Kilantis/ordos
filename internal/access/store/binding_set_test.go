//go:build integration

package store_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
)

func TestRoleBindingsPreserveOtherRoles(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	for _, id := range []string{"alice", "bob"} {
		if err := s.SaveIdentity(ctx, access.Identity{ID: id, Kind: "service", Roles: []access.Role{access.RoleViewer}}, "", true); err != nil {
			t.Fatal(err)
		}
	}
	caller := access.Caller{Roles: []access.Role{access.RoleOperator}}
	scope := access.BindingScope{Role: access.RoleUser}
	first, err := s.ReadBindingSet(ctx, scope, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	assignments := []access.Binding{{Principal: "sa:alice", Roles: []access.Role{access.RoleUser}}}
	if err := s.EditBindingSet(ctx, scope, access.BindingEdit{Replace: &assignments, Condition: access.BindingCondition{ETag: first.ETag}}, caller); err != nil {
		t.Fatal(err)
	}
	alice, err := s.ReadBindingSet(ctx, access.BindingScope{Principal: "sa:alice"}, "", 100)
	if err != nil || len(alice.Items) != 1 || !slices.Contains(alice.Items[0].Roles, access.RoleViewer) || !slices.Contains(alice.Items[0].Roles, access.RoleUser) {
		t.Fatalf("alice: %+v %v", alice, err)
	}
	assignments[0].Principal = "sa:bob"
	if err := s.EditBindingSet(ctx, scope, access.BindingEdit{Replace: &assignments, Condition: access.BindingCondition{ETag: first.ETag}}, caller); !errors.Is(err, access.ErrBindingConflict) {
		t.Fatalf("stale replacement: %v", err)
	}
	current, err := s.ReadBindingSet(ctx, scope, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditBindingSet(ctx, scope, access.BindingEdit{Replace: &assignments, Condition: access.BindingCondition{ETag: current.ETag}}, caller); err != nil {
		t.Fatal(err)
	}
	alice, err = s.ReadBindingSet(ctx, access.BindingScope{Principal: "sa:alice"}, "", 100)
	if err != nil || len(alice.Items) != 1 || !slices.Equal(alice.Items[0].Roles, []access.Role{access.RoleViewer}) {
		t.Fatalf("other role lost: %+v %v", alice, err)
	}
}

func TestBindingReplacementRollsBack(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	if err := s.SaveIdentity(ctx, access.Identity{ID: "admin", Kind: "user", Roles: []access.Role{access.RoleOperator}}, "administrator password", true); err != nil {
		t.Fatal(err)
	}
	caller := access.Caller{Roles: []access.Role{access.RoleOperator}}
	before, err := s.ReadBindingSet(ctx, access.BindingScope{}, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	empty := []access.Binding{}
	err = s.EditBindingSet(ctx, access.BindingScope{}, access.BindingEdit{Replace: &empty, Condition: access.BindingCondition{ETag: before.ETag}}, caller)
	if !errors.Is(err, access.ErrLastAdministrator) {
		t.Fatalf("last admin: %v", err)
	}
	after, err := s.ReadBindingSet(ctx, access.BindingScope{}, "", 100)
	if err != nil || before.ETag != after.ETag {
		t.Fatalf("failed replacement changed assignments: %+v %v", after, err)
	}
	missing := []access.Binding{{Principal: "nobody", Roles: []access.Role{access.RoleViewer}}}
	err = s.EditBindingSet(ctx, access.BindingScope{Principal: "nobody"}, access.BindingEdit{Replace: &missing, Condition: access.BindingCondition{CreateOnly: true, AllowMissing: true}}, caller)
	if !errors.Is(err, access.ErrNoIdentity) {
		t.Fatalf("binding created identity: %v", err)
	}
}

func TestDisabledAdministratorDoesNotCount(t *testing.T) {
	s, _ := authStore(t)
	for _, id := range []string{"alice", "bob"} {
		if err := s.SaveIdentity(t.Context(), access.Identity{ID: id, Kind: "user", Roles: []access.Role{access.RoleOperator}}, "administrator password", true); err != nil {
			t.Fatal(err)
		}
	}
	disabled := false
	if err := s.UpdateIdentity(t.Context(), "alice", "user", access.IdentityPatch{Enabled: &disabled}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateIdentity(t.Context(), "bob", "user", access.IdentityPatch{Enabled: &disabled}); !errors.Is(err, access.ErrLastAdministrator) {
		t.Fatalf("disabled last admin: %v", err)
	}
	if err := s.DeleteIdentity(t.Context(), "bob", "user"); !errors.Is(err, access.ErrLastAdministrator) {
		t.Fatalf("deleted last admin: %v", err)
	}
}

func TestClearingBindingsKeepsAccount(t *testing.T) {
	s, _ := authStore(t)
	for _, kind := range []string{"user", "service"} {
		t.Run(kind, func(t *testing.T) {
			password := ""
			principal := kind
			if kind == "user" {
				password = "a valid test password"
			} else {
				principal = "sa:" + kind
			}
			if err := s.SaveIdentity(t.Context(), access.Identity{ID: kind, Kind: kind, Roles: []access.Role{access.RoleViewer}}, password, true); err != nil {
				t.Fatal(err)
			}
			empty := []access.Binding{}
			if err := s.EditBindingSet(t.Context(), access.BindingScope{Principal: principal}, access.BindingEdit{Replace: &empty}, access.Caller{Roles: []access.Role{access.RoleOperator}}); err != nil {
				t.Fatal(err)
			}
			account, err := s.GetIdentity(t.Context(), kind, kind)
			if err != nil || len(account.Roles) != 0 {
				t.Fatalf("account: %+v %v", account, err)
			}
			if _, err := s.ReadBindingSet(t.Context(), access.BindingScope{Principal: principal}, "", 1); !errors.Is(err, access.ErrNoBinding) {
				t.Fatalf("empty assignment still exists: %v", err)
			}
		})
	}
}

func TestDisabledServiceRejectsCredentials(t *testing.T) {
	s, _ := authStore(t)
	if err := s.SaveIdentity(t.Context(), access.Identity{ID: "worker", Kind: "service", Roles: []access.Role{access.RoleViewer}}, "", true); err != nil {
		t.Fatal(err)
	}
	credentials, public, err := access.GenerateServiceCredentials("worker", "key")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PutKey(t.Context(), "worker", "key", public); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	assertion, err := credentials.Assertion("https://ordos.example", now)
	if err != nil {
		t.Fatal(err)
	}
	login, err := s.Exchange(t.Context(), assertion, "https://ordos.example", now)
	if err != nil {
		t.Fatal(err)
	}
	enabled := false
	if err := s.UpdateIdentity(t.Context(), "worker", "service", access.IdentityPatch{Enabled: &enabled}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthenticateService(t.Context(), "worker", login.Session.ID, now); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("old session: %v", err)
	}
	assertion, err = credentials.Assertion("https://ordos.example", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Exchange(t.Context(), assertion, "https://ordos.example", now); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("disabled exchange: %v", err)
	}
}

func TestBindingNoOpPreservesSessionsRegardlessOfRoleOrder(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	now := time.Now()
	roles := []access.Role{access.RoleViewer, access.RoleUser, access.RoleViewer}
	if err := s.SaveIdentity(ctx, access.Identity{ID: "alice", Kind: "user", Roles: roles}, "a long private password", true); err != nil {
		t.Fatal(err)
	}
	login, err := s.Login(ctx, "alice", "a long private password", now)
	if err != nil {
		t.Fatal(err)
	}
	caller := access.Caller{Roles: []access.Role{access.RoleOperator}}
	scope := access.BindingScope{Role: access.RoleUser}
	// An empty patch must not log out unchanged members merely because their
	// stored role order differs from the binding view's canonical order.
	if err := s.EditBindingSet(ctx, scope, access.BindingEdit{}, caller); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(ctx, login.Token, "", true, false, now); err != nil {
		t.Fatalf("no-op binding edit revoked session: %v", err)
	}
	remove := []access.Binding{{Principal: "alice", Roles: []access.Role{access.RoleUser}}}
	if err := s.EditBindingSet(ctx, scope, access.BindingEdit{Remove: remove}, caller); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(ctx, login.Token, "", true, false, now); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("changed binding retained session: %v", err)
	}
}
