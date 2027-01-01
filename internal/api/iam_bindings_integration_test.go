//go:build integration

package api_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
)

func TestPrincipalBindingsPreconditions(t *testing.T) {
	_, identities := authenticationAPI(t)
	saveIdentity(t, identities, access.Identity{ID: "worker", Kind: "service", Roles: access.Everywhere()}, "")
	server, _ := newTestServer(t, &testProject{authentication: identities, authenticated: true, roles: []access.Role{access.RoleOperator}}, func(o *api.Options) { o.IAMBindings = identities })
	path := "/iam/bindings/principals/sa:worker"
	response := authRequest(t, server, http.MethodPut, path, `{"roles":[{"role":"viewer"}]}`, operatorHeaders())
	if response.Code != http.StatusPreconditionRequired {
		t.Fatalf("missing condition: %d %s", response.Code, response.Body)
	}
	headers := operatorHeaders()
	headers["If-None-Match"] = "*"
	response = authRequest(t, server, http.MethodPut, path+"?allowMissing=true", `{"roles":[{"role":"viewer"}]}`, headers)
	if response.Code != http.StatusNoContent {
		t.Fatalf("create: %d %s", response.Code, response.Body)
	}
	response = authRequest(t, server, http.MethodPut, path+"?allowMissing=true", `{"roles":[{"role":"viewer"}]}`, headers)
	if response.Code != http.StatusPreconditionFailed {
		t.Fatalf("duplicate create: %d %s", response.Code, response.Body)
	}
	response = authRequest(t, server, http.MethodGet, path, "", operatorHeaders())
	if response.Code != http.StatusOK || response.Header().Get("ETag") == "" {
		t.Fatalf("read: %d %s", response.Code, response.Body)
	}
	headers = operatorHeaders()
	headers["If-Match"] = response.Header().Get("ETag")
	rolePath := "/iam/bindings/roles/user"
	roleHeaders := operatorHeaders()
	roleHeaders["If-Match"] = authRequest(t, server, "GET", rolePath, "", operatorHeaders()).Header().Get("ETag")
	response = authRequest(t, server, http.MethodPatch, path, `{"add":[{"role":"user"}]}`, operatorHeaders())
	if response.Code != http.StatusNoContent {
		t.Fatalf("patch: %d %s", response.Code, response.Body)
	}
	response = authRequest(t, server, http.MethodPut, path, `{"roles":[{"role":"viewer"}]}`, headers)
	if response.Code != http.StatusPreconditionFailed {
		t.Fatalf("stale replacement: %d %s", response.Code, response.Body)
	}
	for target, stale := range map[string]map[string]string{path: headers, rolePath: roleHeaders} {
		response = authRequest(t, server, "DELETE", target, "", stale)
		if response.Code != http.StatusPreconditionFailed {
			t.Errorf("stale deletion %s: %d %s", target, response.Code, response.Body)
		}
	}
	headers["If-Match"] = authRequest(t, server, "GET", path, "", operatorHeaders()).Header().Get("ETag")
	if response := authRequest(t, server, "DELETE", path, "", headers); response.Code != http.StatusNoContent {
		t.Fatalf("current deletion: %d %s", response.Code, response.Body)
	}
}

func TestBindingsPermissionViews(t *testing.T) {
	_, identities := authenticationAPI(t)
	server, _ := newTestServer(t, &testProject{authentication: identities, authenticated: true, permissions: []access.Permission{access.IAMBindingsGet}}, func(o *api.Options) { o.IAMBindings = identities })
	for _, path := range []string{"/iam/bindings", "/iam/bindings/principals/alice"} {
		response := authRequest(t, server, http.MethodPut, path, `{}`, operatorHeaders())
		if response.Code != http.StatusForbidden {
			t.Fatalf("%s: %d %s", path, response.Code, response.Body)
		}
	}
}

func TestBindingConditionsAcrossViews(t *testing.T) {
	_, identities := authenticationAPI(t)
	saveIdentity(t, identities, access.Identity{ID: "worker", Kind: "service"}, "")
	server, _ := newTestServer(t, &testProject{authentication: identities, authenticated: true, roles: []access.Role{access.RoleOperator}}, func(o *api.Options) { o.IAMBindings = identities })
	path := "/iam/bindings/principals/sa:worker"
	headers := operatorHeaders()
	headers["If-None-Match"] = "*"
	if response := authRequest(t, server, "PUT", path+"?allowMissing=true", `{"roles":[]}`, headers); response.Code != http.StatusBadRequest {
		t.Fatalf("empty create: %d %s", response.Code, response.Body)
	}
	response := authRequest(t, server, "PATCH", path, `{"add":[{"role":"viewer","condition":{"prefix":"docs/","elementType":"issue"}},{"role":"viewer","condition":{"prefix":"other/"}}]}`, operatorHeaders())
	if response.Code != 204 {
		t.Fatalf("add: %d %s", response.Code, response.Body)
	}
	rolePath := "/iam/bindings/roles/viewer"
	response = authRequest(t, server, "GET", rolePath, "", operatorHeaders())
	var page struct {
		Principals []struct {
			Principal string
			Condition access.Condition
		}
	}
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &page) != nil || len(page.Principals) != 2 || page.Principals[0].Principal != "sa:worker" || page.Principals[0].Condition != (access.Condition{Prefix: "docs/", ElementType: "issue"}) {
		t.Fatalf("read: %d %s", response.Code, response.Body)
	}
	response = authRequest(t, server, "PATCH", rolePath, `{"remove":[{"principal":"sa:worker","condition":{"prefix":"docs/","elementType":"issue"}}]}`, operatorHeaders())
	if response.Code != 204 {
		t.Fatalf("remove: %d %s", response.Code, response.Body)
	}
	account, err := identities.GetIdentity(t.Context(), "worker", "service")
	if err != nil || len(account.Roles) != 1 || account.Roles[0].Condition.Prefix != "other/" {
		t.Fatalf("remaining roles %v, %v", account.Roles, err)
	}
}
