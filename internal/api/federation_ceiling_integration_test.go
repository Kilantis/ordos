//go:build integration

package api_test

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	accessstore "code.kilantis.com/ordos/internal/access/store"
	"code.kilantis.com/ordos/internal/api"
)

// federationGrantBeforeUpdate commits an operator binding after the request is
// authorized and before the store updates the federation.
type federationGrantBeforeUpdate struct {
	*accessstore.Store
}

func (s federationGrantBeforeUpdate) PutFederation(ctx context.Context, f access.Federation, caller access.Caller) error {
	items := []access.Binding{{Principal: "fed:external:team:core", Roles: access.Everywhere(access.RoleOperator)}}
	if err := s.EditBindingSet(ctx, access.BindingScope{Principal: items[0].Principal}, access.BindingEdit{
		Replace: &items, Condition: access.BindingCondition{CreateOnly: true, AllowMissing: true},
	}, access.Caller{Roles: access.Everywhere(access.RoleOperator)}); err != nil {
		return err
	}
	return s.Store.PutFederation(ctx, f, caller)
}

func TestFederationTrustChangeChecksGrantsAtCommit(t *testing.T) {
	_, identities := authenticationAPI(t)
	if err := identities.PutRole(t.Context(), access.CustomRole{Name: "federation-manager", Permissions: []access.Permission{access.FederationsUpdate}}, true); err != nil {
		t.Fatal(err)
	}
	f := access.Federation{ID: "external", Issuer: "https://trusted.example", Audiences: []string{"ordos"}, Attributes: []access.Attribute{{Name: "team", Value: "{{team}}"}}, Subject: access.Subject{Value: "{{sub}}"}, Enabled: true}
	if err := identities.CreateFederation(t.Context(), f); err != nil {
		t.Fatal(err)
	}
	server, _ := newTestServer(t, &testProject{authentication: identities, authenticated: true, roles: []access.Role{"federation-manager"}}, func(o *api.Options) {
		o.Federations = federationGrantBeforeUpdate{identities}
	})
	body := `{"issuer":"https://attacker.example","audiences":["ordos"],"attributes":[{"name":"team","value":"{{team}}"}],"subject":{"value":"{{sub}}"},"enabled":true}`
	before, err := identities.GetFederation(t.Context(), "external")
	if err != nil {
		t.Fatal(err)
	}
	response := authRequest(t, server, http.MethodPut, "/federations/external", body, withVersion(before.ETag))
	if response.Code != http.StatusForbidden {
		t.Fatalf("trust change after concurrent grant: %d %s", response.Code, response.Body)
	}
	found, err := identities.GetFederation(t.Context(), f.ID)
	if err != nil || found.Issuer != f.Issuer {
		t.Fatalf("refused update changed trust: %+v, %v", found, err)
	}
	bindings, err := identities.ReadBindingSet(t.Context(), access.BindingScope{Principal: "fed:external:team:core"}, "", 1)
	if err != nil || len(bindings.Items) != 1 || !slices.Equal(bindings.Items[0].Roles, access.Everywhere(access.RoleOperator)) {
		t.Fatalf("concurrent administrator grant was lost: %+v, %v", bindings, err)
	}
}
