//go:build integration

package store_test

import (
	"testing"

	"code.kilantis.com/ordos/internal/access"
	authstore "code.kilantis.com/ordos/internal/access/store"
)

var operator = access.Caller{ID: "operator", Roles: access.Everywhere(access.RoleOperator)}

// saveIdentity creates an enabled account with its roles.
func saveIdentity(t *testing.T, s *authstore.Store, identity access.Identity, password string) {
	t.Helper()
	identity.Enabled = true
	if err := s.CreateIdentity(t.Context(), identity, password); err != nil {
		t.Fatal(err)
	}
	if len(identity.Roles) == 0 {
		return
	}
	if err := assign(t, s, access.AccountPrincipal(identity.Kind, identity.ID), identity.Roles...); err != nil {
		t.Fatal(err)
	}
}

// assign replaces what a principal is assigned.
func assign(t *testing.T, s *authstore.Store, principal string, roles ...access.Assignment) error {
	t.Helper()
	wanted := []access.Binding{{Principal: principal, Roles: roles}}
	return s.EditBindingSet(t.Context(), access.BindingScope{Principal: principal}, access.BindingEdit{Replace: &wanted, Condition: access.BindingCondition{AllowMissing: true}}, operator)
}
