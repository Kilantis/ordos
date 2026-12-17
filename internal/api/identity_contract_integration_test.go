//go:build integration

package api_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"testing"

	"github.com/go-jose/go-jose/v4"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
)

func TestFederationMutationsReturnStoredRepresentation(t *testing.T) {
	_, identities := authenticationAPI(t)
	server, _ := newTestServer(t, &testProject{authentication: identities, authenticated: true, roles: []access.Role{access.RoleOperator}}, func(o *api.Options) {
		o.Federations = identities
	})
	for _, mutation := range []struct {
		method, path, body string
		status             int
	}{
		{http.MethodPost, "/federations", `{"id":"external","issuer":"https://trusted.example","audiences":["ordos"],"attributes":[],"subject":{"value":"{{sub}}"},"enabled":true}`, http.StatusCreated},
		{http.MethodPut, "/federations/external", `{"name":"Updated issuer","issuer":"https://trusted.example","audiences":["ordos"],"attributes":[],"subject":{"value":"{{sub}}"},"enabled":true}`, http.StatusOK},
	} {
		t.Run(mutation.method, func(t *testing.T) {
			response := authRequest(t, server, mutation.method, mutation.path, mutation.body, operatorHeaders())
			if response.Code != mutation.status {
				t.Fatalf("mutation: %d %s", response.Code, response.Body)
			}
			var returned access.Federation
			if err := json.Unmarshal(response.Body.Bytes(), &returned); err != nil {
				t.Fatal(err)
			}
			stored, err := identities.GetFederation(t.Context(), "external")
			if err != nil {
				t.Fatal(err)
			}
			if returned.Created.IsZero() || returned.Updated.IsZero() || !reflect.DeepEqual(returned, stored) {
				t.Fatalf("returned federation differs from storage: returned=%+v stored=%+v", returned, stored)
			}
		})
	}
}

func TestRoleCatalogRequiresListPermission(t *testing.T) {
	operator, identities := authenticationAPI(t)
	user, _ := newTestServer(t, &testProject{authentication: identities, authenticated: true, roles: []access.Role{access.RoleUser}})
	role := access.CustomRole{Name: "role-reader", Permissions: []access.Permission{access.IAMRolesList}}
	if err := identities.PutRole(t.Context(), role, true); err != nil {
		t.Fatal(err)
	}
	reader, _ := newTestServer(t, &testProject{authentication: identities, authenticated: true, roles: []access.Role{access.Role(role.Name)}})
	for _, path := range []string{"/iam/roles", "/iam/roles/operator"} {
		if got := authRequest(t, user, http.MethodGet, path, "", operatorHeaders()); got.Code != http.StatusForbidden {
			t.Errorf("user GET %s: %d %s", path, got.Code, got.Body)
		}
		for _, server := range []*api.Server{operator, reader} {
			if got := authRequest(t, server, http.MethodGet, path, "", operatorHeaders()); got.Code != http.StatusOK {
				t.Errorf("with iam.roles.list GET %s: %d %s", path, got.Code, got.Body)
			}
		}
	}
}

func TestCustomRoleRejectsUnknownPermissionAsInvalidInput(t *testing.T) {
	server, identities := authenticationAPI(t)
	response := authRequest(t, server, http.MethodPut, "/iam/roles/typo?allowMissing=true", `{"permissions":["runs.typo"]}`, operatorHeaders())
	if response.Code != http.StatusBadRequest {
		t.Fatalf("unknown permission: %d %s", response.Code, response.Body)
	}
	if _, err := identities.GetRole(t.Context(), "typo"); !errors.Is(err, access.ErrNoRole) {
		t.Fatalf("invalid role persisted: %v", err)
	}
	response = authRequest(t, server, http.MethodPut, "/iam/roles/reader?allowMissing=true", `{"permissions":["runs.get"]}`, operatorHeaders())
	if response.Code != http.StatusNoContent {
		t.Fatalf("valid permission: %d %s", response.Code, response.Body)
	}
}

func TestServiceAccountContractAndNameFilter(t *testing.T) {
	server, _ := authenticationAPI(t)
	headers := operatorHeaders()
	response := authRequest(t, server, http.MethodPost, "/iam/serviceAccounts/password", `{"roles":[],"password":"a long password"}`, headers)
	if response.Code != http.StatusUnprocessableEntity && response.Code != http.StatusBadRequest {
		t.Fatalf("service password accepted: %d %s", response.Code, response.Body)
	}
	for _, id := range []string{"aaa", "match%one", "match%two", "match_other"} {
		response = authRequest(t, server, http.MethodPost, "/iam/serviceAccounts/"+url.PathEscape(id), `{}`, headers)
		if response.Code != http.StatusNoContent {
			t.Fatalf("create %s: %d %s", id, response.Code, response.Body)
		}
	}
	for _, page := range []struct{ after, want string }{{"", "match%one"}, {"match%one", "match%two"}} {
		path := "/iam/serviceAccounts?name=MATCH%25&limit=1&after=" + url.QueryEscape(page.after)
		response = authRequest(t, server, http.MethodGet, path, "", headers)
		var accounts []access.Identity
		if err := json.Unmarshal(response.Body.Bytes(), &accounts); err != nil {
			t.Fatal(err)
		}
		if response.Code != http.StatusOK || len(accounts) != 1 || accounts[0].ID != page.want {
			t.Fatalf("filtered page: %d %s", response.Code, response.Body)
		}
	}
}

func TestServiceAccountJWKSPublishesAllKeys(t *testing.T) {
	server, identities := authenticationAPI(t)
	if err := identities.SaveIdentity(t.Context(), access.Identity{ID: "builder", Kind: "service", Roles: []access.Role{}}, "", true); err != nil {
		t.Fatal(err)
	}
	_, public, err := access.GenerateServiceCredentials("builder", "initial")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 201; i++ {
		if err := identities.PutKey(t.Context(), "builder", fmt.Sprintf("key-%03d", i), public); err != nil {
			t.Fatal(err)
		}
	}
	account, err := identities.GetIdentity(t.Context(), "builder", "service")
	if err != nil {
		t.Fatal(err)
	}
	response := authRequest(t, server, http.MethodGet, "/iam/serviceAccounts/builder/jwks.json", "", nil)
	if response.Code != http.StatusNotFound {
		t.Fatalf("login ID accepted for public discovery: %d", response.Code)
	}
	response = authRequest(t, server, http.MethodGet, "/iam/serviceAccounts/"+account.PublicID+"/jwks.json", "", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("public JWKS: %d %s", response.Code, response.Body)
	}
	var set jose.JSONWebKeySet
	if err := json.Unmarshal(response.Body.Bytes(), &set); err != nil {
		t.Fatal(err)
	}
	if len(set.Keys) != 201 {
		t.Fatalf("published %d keys", len(set.Keys))
	}
	for _, key := range set.Keys {
		if !key.IsPublic() {
			t.Fatal("private key published")
		}
	}
}

func TestFederationTrustChangeChecksExistingGrants(t *testing.T) {
	_, identities := authenticationAPI(t)
	if err := identities.PutRole(t.Context(), access.CustomRole{Name: "federation-manager", Permissions: []access.Permission{access.FederationsCreate, access.FederationsUpdate}}, true); err != nil {
		t.Fatal(err)
	}
	f := access.Federation{ID: "external", Issuer: "https://trusted.example", Audiences: []string{"ordos"}, Attributes: []access.Attribute{{Name: "team", Value: "{{team}}"}}, Subject: access.Subject{Value: "{{sub}}"}, Enabled: true}
	if err := identities.CreateFederation(t.Context(), f); err != nil {
		t.Fatal(err)
	}
	items := []access.Binding{{Principal: "fed:external:team:core", Roles: []access.Role{access.RoleOperator}}}
	if err := identities.EditBindingSet(t.Context(), access.BindingScope{Principal: "fed:external:team:core"}, access.BindingEdit{Replace: &items, Condition: access.BindingCondition{CreateOnly: true, AllowMissing: true}}, access.Caller{Roles: []access.Role{access.RoleOperator}}); err != nil {
		t.Fatal(err)
	}
	server, _ := newTestServer(t, &testProject{authentication: identities, authenticated: true, roles: []access.Role{"federation-manager"}}, func(o *api.Options) { o.Federations = identities; o.IAMBindings = identities })
	body := `{"id":"external","issuer":"https://attacker.example","audiences":["ordos"],"attributes":[{"name":"team","value":"{{team}}"}],"subject":{"value":"{{sub}}"},"enabled":true}`
	response := authRequest(t, server, http.MethodPut, "/federations/external", body, operatorHeaders())
	if response.Code != http.StatusForbidden {
		t.Fatalf("trust change: %d %s", response.Code, response.Body)
	}
	response = authRequest(t, server, http.MethodPost, "/federations", body, operatorHeaders())
	if response.Code != http.StatusConflict {
		t.Fatalf("create overwrote existing trust: %d %s", response.Code, response.Body)
	}
	found, err := identities.GetFederation(t.Context(), "external")
	if err != nil || found.Issuer != f.Issuer {
		t.Fatalf("trust changed: %+v %v", found, err)
	}
}

func TestAccountDetailsAndDisable(t *testing.T) {
	server, identities := authenticationAPI(t)
	headers := operatorHeaders()
	response := authRequest(t, server, http.MethodPost, "/iam/users/alice", `{"name":"Alice","password":"alice initial password"}`, headers)
	if response.Code != http.StatusNoContent {
		t.Fatalf("create: %d %s", response.Code, response.Body)
	}
	response = authRequest(t, server, http.MethodGet, "/iam/users/alice", "", headers)
	var account access.Identity
	if err := json.Unmarshal(response.Body.Bytes(), &account); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || account.Name != "Alice" || !account.Enabled || len(account.Roles) != 0 {
		t.Fatalf("account: %d %+v", response.Code, account)
	}
	for _, method := range []string{http.MethodPost, http.MethodPatch} {
		response = authRequest(t, server, method, "/iam/users/alice", `{"roles":["operator"],"password":"alice initial password"}`, headers)
		if response.Code != http.StatusUnprocessableEntity {
			t.Fatalf("roles accepted by %s: %d", method, response.Code)
		}
	}
	login, err := identities.Login(t.Context(), "alice", "alice initial password", testTime)
	if err != nil {
		t.Fatal(err)
	}
	response = authRequest(t, server, http.MethodPatch, "/iam/users/alice", `{"name":"Alice Smith"}`, headers)
	if response.Code != http.StatusNoContent {
		t.Fatalf("rename: %d %s", response.Code, response.Body)
	}
	if _, err := identities.Authenticate(t.Context(), login.Token, "", true, false, testTime); err != nil {
		t.Fatalf("rename revoked session: %v", err)
	}
	response = authRequest(t, server, http.MethodPatch, "/iam/users/alice", `{"enabled":false}`, headers)
	if response.Code != http.StatusNoContent {
		t.Fatalf("disable: %d %s", response.Code, response.Body)
	}
	if _, err := identities.Login(t.Context(), "alice", "alice initial password", testTime); err == nil {
		t.Fatal("disabled user logged in")
	}
	if _, err := identities.Authenticate(t.Context(), login.Token, "", true, false, testTime); err == nil {
		t.Fatal("disabled user retained session")
	}
	response = authRequest(t, server, http.MethodPatch, "/iam/users/alice", `{"enabled":true}`, headers)
	if response.Code != http.StatusNoContent {
		t.Fatalf("enable: %d %s", response.Code, response.Body)
	}
	if _, err := identities.Login(t.Context(), "alice", "alice initial password", testTime); err != nil {
		t.Fatal(err)
	}
}
