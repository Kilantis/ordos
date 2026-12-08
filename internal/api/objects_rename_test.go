package api_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/objects"
)

// renameRecord captures what one rename asked of the catalogue.
type renameRecord struct {
	source, destination objects.Address
	match               string
}

func renameBackend(seen *renameRecord) *objectBackend {
	return &objectBackend{rename: func(source, destination objects.Address, match string) (objects.Object, error) {
		*seen = renameRecord{source: source, destination: destination, match: match}
		return objects.Object{Key: destination.Key, ETag: "v1", Kind: "file", Size: 4}, nil
	}}
}

// TestObjectRenameOnEveryScope walks the operator and job scopes:
// each reaches the catalogue with the decoded source key, the raw destination
// from the body, and the version the caller read.
func TestObjectRenameOnEveryScope(t *testing.T) {
	var seen renameRecord
	backend := renameBackend(&seen)
	operator, _ := newTestServer(t, &testProject{authenticated: true, roles: []access.Role{access.RoleOperator}}, func(o *api.Options) { o.Objects = backend })
	job, token := resourceServer(t, backend)
	for _, tc := range []struct {
		name, path, credential string
		server                 *api.Server
	}{
		{"project", "/api/v1/project/objects/" + key64("notes/old.txt") + ":rename", "the-key", operator},
		{"assets", "/api/v1/assets/objects/" + key64("notes/old.txt") + ":rename", "the-key", operator},
		{"workflow", "/api/v1/workflows/w-1/objects/" + key64("notes/old.txt") + ":rename", "the-key", operator},
		{"element", "/api/v1/elements/issue/42/objects/" + key64("notes/old.txt") + ":rename", "the-key", operator},
		{"run", "/api/v1/runs/r-1/objects/" + key64("notes/old.txt") + ":rename", "the-key", operator},
		{"job", "/api/v1/jobRuns/e-1/objects/" + key64("notes/old.txt") + ":rename?scope=run", token, job},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seen = renameRecord{}
			answer := resourceRequest(tc.server, http.MethodPost, tc.path, tc.credential, `{"key":"notes/new.txt"}`,
				map[string]string{"Origin": testOrigin, "Content-Type": "application/json", "If-Match": `"v1"`})
			if answer.Code != 200 {
				t.Fatalf("rename: %d %s", answer.Code, answer.Body)
			}
			if seen.source.Key != "notes/old.txt" || seen.destination.Key != "notes/new.txt" || seen.match != "v1" {
				t.Fatalf("catalogue saw %+v", seen)
			}
			if seen.source.Namespace != seen.destination.Namespace {
				t.Fatalf("rename left its namespace: %+v", seen)
			}
			var renamed objects.Object
			if json.Unmarshal(answer.Body.Bytes(), &renamed) != nil || renamed.Key != "notes/new.txt" || renamed.ETag != "v1" {
				t.Fatalf("answer: %s", answer.Body)
			}
			if answer.Header().Get("ETag") != `"v1"` {
				t.Fatalf("ETag header: %q", answer.Header().Get("ETag"))
			}
		})
	}
}

// TestObjectRenameRequiresDeletePermission pins the second permission each
// operator rename needs: the action removes the old key, so holding rename
// alone is not enough, and the catalogue is never reached without delete.
func TestObjectRenameRequiresDeletePermission(t *testing.T) {
	for _, tc := range []struct {
		name, path  string
		permissions []access.Permission
		status      int
	}{
		{"rename alone", "/api/v1/project/objects/" + key64("old.txt") + ":rename", []access.Permission{access.ProjectObjectsRename}, http.StatusForbidden},
		{"rename and delete", "/api/v1/project/objects/" + key64("old.txt") + ":rename", []access.Permission{access.ProjectObjectsRename, access.ProjectObjectsDelete}, http.StatusOK},
		{"delete alone", "/api/v1/project/objects/" + key64("old.txt") + ":rename", []access.Permission{access.ProjectObjectsDelete}, http.StatusForbidden},
		{"another scope's delete", "/api/v1/runs/r-1/objects/" + key64("old.txt") + ":rename", []access.Permission{access.RunsObjectsRename, access.ProjectObjectsDelete}, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var seen renameRecord
			backend := renameBackend(&seen)
			server, _ := newTestServer(t, &testProject{authenticated: true, permissions: tc.permissions}, func(o *api.Options) { o.Objects = backend })
			answer := resourceRequest(server, http.MethodPost, tc.path, "the-key", `{"key":"new.txt"}`,
				map[string]string{"Origin": testOrigin, "Content-Type": "application/json"})
			if answer.Code != tc.status {
				t.Fatalf("status %d want %d: %s", answer.Code, tc.status, answer.Body)
			}
			if (seen.destination.Key != "") != (tc.status == http.StatusOK) {
				t.Fatalf("catalogue reached: %+v", seen)
			}
		})
	}
}

// TestObjectRenameReportsCatalogueRefusals maps the catalogue's answers onto
// the status codes the route documents: an occupied destination or a stale
// version is a 412, an absent source a 404.
func TestObjectRenameReportsCatalogueRefusals(t *testing.T) {
	for _, tc := range []struct {
		name   string
		reason error
		status int
	}{
		{"occupied destination", objects.ErrConflict, http.StatusPreconditionFailed},
		{"absent source", objects.ErrNotFound, http.StatusNotFound},
		{"closed collection", objects.ErrReadOnly, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend := &objectBackend{rename: func(objects.Address, objects.Address, string) (objects.Object, error) {
				return objects.Object{}, tc.reason
			}}
			server, token := resourceServer(t, backend)
			answer := resourceRequest(server, http.MethodPost, "/api/v1/jobRuns/e-1/objects/"+key64("old.txt")+":rename?scope=run", token, `{"key":"new.txt"}`,
				map[string]string{"Content-Type": "application/json"})
			if answer.Code != tc.status {
				t.Fatalf("status %d want %d: %s", answer.Code, tc.status, answer.Body)
			}
		})
	}
}

// TestObjectRenameRejectsAnEmptyOrUnreadableKey keeps the two key positions
// honest: the path key is base64url, the body key is raw and required.
func TestObjectRenameRejectsAnEmptyOrUnreadableKey(t *testing.T) {
	var seen renameRecord
	server, token := resourceServer(t, renameBackend(&seen))
	for _, tc := range []struct {
		name, path, body string
	}{
		{"unreadable path key", "/api/v1/jobRuns/e-1/objects/abc***:rename?scope=run", `{"key":"new.txt"}`},
		{"empty destination", "/api/v1/jobRuns/e-1/objects/" + key64("old.txt") + ":rename?scope=run", `{"key":""}`},
		{"no destination", "/api/v1/jobRuns/e-1/objects/" + key64("old.txt") + ":rename?scope=run", `{}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			answer := resourceRequest(server, http.MethodPost, tc.path, token, tc.body, map[string]string{"Content-Type": "application/json"})
			if answer.Code != http.StatusUnprocessableEntity && answer.Code != http.StatusBadRequest {
				t.Fatalf("status %d: %s", answer.Code, answer.Body)
			}
			if seen.destination.Key != "" {
				t.Fatalf("catalogue reached: %+v", seen)
			}
		})
	}
}

// TestObjectListingOrderReachesTheStore pins that the two new parameters are
// carried to the catalogue rather than dropped, on an operator scope and on
// the job scope alike.
func TestObjectListingOrderReachesTheStore(t *testing.T) {
	var seen objects.ListOptions
	backend := &objectBackend{list: func(options objects.ListOptions) (objects.Page, error) {
		seen = options
		return objects.Page{}, nil
	}}
	operator, _ := newTestServer(t, &testProject{authenticated: true, roles: []access.Role{access.RoleOperator}}, func(o *api.Options) { o.Objects = backend })
	job, token := resourceServer(t, backend)
	for _, tc := range []struct {
		name, path, credential string
		server                 *api.Server
	}{
		{"project", "/api/v1/project/objects?sort=size&order=desc", "the-key", operator},
		{"element", "/api/v1/elements/issue/42/objects?sort=size&order=desc", "the-key", operator},
		{"run", "/api/v1/runs/r-1/objects?sort=size&order=desc", "the-key", operator},
		{"job", "/api/v1/jobRuns/e-1/objects?scope=run&sort=size&order=desc", token, job},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seen = objects.ListOptions{}
			answer := resourceRequest(tc.server, http.MethodGet, tc.path, tc.credential, "", map[string]string{"Origin": testOrigin})
			if answer.Code != 200 {
				t.Fatalf("list: %d %s", answer.Code, answer.Body)
			}
			if seen.Sort != objects.BySize || seen.Order != objects.Descending {
				t.Fatalf("ordering lost: %+v", seen)
			}
		})
	}
	answer := resourceRequest(job, http.MethodGet, "/api/v1/jobRuns/e-1/objects?scope=run&sort=name", token, "", nil)
	if answer.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown sort column: %d %s", answer.Code, answer.Body)
	}
}
