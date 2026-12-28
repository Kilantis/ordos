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
	transport, _, err := callOrdos(t, []answer{{status: 204}}, "role", "update", "reader", "--permission", "runs.list")
	if err != nil {
		t.Fatal(err)
	}
	if query := transport.requests[0].URL.Query().Get("allowMissing"); query != "false" {
		t.Fatalf("allowMissing = %q", query)
	}
}
