package ordoscli

import (
	"net/http"
	"testing"
)

func TestRoleCreate_AllowsCreation(t *testing.T) {
	transport, _, err := callOrdos(t, []answer{{status: 204}}, "role", "create", "reader", "--permission", "runs.list")
	if err != nil {
		t.Fatal(err)
	}
	request := transport.requests[0]
	if request.Method != http.MethodPut || request.URL.Path != "/api/v1/iam/roles/reader" || request.URL.Query().Get("allowMissing") != "true" {
		t.Fatalf("request = %s %s", request.Method, request.URL)
	}
}

func TestRoleUpdate_RequiresExistingRole(t *testing.T) {
	transport, _, err := callOrdos(t, []answer{{status: 204}}, "role", "update", "reader", "--etag", `"v1"`, "--permission", "runs.list")
	if err != nil {
		t.Fatal(err)
	}
	if query := transport.requests[0].URL.Query().Get("allowMissing"); query != "false" {
		t.Fatalf("allowMissing = %q", query)
	}
}

func TestRoleCreateCannotReplacePermissions(t *testing.T) {
	transport, _, err := callOrdos(t, []answer{{status: 204}}, "role", "create", "hook")
	if err != nil || len(transport.requests) != 1 || transport.requests[0].Header.Get("If-None-Match") != "*" {
		t.Fatalf("unconditional role creation: %v", err)
	}
	transport, _, err = callOrdos(t, nil, "role", "update", "hook")
	if err == nil || len(transport.requests) != 0 {
		t.Fatal("omitting permissions cleared the role")
	}
}
