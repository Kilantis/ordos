//go:build integration

package store_test

import (
	"errors"
	"fmt"
	"reflect"
	"testing"

	"code.kilantis.com/ordos/internal/access"
)

func TestFederationCeilingUsesEveryBindingAndCurrentCustomRole(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	f := access.Federation{ID: "external", Issuer: "https://trusted.example", Audiences: []string{"ordos"}, Subject: access.Subject{Value: "{{sub}}"}, Enabled: true}
	if err := s.CreateFederation(ctx, f); err != nil {
		t.Fatal(err)
	}
	role := access.CustomRole{Name: "reader", Permissions: []access.Permission{access.RunsGet}}
	if err := s.PutRole(ctx, role, true); err != nil {
		t.Fatal(err)
	}
	items := make([]access.Binding, 201)
	for i := range items {
		items[i] = access.Binding{Principal: access.CallerPrincipal(f.ID, fmt.Sprintf("person-%03d", i)), Roles: []access.Role{"reader"}}
	}
	operator := access.Caller{Roles: []access.Role{access.RoleOperator}}
	if err := s.EditBindingSet(ctx, access.BindingScope{}, access.BindingEdit{Replace: &items}, operator); err != nil {
		t.Fatal(err)
	}
	editor := access.Caller{Permissions: []access.Permission{access.FederationsUpdate, access.RunsGet}}
	f.Name = "Permitted edit"
	if err := s.PutFederation(ctx, f, editor); err != nil {
		t.Fatalf("custom role within ceiling: %v", err)
	}
	before, err := s.GetFederation(ctx, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.Issuer = "https://replacement.example"
	refused := func() {
		t.Helper()
		var denial *access.Refusal
		if err := s.PutFederation(ctx, f, editor); !errors.As(err, &denial) {
			t.Fatalf("trust update above ceiling: %v", err)
		}
		after, err := s.GetFederation(ctx, f.ID)
		if err != nil || !reflect.DeepEqual(before, after) {
			t.Fatalf("refusal changed federation: %+v, %v", after, err)
		}
	}
	// A role edited since the request's authorization must be resolved again
	// when deciding what the federation's current assignments grant.
	role.Permissions = []access.Permission{access.RunsGet, access.RunsCreate}
	if err := s.PutRole(ctx, role, false); err != nil {
		t.Fatal(err)
	}
	refused()
	role.Permissions = []access.Permission{access.RunsGet}
	if err := s.PutRole(ctx, role, false); err != nil {
		t.Fatal(err)
	}
	// Put the privileged assignment beyond the first ListGrants page so a
	// bounded collection read cannot accidentally serve as the ceiling check.
	page, err := s.ListGrants(ctx, f.ID, "", 200)
	if err != nil || len(page) != 200 {
		t.Fatalf("first page: %d, %v", len(page), err)
	}
	last, err := s.ListGrants(ctx, f.ID, page[199].ID, 200)
	if err != nil || len(last) != 1 {
		t.Fatalf("last page: %d, %v", len(last), err)
	}
	addition := []access.Binding{{Principal: last[0].Principal(), Roles: []access.Role{access.RoleOperator}}}
	if err := s.EditBindingSet(ctx, access.BindingScope{Principal: addition[0].Principal}, access.BindingEdit{Add: addition}, operator); err != nil {
		t.Fatal(err)
	}
	refused()
	if err := s.PutFederation(ctx, f, operator); err != nil {
		t.Fatalf("operator trust update: %v", err)
	}
	updated, err := s.GetFederation(ctx, f.ID)
	if err != nil || updated.Issuer != f.Issuer {
		t.Fatalf("authorized update did not persist: %+v, %v", updated, err)
	}
}
