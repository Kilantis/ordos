//go:build integration

package api_test

import (
	"net/http"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
)

func TestPrincipalBindingsPreconditions(t *testing.T) {
	_, identities := authenticationAPI(t)
	if err := identities.SaveIdentity(t.Context(), access.Identity{ID: "worker", Kind: "service", Roles: []access.Role{}}, "", true); err != nil {
		t.Fatal(err)
	}
	server, _ := newTestServer(t, &testProject{authentication: identities, authenticated: true, roles: []access.Role{access.RoleOperator}}, func(o *api.Options) { o.IAMBindings = identities })
	path := "/iam/bindings/principals/sa:worker"
	response := authRequest(t, server, http.MethodPut, path, `{"roles":["viewer"]}`, operatorHeaders())
	if response.Code != http.StatusPreconditionRequired {
		t.Fatalf("missing condition: %d %s", response.Code, response.Body)
	}
	headers := operatorHeaders()
	headers["If-None-Match"] = "*"
	response = authRequest(t, server, http.MethodPut, path+"?allowMissing=true", `{"roles":["viewer"]}`, headers)
	if response.Code != http.StatusNoContent {
		t.Fatalf("create: %d %s", response.Code, response.Body)
	}
	response = authRequest(t, server, http.MethodPut, path+"?allowMissing=true", `{"roles":["viewer"]}`, headers)
	if response.Code != http.StatusPreconditionFailed {
		t.Fatalf("duplicate create: %d %s", response.Code, response.Body)
	}
	response = authRequest(t, server, http.MethodGet, path, "", operatorHeaders())
	if response.Code != http.StatusOK || response.Header().Get("ETag") == "" {
		t.Fatalf("read: %d %s", response.Code, response.Body)
	}
	headers = operatorHeaders()
	headers["If-Match"] = response.Header().Get("ETag")
	response = authRequest(t, server, http.MethodPatch, path, `{"add":["user"]}`, operatorHeaders())
	if response.Code != http.StatusNoContent {
		t.Fatalf("patch: %d %s", response.Code, response.Body)
	}
	response = authRequest(t, server, http.MethodPut, path, `{"roles":["viewer"]}`, headers)
	if response.Code != http.StatusPreconditionFailed {
		t.Fatalf("stale replacement: %d %s", response.Code, response.Body)
	}
}

func TestBindingsPermissionViews(t *testing.T) {
	_, identities := authenticationAPI(t)
	server, _ := newTestServer(t, &testProject{authentication: identities, authenticated: true, permissions: []access.Permission{access.IAMBindingsRolesUpdate}}, func(o *api.Options) { o.IAMBindings = identities })
	for _, path := range []string{"/iam/bindings", "/iam/bindings/principals/alice"} {
		response := authRequest(t, server, http.MethodPut, path, `{}`, operatorHeaders())
		if response.Code != http.StatusForbidden {
			t.Fatalf("%s: %d %s", path, response.Code, response.Body)
		}
	}
}
