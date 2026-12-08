package api_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/objects"
)

func TestGlobalObjectPermissions(t *testing.T) {
	for _, tc := range []struct {
		method, path string
		permission   access.Permission
	}{
		{"POST", "/objects:search", access.ObjectsSearch},
		{"GET", "/objects/object-id", access.ObjectsGet},
		{"GET", "/objects/object-id/metadata", access.ObjectsMetadataGet},
		{"GET", "/objects/object-id/revisions/2", access.ObjectsRevisionsGet},
		{"GET", "/objects/object-id/revisions/2/metadata", access.ObjectsRevisionsMetadataGet},
	} {
		t.Run(string(tc.permission), func(t *testing.T) {
			calls := 0
			obj := objects.Object{ID: "object-id", Revision: 2, Namespace: "assets", Key: "report.txt", Kind: objects.File, ETag: "etag", Size: 4}
			backend := &objectBackend{
				openSession: func(*access.Job, api.ObjectTarget, bool) error {
					t.Fatal("global routes must not open scoped sessions")
					return nil
				},
				getByID: func(id string) (objects.Object, error) {
					calls++
					if id != "object-id" {
						t.Fatalf("id %q", id)
					}
					return obj, nil
				},
				revision: func(id string, revision int64) (objects.Object, error) {
					calls++
					if id != "object-id" || revision != 2 {
						t.Fatalf("revision %s/%d", id, revision)
					}
					return obj, nil
				},
				openRevision: func(id string, revision int64, _ string, _ objects.Range) (io.ReadCloser, objects.Object, error) {
					calls++
					if id != "object-id" || revision != 2 {
						t.Fatalf("content revision %s/%d", id, revision)
					}
					return io.NopCloser(strings.NewReader("data")), obj, nil
				},
				search: func(objects.SearchQuery) (objects.SearchPage, error) {
					calls++
					return objects.SearchPage{Items: []objects.Object{obj}}, nil
				},
			}
			project := &testProject{authenticated: true, permissions: []access.Permission{tc.permission}}
			server, _ := newTestServer(t, project, func(o *api.Options) { o.Objects = backend })
			body := ""
			if tc.method == "POST" {
				body = `{"q":"report"}`
			}
			answer := resourceRequest(server, tc.method, "/api/v1"+tc.path, "the-key", body, map[string]string{"Content-Type": "application/json"})
			if answer.Code != http.StatusOK || calls == 0 {
				t.Fatalf("dedicated grant: %d %s calls %d", answer.Code, answer.Body, calls)
			}
			before := calls
			project.permissions = []access.Permission{access.ProjectObjectsGet, access.AssetsObjectsGet}
			answer = resourceRequest(server, tc.method, "/api/v1"+tc.path, "the-key", body, map[string]string{"Content-Type": "application/json"})
			if answer.Code != http.StatusForbidden || calls != before {
				t.Fatalf("scoped grants: %d %s calls %d", answer.Code, answer.Body, calls)
			}
		})
	}
}

func TestGlobalObjectSearchFilters(t *testing.T) {
	var query objects.SearchQuery
	backend := &objectBackend{search: func(q objects.SearchQuery) (objects.SearchPage, error) {
		query = q
		return objects.SearchPage{Items: []objects.Object{}, Next: "next"}, nil
	}}
	server, _ := newTestServer(t, &testProject{authenticated: true, permissions: []access.Permission{access.ObjectsSearch}}, func(o *api.Options) { o.Objects = backend })
	status, body := requestJSON(t, server, "POST", "/api/v1/objects:search", `{"scope":"element","elementType":"issue","elementId":"42","q":"report","prefix":"docs/","cursor":"previous","limit":7}`, operatorHeaders())
	if status != 200 || body["next"] != "next" {
		t.Fatalf("search: %d %+v", status, body)
	}
	if query.Scope != objects.Element || query.ElementType != "issue" || query.ElementID != "42" || query.Text != "report" || query.Prefix != "docs/" || query.Cursor != "previous" || query.Limit != 7 {
		t.Fatalf("query %+v", query)
	}
	status, _ = requestJSON(t, server, "POST", "/api/v1/objects:search", `{"scope":"output","runId":"run-1"}`, operatorHeaders())
	if status != 400 {
		t.Fatalf("output run filter: %d", status)
	}
	status, _ = requestJSON(t, server, "POST", "/api/v1/objects:search", `{"scope":"workflow","workflowId":"build"}`, operatorHeaders())
	if status != 200 || query.Scope != objects.Workflow || query.WorkflowID != "build" {
		t.Fatalf("workflow filter: status %d, query %+v", status, query)
	}
}

func TestGlobalObjectRevisionRangeAndConflict(t *testing.T) {
	backend := &objectBackend{openRevision: func(id string, revision int64, match string, part objects.Range) (io.ReadCloser, objects.Object, error) {
		if id != "object-id" || revision != 2 || part.Offset != 2 || part.Length != 3 {
			t.Fatalf("read %q %d %+v", id, revision, part)
		}
		if match != "etag" {
			return nil, objects.Object{}, objects.ErrConflict
		}
		return io.NopCloser(strings.NewReader("abc")), objects.Object{ID: id, Revision: revision, ETag: "etag", Size: 10, Kind: objects.File}, nil
	}}
	server, _ := newTestServer(t, &testProject{authenticated: true, permissions: []access.Permission{access.ObjectsRevisionsGet}}, func(o *api.Options) { o.Objects = backend })
	path := "/api/v1/objects/object-id/revisions/2?offset=2&length=3"
	answer := resourceRequest(server, "GET", path, "the-key", "", map[string]string{"If-Match": `"etag"`})
	if answer.Code != 200 || answer.Body.String() != "abc" || answer.Header().Get("Content-Length") != "3" || answer.Header().Get("X-Object-Size") != "10" {
		t.Fatalf("range: %d %s %+v", answer.Code, answer.Body, answer.Header())
	}
	answer = resourceRequest(server, "GET", path, "the-key", "", map[string]string{"If-Match": `"old"`})
	if answer.Code != http.StatusPreconditionFailed {
		t.Fatalf("conflict %d %s", answer.Code, answer.Body)
	}
}
