package api_test

import (
	"net/http"
	"testing"

	"code.kilantis.com/ordos/internal/access"
)

// Parameters are configuration, not credentials: a reader receives the value.
func TestParameters_ReadReturnsValueAndWriteNeedsItsPermission(t *testing.T) {
	for _, tc := range []struct {
		role        access.Role
		read, write int
	}{
		{access.RoleOperator, http.StatusOK, http.StatusNoContent},
		{access.RoleUser, http.StatusOK, http.StatusForbidden},
		{access.RoleViewer, http.StatusOK, http.StatusForbidden},
	} {
		t.Run(tc.role.String(), func(t *testing.T) {
			f := &testProject{authenticated: true, roles: []access.Role{tc.role}}
			f.parameters = []access.Parameter{{Name: "region", Value: "eu-west\nsecond line", UpdatedAt: testTime}}
			server, _ := newTestServer(t, f)
			status, body := requestJSON(t, server, http.MethodGet, "/api/v1/parameters/region", "", operatorHeaders())
			if status != tc.read {
				t.Fatalf("read status %d, want %d", status, tc.read)
			}
			if body["value"] != "eu-west\nsecond line" {
				t.Fatalf("value withheld from a permitted reader: %v", body)
			}
			status, _ = requestJSON(t, server, http.MethodPut, "/api/v1/parameters/region", `{"value":"eu-central"}`, operatorHeaders())
			if status != tc.write {
				t.Fatalf("write status %d, want %d", status, tc.write)
			}
			status, _ = requestJSON(t, server, http.MethodDelete, "/api/v1/parameters/region", "", operatorHeaders())
			if status != tc.write {
				t.Fatalf("delete status %d, want %d", status, tc.write)
			}
		})
	}
}

func TestParameters_AllowMissing(t *testing.T) {
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleOperator}}
	server, _ := newTestServer(t, f)
	if status, _ := requestJSON(t, server, http.MethodPut, "/api/v1/parameters/new-parameter", `{"value":"eu-west"}`, operatorHeaders()); status != http.StatusNotFound {
		t.Fatalf("put without allowMissing = %d, want 404", status)
	}
	if status, _ := requestJSON(t, server, http.MethodPut, "/api/v1/parameters/new-parameter?allowMissing=true", `{"value":"eu-west"}`, operatorHeaders()); status != http.StatusNoContent {
		t.Fatalf("put with allowMissing = %d, want 204", status)
	}
	if status, _ := requestJSON(t, server, http.MethodPut, "/api/v1/parameters/new-parameter", `{"value":"eu-central"}`, operatorHeaders()); status != http.StatusNoContent {
		t.Fatalf("put to an existing parameter without allowMissing = %d, want 204", status)
	}
}

func TestParameters_RefuseUnknownNamesAndMalformedRequests(t *testing.T) {
	f := &testProject{authenticated: true, callerID: "alice", roles: []access.Role{access.RoleOperator}}
	server, _ := newTestServer(t, f)
	for _, tc := range []struct {
		name         string
		method, path string
		body         string
		want         int
	}{
		{"missing", http.MethodGet, "/api/v1/parameters/absent", "", http.StatusNotFound},
		{"delete missing", http.MethodDelete, "/api/v1/parameters/absent", "", http.StatusNotFound},
		{"oversized value", http.MethodPut, "/api/v1/parameters/region", `{"value":"` + longValue() + `"}`, http.StatusUnprocessableEntity},
		{"unknown filter", http.MethodGet, "/api/v1/parameters?unknown=1", "", http.StatusUnprocessableEntity},
		{"bad limit", http.MethodGet, "/api/v1/parameters?limit=0", "", http.StatusUnprocessableEntity},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, _ := requestJSON(t, server, tc.method, tc.path, tc.body, operatorHeaders())
			if status != tc.want {
				t.Fatalf("status %d, want %d", status, tc.want)
			}
		})
	}
	// An empty value is accepted: a parameter may legitimately be blank.
	if status, _ := requestJSON(t, server, http.MethodPut, "/api/v1/parameters/suffix?allowMissing=true", `{"value":""}`, operatorHeaders()); status != http.StatusNoContent {
		t.Fatalf("empty value refused: %d", status)
	}
	if f.parameterActor != "alice" || len(f.parameters) != 1 || f.parameters[0].Name != "suffix" {
		t.Fatal("write did not reach the store")
	}
}

func longValue() string {
	value := make([]byte, (64<<10)+1)
	for i := range value {
		value[i] = 'x'
	}
	return string(value)
}
