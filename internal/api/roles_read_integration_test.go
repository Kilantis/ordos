//go:build integration

package api_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	authstore "code.kilantis.com/ordos/internal/access/store"
	"code.kilantis.com/ordos/internal/api"
)

// rolesServer serves a caller holding only a custom role with permissions.
func rolesServer(t *testing.T, identities *authstore.Store, permissions ...access.Permission) *api.Server {
	t.Helper()
	name := "holder-" + string(permissions[0])
	if err := identities.PutRole(t.Context(), access.CustomRole{Name: name, Permissions: permissions}, true); err != nil {
		t.Fatal(err)
	}
	server, _ := newTestServer(t, &testProject{authentication: identities, authenticated: true, roles: []access.Role{access.Role(name)}})
	return server
}

func TestRoleListNamesRolesWithoutPermissions(t *testing.T) {
	_, identities := authenticationAPI(t)
	response := authRequest(t, rolesServer(t, identities, access.IAMRolesList), http.MethodGet, "/iam/roles", "", operatorHeaders())
	if response.Code != http.StatusOK {
		t.Fatalf("list: %d %s", response.Code, response.Body)
	}
	var listed []map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed) == 0 {
		t.Fatal("no role listed")
	}
	for _, role := range listed {
		if _, has := role["permissions"]; has {
			t.Fatalf("listed role carries its permissions: %v", role)
		}
		if want := []any{"prefix", "elementType"}; role["name"] == "operator" && !reflect.DeepEqual(role["conditions"], want) {
			t.Errorf("operator can be limited to %v, want %v", role["conditions"], want)
		}
	}
	response = authRequest(t, rolesServer(t, identities, access.IAMRolesList), http.MethodGet, "/iam/roles/viewer", "", operatorHeaders())
	if response.Code != http.StatusForbidden {
		t.Fatalf("read without iam.roles.get: %d %s", response.Code, response.Body)
	}
}

func TestRoleReadRequiresItsPermission(t *testing.T) {
	_, identities := authenticationAPI(t)
	response := authRequest(t, rolesServer(t, identities, access.RunsGet), http.MethodGet, "/iam/roles", "", operatorHeaders())
	if response.Code != http.StatusForbidden {
		t.Fatalf("list without iam.roles.list: %d %s", response.Code, response.Body)
	}
	response = authRequest(t, rolesServer(t, identities, access.IAMRolesGet), http.MethodGet, "/iam/roles/viewer", "", operatorHeaders())
	if response.Code != http.StatusOK {
		t.Fatalf("read: %d %s", response.Code, response.Body)
	}
	var role access.RoleDescriptor
	if err := json.Unmarshal(response.Body.Bytes(), &role); err != nil {
		t.Fatal(err)
	}
	if len(role.Permissions) == 0 {
		t.Fatal("read role has no permissions")
	}
}
