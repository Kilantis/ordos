package api_test

import (
	"net/http"
	"testing"

	"code.kilantis.com/ordos/internal/access"
)

func TestRuns_RequestNewestFirst(t *testing.T) {
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleViewer}}
	server, _ := newTestServer(t, f)
	status, _ := requestJSON(t, server, http.MethodGet, "/api/v1/runs?limit=2", "", operatorHeaders())
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	if !f.query.NewestFirst || f.query.Limit != 2 {
		t.Fatalf("query = %+v", f.query)
	}
}
