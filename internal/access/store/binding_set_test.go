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
		saveIdentity(t, s, access.Identity{ID: id, Kind: "service", Roles: access.Everywhere(access.RoleViewer)}, "")
	}
	caller := access.Caller{Roles: access.Everywhere(access.RoleOperator)}
	scope := access.BindingScope{Role: access.RoleUser}
	first, err := s.ReadBindingSet(ctx, scope, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	assignments := []access.Binding{{Principal: "sa:alice", Roles: access.Everywhere(access.RoleUser)}}
	if err := s.EditBindingSet(ctx, scope, access.BindingEdit{Replace: &assignments, Condition: access.BindingCondition{ETag: first.ETag}}, caller); err != nil {
		t.Fatal(err)
	}
	alice, err := s.ReadBindingSet(ctx, access.BindingScope{Principal: "sa:alice"}, "", 100)
	if err != nil || len(alice.Items) != 1 || !slices.Equal(alice.Items[0].Roles, access.Everywhere(access.RoleUser, access.RoleViewer)) {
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
	if err != nil || len(alice.Items) != 1 || !slices.Equal(alice.Items[0].Roles, access.Everywhere(access.RoleViewer)) {
		t.Fatalf("other role lost: %+v %v", alice, err)
	}
}

func TestBindingReplacementRollsBack(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	saveIdentity(t, s, access.Identity{ID: "admin", Kind: "user", Roles: access.Everywhere(access.RoleOperator)}, "administrator password")
	caller := access.Caller{Roles: access.Everywhere(access.RoleOperator)}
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
	missing := []access.Binding{{Principal: "nobody", Roles: access.Everywhere(access.RoleViewer)}}
	err = s.EditBindingSet(ctx, access.BindingScope{Principal: "nobody"}, access.BindingEdit{Replace: &missing, Condition: access.BindingCondition{CreateOnly: true, AllowMissing: true}}, caller)
	if !errors.Is(err, access.ErrNoIdentity) {
		t.Fatalf("binding created identity: %v", err)
	}
}

func TestDisabledAdministratorDoesNotCount(t *testing.T) {
	s, _ := authStore(t)
	for _, id := range []string{"alice", "bob"} {
		saveIdentity(t, s, access.Identity{ID: id, Kind: "user", Roles: access.Everywhere(access.RoleOperator)}, "administrator password")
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
			saveIdentity(t, s, access.Identity{ID: kind, Kind: kind, Roles: access.Everywhere(access.RoleViewer)}, password)
			empty := []access.Binding{}
			if err := s.EditBindingSet(t.Context(), access.BindingScope{Principal: principal}, access.BindingEdit{Replace: &empty}, access.Caller{Roles: access.Everywhere(access.RoleOperator)}); err != nil {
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
	saveIdentity(t, s, access.Identity{ID: "worker", Kind: "service", Roles: access.Everywhere(access.RoleViewer)}, "")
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
	roles := access.Everywhere(access.RoleViewer, access.RoleUser)
	saveIdentity(t, s, access.Identity{ID: "alice", Kind: "user", Roles: roles}, "a long private password")
	login, err := s.Login(ctx, "alice", "a long private password", now)
	if err != nil {
		t.Fatal(err)
	}
	caller := access.Caller{Roles: access.Everywhere(access.RoleOperator)}
	scope := access.BindingScope{Role: access.RoleUser}
	// An empty patch must not log out unchanged members merely because their
	// stored role order differs from the binding view's canonical order.
	if err := s.EditBindingSet(ctx, scope, access.BindingEdit{}, caller); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(ctx, login.Token, "", true, false, now); err != nil {
		t.Fatalf("no-op binding edit revoked session: %v", err)
	}
	remove := []access.Binding{{Principal: "alice", Roles: access.Everywhere(access.RoleUser)}}
	if err := s.EditBindingSet(ctx, scope, access.BindingEdit{Remove: remove}, caller); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(ctx, login.Token, "", true, false, now); !errors.Is(err, access.ErrCredentials) {
		t.Fatalf("changed binding retained session: %v", err)
	}
}

func TestConditionsMakeAssignmentsDistinct(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	docs := access.Assignment{Role: access.RoleUser, Condition: access.Condition{Prefix: "docs/"}}
	billing := access.Assignment{Role: access.RoleUser, Condition: access.Condition{Prefix: "billing/"}}
	saveIdentity(t, s, access.Identity{ID: "alice", Kind: "service", Roles: []access.Assignment{docs, billing, docs}}, "")
	scope := access.BindingScope{Principal: "sa:alice"}
	edit := func(change access.BindingEdit) error { return s.EditBindingSet(ctx, scope, change, operator) }
	held := func() []access.Assignment {
		t.Helper()
		account, err := s.GetIdentity(ctx, "alice", "service")
		if err != nil {
			t.Fatal(err)
		}
		return account.Roles
	}
	if roles := held(); !slices.Equal(roles, []access.Assignment{billing, docs}) {
		t.Fatalf("roles = %v", roles)
	}
	everywhere := []access.Binding{{Principal: "sa:alice", Roles: access.Everywhere(access.RoleUser)}}
	if err := edit(access.BindingEdit{Remove: everywhere}); !errors.Is(err, access.ErrNoBinding) {
		t.Errorf("removing a role without naming its condition = %v, want ErrNoBinding", err)
	}
	if err := edit(access.BindingEdit{Remove: []access.Binding{{Principal: "sa:alice", Roles: []access.Assignment{docs}}}}); err != nil {
		t.Fatal(err)
	}
	if roles := held(); !slices.Equal(roles, []access.Assignment{billing}) {
		t.Errorf("roles after removing docs/ = %v", roles)
	}
	if err := s.PutRole(t.Context(), access.CustomRole{Name: "keeper", Permissions: []access.Permission{access.RunsStop, access.KnowledgeUpdate}}, true); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []access.Assignment{
		{Role: access.RoleUser, Condition: access.Condition{ElementType: "Not a type"}},
		{Role: "keeper", Condition: access.Condition{ElementType: "intent"}},
	} {
		if err := edit(access.BindingEdit{Add: []access.Binding{{Principal: "sa:alice", Roles: []access.Assignment{invalid}}}}); !errors.Is(err, access.ErrInvalidCondition) {
			t.Errorf("assigning %s = %v, want ErrInvalidCondition", invalid, err)
		}
	}
}

func TestBindingCeilingComparesConditions(t *testing.T) {
	s, _ := authStore(t)
	saveIdentity(t, s, access.Identity{ID: "alice", Kind: "service"}, "")
	editors := access.CustomRole{Name: "editor", Permissions: []access.Permission{access.KnowledgeUpdate}}
	if err := s.PutRole(t.Context(), editors, true); err != nil {
		t.Fatal(err)
	}
	limited := access.Assignment{Role: "editor", Condition: access.Condition{Prefix: "docs/"}}
	grants, err := s.ResolveGrants(t.Context(), []access.Assignment{limited})
	if err != nil {
		t.Fatal(err)
	}
	give := func(prefix string) error {
		add := []access.Binding{{Principal: "sa:alice", Roles: []access.Assignment{{Role: "editor", Condition: access.Condition{Prefix: prefix}}}}}
		return s.EditBindingSet(t.Context(), access.BindingScope{Role: "editor"}, access.BindingEdit{Add: add}, access.Caller{ID: "bob", Grants: grants})
	}
	if err := give("docs/billing/"); err != nil {
		t.Errorf("a narrower prefix: %v", err)
	}
	for _, prefix := range []string{"", "billing/"} {
		var refusal *access.Refusal
		if err := give(prefix); !errors.As(err, &refusal) {
			t.Errorf("prefix %q = %v, want a refusal", prefix, err)
		}
	}
}

func TestDeletedPrincipalsLeaveNoAssignment(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	saveIdentity(t, s, access.Identity{ID: "alice", Kind: "service", Roles: access.Everywhere(access.RoleViewer)}, "")
	for _, id := range []string{"external", "external-other"} {
		federation := access.Federation{ID: id, Issuer: "https://" + id + ".example", Audiences: []string{"ordos"}, Subject: access.Subject{Value: "{{sub}}"}, Enabled: true}
		if err := s.CreateFederation(ctx, federation); err != nil {
			t.Fatal(err)
		}
		if err := assign(t, s, access.CallerPrincipal(id, "bob"), access.Assignment{Role: access.RoleViewer}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.DeleteIdentity(ctx, "alice", "service"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteFederation(ctx, "external"); err != nil {
		t.Fatal(err)
	}
	page, err := s.ReadBindingSet(ctx, access.BindingScope{}, "", 100)
	if err != nil || len(page.Items) != 1 || page.Items[0].Principal != "fed:external-other:subject:bob" {
		t.Errorf("remaining bindings = %+v, %v", page.Items, err)
	}
}

func TestConditionalRoleChangeAndWithdrawal(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	role := access.CustomRole{Name: "reader", Permissions: []access.Permission{access.KnowledgeGet}}
	if err := s.PutRole(ctx, role, true); err != nil {
		t.Fatal(err)
	}
	limited := access.Assignment{Role: "reader", Condition: access.Condition{Prefix: "docs/"}}
	saveIdentity(t, s, access.Identity{ID: "alice", Kind: "user", Roles: []access.Assignment{limited}}, "a long private password")
	now := time.Now()
	login, err := s.Login(ctx, "alice", "a long private password", now)
	if err != nil {
		t.Fatal(err)
	}
	read := func() access.Caller {
		t.Helper()
		caller, err := s.Authenticate(ctx, login.Token, "", true, false, now)
		if err != nil {
			t.Fatal(err)
		}
		return caller
	}
	before := read()
	role.Permissions = []access.Permission{access.RunsGet}
	if err := s.PutRole(ctx, role, false); err != nil {
		t.Fatal(err)
	}
	if before.Allow(access.KnowledgeGet, limited.Condition) != nil || before.Allow(access.KnowledgeGet, access.Condition{}) == nil {
		t.Error("authentication did not resolve the conditional role in its snapshot")
	}
	if got := read().Permissions(); len(got) != 0 {
		t.Errorf("role now grants %v", got)
	}
	remove := []access.Binding{{Principal: "alice", Roles: []access.Assignment{limited}}}
	if err := s.EditBindingSet(ctx, access.BindingScope{Role: "reader"}, access.BindingEdit{Remove: remove}, operator); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteRole(ctx, "reader", "stale"); !errors.Is(err, access.ErrRoleConflict) {
		t.Fatal(err)
	}
	if err := s.DeleteRole(ctx, "reader", access.RoleDescriptor{Name: "reader", Permissions: role.Permissions}.ETag()); err != nil {
		t.Fatal(err)
	}
}

func TestWorkflowBindingPrincipal(t *testing.T) {
	s, _ := authStore(t)
	for _, principal := range []string{"wf:", "wf::job", "wf:build:", "wf:build:job:other", "trial:run:job"} {
		if err := assign(t, s, principal, access.Assignment{Role: access.RoleViewer}); !errors.Is(err, access.ErrInvalidPrincipal) {
			t.Errorf("assigning %q: %v", principal, err)
		}
	}
	for _, id := range []string{"wf:build", "trial:run:job"} {
		if err := access.CheckIdentityID(id); !errors.Is(err, access.ErrInvalidIdentity) {
			t.Errorf("accepted reserved principal %q as an account ID: %v", id, err)
		}
	}
}
