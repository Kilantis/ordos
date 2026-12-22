package api_test

import (
	"encoding/json"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/access"
)

func TestContract_AuthenticationRequirements(t *testing.T) {
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleViewer}}
	server, _ := newTestServer(t, f)
	encoded := contractJSON(t, server)
	var contract struct {
		Components struct {
			SecuritySchemes map[string]struct {
				Type   string `json:"type"`
				Scheme string `json:"scheme"`
			} `json:"securitySchemes"`
		} `json:"components"`
		Paths map[string]map[string]struct {
			Security   []map[string][]string `json:"security"`
			Permission string                `json:"x-ordos-permission"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(encoded, &contract); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"operatorToken", "jobToken"} {
		scheme := contract.Components.SecuritySchemes[name]
		if scheme.Type != "http" || scheme.Scheme != "bearer" {
			t.Errorf("security scheme %s = %+v, want HTTP bearer", name, scheme)
		}
	}
	for path, methods := range contract.Paths {
		for method, operation := range methods {
			if path == "/api/v1/health" || path == "/api/v1/ca" || path == "/api/v1/workers/{arch}" || path == "/api/v1/jobRuns/{jobRun}/token" {
				if operation.Security == nil || len(operation.Security) != 0 {
					t.Errorf("public %s %s security = %v, want explicit empty array", method, path, operation.Security)
				}
				if operation.Permission != "" {
					t.Errorf("public %s %s has permission %q", method, path, operation.Permission)
				}
				continue
			}
			want := "operatorToken"
			if strings.HasPrefix(path, "/api/v1/jobRuns/") {
				want = "jobToken"
			}
			if len(operation.Security) != 1 || len(operation.Security[0]) != 1 {
				t.Errorf("%s %s security = %v, want only %s", method, path, operation.Security, want)
				continue
			}
			scopes, exists := operation.Security[0][want]
			if !exists || len(scopes) != 0 {
				t.Errorf("%s %s security = %v, want %s without OAuth scopes", method, path, operation.Security, want)
			}
		}
	}
	for _, test := range []struct {
		path, method, permission string
	}{
		{"/api/v1/project/knowledge", "get", "project.knowledge.list"},
		{"/api/v1/project/knowledge/{key}", "get", "project.knowledge.get"},
		{"/api/v1/project/knowledge/{key}", "put", "project.knowledge.update"},
		{"/api/v1/project/knowledge/{key}", "delete", "project.knowledge.delete"},
		{"/api/v1/project/knowledge/{key}", "patch", "project.knowledge.update"},
		{"/api/v1/project/memories/{key}", "patch", "project.memories.update"},
		{"/api/v1/jobRuns/{jobRun}/knowledge/{key}", "patch", ""},
		{"/api/v1/jobRuns/{jobRun}/memories/{key}", "patch", ""},
		{"/api/v1/knowledge:reindex", "post", "knowledge.reindex"},
		{"/api/v1/audits/knowledge", "get", "audits.knowledge.get"},
		{"/api/v1/jobRuns/{jobRun}/knowledge", "get", ""},
		{"/api/v1/jobRuns/{jobRun}/knowledge/{key}", "put", ""},
		{"/api/v1/runs", "get", "runs.list"},
		{"/api/v1/runs", "post", "runs.create"},
		{"/api/v1/definitions/workflows", "get", "definitions.get"},
		{"/api/v1/definitions/triggers", "get", "definitions.get"},
		{"/api/v1/definitions/drafts/{id}", "patch", "definitions.drafts.update"},
		{"/api/v1/definitions/drafts/{id}:rebase", "post", "definitions.drafts.update"},
		{"/api/v1/definitions", "get", "definitions.get"},
		{"/api/v1/definitions/drafts", "post", "definitions.drafts.create"},
		{"/api/v1/definitions/drafts", "get", "definitions.drafts.list"},
		{"/api/v1/definitions/drafts/{id}:publish", "post", "definitions.drafts.publish"},
		{"/api/v1/jobRuns/{jobRun}/manifest", "get", ""},
		{"/api/v1/health", "get", ""},
		{"/api/v1/workers/{arch}", "get", ""},
	} {
		operation, exists := contract.Paths[test.path][test.method]
		if !exists {
			t.Errorf("missing operation %s %s", test.method, test.path)
			continue
		}
		if operation.Permission != test.permission {
			t.Errorf("%s %s permission = %q, want %q", test.method, test.path, operation.Permission, test.permission)
		}
	}
}
