package api_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/objects"
)

// metadataRecord captures what one label write asked of the catalogue.
type metadataRecord struct {
	address     objects.Address
	replacement map[string]string
	changes     map[string]*string
	limits      objects.MetadataLimits
	condition   objects.Condition
}

func metadataBackend(seen *metadataRecord) *objectBackend {
	return &objectBackend{
		setMetadata: func(a objects.Address, metadata map[string]string, limits objects.MetadataLimits, c objects.Condition) (objects.Object, error) {
			*seen = metadataRecord{address: a, replacement: metadata, limits: limits, condition: c}
			return objects.Object{Key: a.Key, ETag: "v1", Kind: "file", Size: 4, Metadata: metadata}, nil
		},
		patchMetadata: func(a objects.Address, changes map[string]*string, limits objects.MetadataLimits, c objects.Condition) (objects.Object, error) {
			*seen = metadataRecord{address: a, changes: changes, limits: limits, condition: c}
			return objects.Object{Key: a.Key, ETag: "v1", Kind: "file", Size: 4}, nil
		},
	}
}

// metadataPaths is the sub-route on each scope it is mounted on, the operator
// scopes addressed by an operator credential and the job scope by a token.
func metadataPaths(key string) []struct{ name, path, scope string } {
	return []struct{ name, path, scope string }{
		{"project", "/api/v1/project/objects/" + key64(key) + "/metadata", ""},
		{"assets", "/api/v1/assets/objects/" + key64(key) + "/metadata", ""},
		{"workflow", "/api/v1/workflows/w-1/objects/" + key64(key) + "/metadata", ""},
		{"element", "/api/v1/elements/issue/42/objects/" + key64(key) + "/metadata", ""},
		{"run", "/api/v1/runs/r-1/objects/" + key64(key) + "/metadata", ""},
		{"job", "/api/v1/jobRuns/e-1/objects/" + key64(key) + "/metadata?scope=run", "job"},
	}
}

// TestObjectMetadataOnEveryScope walks the label sub-route on every scope: the
// key binds from the path, GET answers the object with its labels, PUT
// replaces the whole set and PATCH merges, removing what it lists.
func TestObjectMetadataOnEveryScope(t *testing.T) {
	var seen metadataRecord
	backend := metadataBackend(&seen)
	operator, _ := newTestServer(t, &testProject{authenticated: true, roles: []access.Role{access.RoleOperator}}, func(o *api.Options) { o.Objects = backend })
	job, token := resourceServer(t, backend)
	for _, tc := range metadataPaths("notes/report.md") {
		t.Run(tc.name, func(t *testing.T) {
			server, credential := operator, "the-key"
			if tc.scope == "job" {
				server, credential = job, token
			}
			headers := map[string]string{"Origin": testOrigin, "Content-Type": "application/json", "If-Match": `"v1"`}

			answer := resourceRequest(server, http.MethodGet, tc.path, credential, "", headers)
			if answer.Code != 200 {
				t.Fatalf("read: %d %s", answer.Code, answer.Body)
			}
			var object objects.Object
			if json.Unmarshal(answer.Body.Bytes(), &object) != nil || object.Metadata["description"] != "a proof" {
				t.Fatalf("read answered %s", answer.Body)
			}

			seen = metadataRecord{}
			answer = resourceRequest(server, http.MethodPut, tc.path, credential, `{"metadata":{"description":"a report"}}`, headers)
			if answer.Code != 200 {
				t.Fatalf("replace: %d %s", answer.Code, answer.Body)
			}
			if seen.address.Key != "notes/report.md" || seen.replacement["description"] != "a report" || seen.condition.ETag != "v1" {
				t.Fatalf("catalogue saw %+v", seen)
			}
			if seen.limits.TotalBytes <= 0 {
				t.Fatalf("the write carried no label budget: %+v", seen.limits)
			}

			seen = metadataRecord{}
			answer = resourceRequest(server, http.MethodPatch, tc.path, credential, `{"metadata":{"stage":"final"},"remove":["description"]}`, headers)
			if answer.Code != 200 {
				t.Fatalf("update: %d %s", answer.Code, answer.Body)
			}
			stage, removed := seen.changes["stage"], seen.changes["description"]
			if stage == nil || *stage != "final" {
				t.Fatalf("merge did not set the label: %+v", seen.changes)
			}
			if _, listed := seen.changes["description"]; !listed || removed != nil {
				t.Fatalf("merge did not remove the label: %+v", seen.changes)
			}
		})
	}
}

// A label named both in metadata and in remove is a contradiction, not a
// precedence question for the server to settle silently.
func TestObjectMetadataRefusesContradictoryChange(t *testing.T) {
	var seen metadataRecord
	server, _ := newTestServer(t, &testProject{authenticated: true, roles: []access.Role{access.RoleOperator}}, func(o *api.Options) { o.Objects = metadataBackend(&seen) })
	answer := resourceRequest(server, http.MethodPatch, "/api/v1/project/objects/"+key64("report.md")+"/metadata", "the-key",
		`{"metadata":{"stage":"final"},"remove":["stage"]}`, map[string]string{"Origin": testOrigin, "Content-Type": "application/json"})
	if answer.Code != 400 {
		t.Fatalf("want 400, got %d %s", answer.Code, answer.Body)
	}
	if seen.address.Key != "" {
		t.Fatalf("the catalogue was reached anyway: %+v", seen)
	}
}

// The catalogue refuses a set over the installation's budget; the route
// reports that as 413, not as a malformed request.
func TestObjectMetadataOverTheBudget(t *testing.T) {
	backend := &objectBackend{setMetadata: func(objects.Address, map[string]string, objects.MetadataLimits, objects.Condition) (objects.Object, error) {
		return objects.Object{}, objects.ErrTooLarge
	}}
	server, _ := newTestServer(t, &testProject{authenticated: true, roles: []access.Role{access.RoleOperator}}, func(o *api.Options) { o.Objects = backend })
	answer := resourceRequest(server, http.MethodPut, "/api/v1/project/objects/"+key64("report.md")+"/metadata", "the-key",
		`{"metadata":{"description":"long"}}`, map[string]string{"Origin": testOrigin, "Content-Type": "application/json"})
	if answer.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("want 413, got %d %s", answer.Code, answer.Body)
	}
}

// Labelling is its own grant: a caller who may read and replace an object's
// bytes still needs the scope's metadata grants to read or write its labels.
func TestObjectMetadataNeedTheirOwnPermissions(t *testing.T) {
	var seen metadataRecord
	backend := metadataBackend(&seen)
	for _, tc := range []struct {
		name        string
		method      string
		body        string
		permissions []access.Permission
		status      int
	}{
		{"read without the grant", http.MethodGet, "", []access.Permission{access.ProjectObjectsGet, access.ProjectObjectsUpdate}, 403},
		{"read with the grant", http.MethodGet, "", []access.Permission{access.ProjectObjectsMetadataGet}, 200},
		{"write without the grant", http.MethodPut, `{"metadata":{}}`, []access.Permission{access.ProjectObjectsUpdate, access.ProjectObjectsMetadataGet}, 403},
		{"write with the grant", http.MethodPut, `{"metadata":{}}`, []access.Permission{access.ProjectObjectsMetadataUpdate}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, _ := newTestServer(t, &testProject{authenticated: true, permissions: tc.permissions}, func(o *api.Options) { o.Objects = backend })
			answer := resourceRequest(server, tc.method, "/api/v1/project/objects/"+key64("report.md")+"/metadata", "the-key", tc.body,
				map[string]string{"Origin": testOrigin, "Content-Type": "application/json"})
			if answer.Code != tc.status {
				t.Fatalf("want %d, got %d %s", tc.status, answer.Code, answer.Body)
			}
		})
	}
}

// The listing passes its label conditions and its opt-in through, and names
// the mistake when a condition is not spelled name=value.
func TestObjectListLabelConditions(t *testing.T) {
	var seen objects.ListOptions
	backend := &objectBackend{list: func(options objects.ListOptions) (objects.Page, error) {
		seen = options
		return objects.Page{}, nil
	}}
	server, _ := newTestServer(t, &testProject{authenticated: true, roles: []access.Role{access.RoleOperator}}, func(o *api.Options) { o.Objects = backend })
	answer := resourceRequest(server, http.MethodGet,
		"/api/v1/project/objects?meta=stage%3Dfinal&meta=owner%3Dteam%2C+with+a+comma&metaPrefix=description%3Da%20rep&includeMetadata=true", "the-key", "",
		map[string]string{"Origin": testOrigin})
	if answer.Code != 200 {
		t.Fatalf("list: %d %s", answer.Code, answer.Body)
	}
	// Repeating the parameter is what carries several conditions; a comma is
	// an ordinary character of a label value, not a separator.
	if seen.Metadata["stage"] != "final" || seen.Metadata["owner"] != "team, with a comma" || seen.MetaPrefixes["description"] != "a rep" || !seen.IncludeMetadata {
		t.Fatalf("catalogue saw %+v", seen)
	}

	answer = resourceRequest(server, http.MethodGet, "/api/v1/project/objects?meta=stage", "the-key", "", map[string]string{"Origin": testOrigin})
	if answer.Code != 400 {
		t.Fatalf("want 400 for a condition without a value, got %d %s", answer.Code, answer.Body)
	}

	// Every scope's listing binds the same parameters, including the nested
	// ones whose input carries a path of its own and the job scope, which
	// carries its selection in the query instead.
	job, token := resourceServer(t, backend)
	for _, tc := range []struct{ path, credential, extra string }{
		{"/api/v1/assets/objects", "the-key", ""},
		{"/api/v1/elements/issue/42/objects", "the-key", ""},
		{"/api/v1/runs/r-1/objects", "the-key", ""},
		{"/api/v1/jobRuns/e-1/objects", token, "scope=run&"},
	} {
		listing, credential := server, tc.credential
		if tc.extra != "" {
			listing = job
		}
		seen = objects.ListOptions{}
		if answer := resourceRequest(listing, http.MethodGet, tc.path+"?"+tc.extra+"meta=stage%3Dfinal&meta=owner%3Dteam", credential, "", map[string]string{"Origin": testOrigin}); answer.Code != 200 {
			t.Fatalf("%s: %d %s", tc.path, answer.Code, answer.Body)
		}
		if len(seen.Metadata) != 2 || seen.Metadata["owner"] != "team" {
			t.Fatalf("%s saw %+v", tc.path, seen.Metadata)
		}
	}
}
