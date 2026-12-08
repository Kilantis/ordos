package api_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

type activityObjectBackend struct {
	objectBackend
	filter    objects.ActivityFilter
	calls     int
	exhausted bool
}

func (b *activityObjectBackend) ObjectActivity(_ context.Context, filter objects.ActivityFilter) (objects.ActivityPage, error) {
	b.calls++
	b.filter = filter
	if b.exhausted {
		return objects.ActivityPage{Items: []objects.Operation{}}, nil
	}
	return objects.ActivityPage{Items: []objects.Operation{{ID: 9, ObjectID: "file-id", Revision: 2, BeforeRevision: 1, RunID: filter.RunID, ETag: "etag", BeforeETag: "old"}}, Next: 9}, nil
}
func TestRunActivityRoutes(t *testing.T) {
	b := &activityObjectBackend{}
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleOperator}, runs: map[string]workflow.Run{"r": {ID: "r"}, "other": {ID: "other"}}}
	server, _ := newTestServer(t, f, func(o *api.Options) { o.Objects = b })
	status, body := requestJSON(t, server, http.MethodGet, "/api/v1/runs/r/activity?jobRunId=j&operation=write&prefix=a%25&limit=3", "", operatorHeaders())
	if status != 200 || body["next"] == "" {
		t.Fatalf("activity: %d %#v", status, body)
	}
	if b.filter.RunID != "r" || b.filter.JobRunID != "j" || b.filter.Operation != "write" || b.filter.Prefix != "a%" || b.filter.Before != 0 || b.filter.Limit != 3 {
		t.Fatalf("filters %#v", b.filter)
	}
	next := body["next"].(string)
	item := body["items"].([]any)[0].(map[string]any)
	obj := item["objects"].(map[string]any)
	if obj["id"] != "file-id" || obj["revision"] != float64(2) || obj["beforeRevision"] != float64(1) {
		t.Fatalf("object identity: %+v", obj)
	}
	version := "file-id/revisions/2"
	beforeVersion := "file-id/revisions/1"
	status, _ = requestJSON(t, server, http.MethodGet, "/api/v1/runs/r/activity?jobRunId=j&operation=write&prefix=a%25&limit=3&cursor="+next, "", operatorHeaders())
	if status != 200 || b.filter.Before != 9 {
		t.Fatalf("continuation: %d %#v", status, b.filter)
	}
	for _, path := range []string{"/api/v1/runs/r/activity?cursor=" + next, "/api/v1/runs/r/activity?cursor=bad"} {
		before := b.calls
		status, _ = requestJSON(t, server, http.MethodGet, path, "", operatorHeaders())
		if status != 400 || b.calls != before {
			t.Fatalf("unbound cursor: %d", status)
		}
	}
	before := b.calls
	status, _ = requestJSON(t, server, http.MethodGet, "/api/v1/runs/missing/activity", "", operatorHeaders())
	if status != 404 || b.calls != before {
		t.Fatalf("missing run: %d", status)
	}
	answer := resourceRequest(server, "GET", "/api/v1/runs/r/activity/objects/"+version+"?offset=2&length=3", "the-key", "", nil)
	if answer.Code != 200 || answer.Body.String() != "new" || answer.Header().Get("X-Object-Size") != "10" || answer.Header().Get("ETag") != `"current"` {
		t.Fatalf("current content: %d %s %v", answer.Code, answer.Body, answer.Header())
	}
	answer = resourceRequest(server, "GET", "/api/v1/runs/r/activity/objects/"+beforeVersion, "the-key", "", nil)
	if answer.Code != 200 || answer.Body.String() != "old" || answer.Header().Get("ETag") != `"previous"` {
		t.Fatalf("before content: %d %s %v", answer.Code, answer.Body, answer.Header())
	}
	answer = resourceRequest(server, "GET", "/api/v1/runs/r/activity/objects/"+beforeVersion+"/metadata", "the-key", "", nil)
	if answer.Code != 200 || !strings.Contains(answer.Body.String(), `"etag":"previous"`) {
		t.Fatalf("before object: %d %s", answer.Code, answer.Body)
	}
	for _, suffix := range []string{"/metadata", ""} {
		before := b.calls
		answer := resourceRequest(server, "GET", "/api/v1/runs/missing/activity/objects/"+version+suffix, "the-key", "", nil)
		if answer.Code != 404 || b.calls != before {
			t.Fatalf("missing content run: %d", answer.Code)
		}
	}
	for _, suffix := range []string{"", "/metadata"} {
		answer = resourceRequest(server, "GET", "/api/v1/runs/other/activity/objects/"+version+suffix, "the-key", "", nil)
		if answer.Code != 404 {
			t.Fatalf("unrecorded run revision: %d %s", answer.Code, answer.Body)
		}
	}
	answer = resourceRequest(server, "DELETE", "/api/v1/runs/r/activity", "the-key", "", nil)
	if answer.Code != http.StatusNoContent {
		t.Fatalf("forget run activity: %d %s", answer.Code, answer.Body)
	}
	f.roles = []access.Role{access.Role("none")}
	for _, path := range []string{"/api/v1/runs/r/activity", "/api/v1/runs/r/activity/objects/" + version + "/metadata", "/api/v1/runs/r/activity/objects/" + version} {
		before := b.calls
		answer = resourceRequest(server, "GET", path, "the-key", "", nil)
		if answer.Code != 403 || b.calls != before {
			t.Fatalf("unauthorized activity: %d", answer.Code)
		}
	}
	if answer = resourceRequest(server, "DELETE", "/api/v1/runs/r/activity", "the-key", "", nil); answer.Code != 403 {
		t.Fatalf("unauthorized delete activity: %d", answer.Code)
	}
}

func (b *activityObjectBackend) ActivityVersion(_ context.Context, run string, id string, revision int64) (objects.Object, error) {
	b.calls++
	if run != "r" || id != "file-id" {
		return objects.Object{}, objects.ErrNotFound
	}
	if revision == 1 {
		return objects.Object{Key: "file", ETag: "previous", Size: 3}, nil
	}
	return objects.Object{Key: "file", ETag: "current", Size: 10}, nil
}
func (b *activityObjectBackend) OpenActivityVersion(_ context.Context, run string, id string, revision int64, match string, part objects.Range) (io.ReadCloser, objects.Object, error) {
	b.calls++
	if run != "r" || id != "file-id" {
		return nil, objects.Object{}, objects.ErrNotFound
	}
	if revision == 1 {
		if match != "" && match != "previous" {
			return nil, objects.Object{}, objects.ErrConflict
		}
		return io.NopCloser(strings.NewReader("old")), objects.Object{Key: "file", ETag: "previous", Size: 3}, nil
	}
	if match != "" && match != "current" {
		return nil, objects.Object{}, objects.ErrConflict
	}
	return io.NopCloser(strings.NewReader("new")), objects.Object{Key: "file", ETag: "current", Size: 10}, nil
}

func TestRunObjectRevisionPermissionSuffices(t *testing.T) {
	for _, tc := range []struct {
		permission access.Permission
		suffix     string
	}{
		{access.RunsActivityObjectsGet, ""},
		{access.RunsActivityObjectsMetadataGet, "/metadata"},
	} {
		t.Run(string(tc.permission), func(t *testing.T) {
			backend := &activityObjectBackend{}
			project := &testProject{authenticated: true, permissions: []access.Permission{tc.permission}, runs: map[string]workflow.Run{"r": {ID: "r"}}}
			server, _ := newTestServer(t, project, func(o *api.Options) { o.Objects = backend })
			answer := resourceRequest(server, "GET", "/api/v1/runs/r/activity/objects/file-id/revisions/1"+tc.suffix, "the-key", "", nil)
			if answer.Code != 200 {
				t.Fatalf("dedicated grant: %d %s", answer.Code, answer.Body)
			}
		})
	}
}

func TestRunActivity_ObjectIDDoesNotContinueIntoOtherResources(t *testing.T) {
	backend := &activityObjectBackend{exhausted: true}
	project := &testProject{authenticated: true, roles: []access.Role{access.RoleOperator}, runs: map[string]workflow.Run{"r": {ID: "r"}}}
	server, _ := newTestServer(t, project, func(o *api.Options) { o.Objects = backend })
	status, body := requestJSON(t, server, http.MethodGet, "/api/v1/runs/r/activity?objectId=file-id", "", operatorHeaders())
	if status != http.StatusOK || backend.filter.ObjectID != "file-id" || body["next"] != nil {
		t.Fatalf("object-only activity continued outside its filter: %d %v, filter %+v", status, body, backend.filter)
	}
	for _, query := range []string{"resource=knowledge&objectId=file-id", "resource=memories&objectId=file-id", "entryId=entry&objectId=file-id"} {
		before := backend.calls
		status, body := requestJSON(t, server, http.MethodGet, "/api/v1/runs/r/activity?"+query, "", operatorHeaders())
		if status != http.StatusBadRequest || backend.calls != before {
			t.Fatalf("conflicting filter %s: %d %v", query, status, body)
		}
	}
}

func TestRunActivityRejectsCursorForAnotherResource(t *testing.T) {
	backend := &activityObjectBackend{}
	project := &testProject{authenticated: true, roles: []access.Role{access.RoleOperator}, runs: map[string]workflow.Run{"r": {ID: "r"}}}
	server, _ := newTestServer(t, project, func(o *api.Options) { o.Objects = backend })
	for _, filter := range []string{"resource=objects", "objectId=file-id"} {
		path := "/api/v1/runs/r/activity?" + filter
		status, page := requestJSON(t, server, http.MethodGet, path, "", operatorHeaders())
		if status != http.StatusOK {
			t.Fatalf("first page: %d %v", status, page)
		}
		raw, err := base64.RawURLEncoding.DecodeString(page["next"].(string))
		if err != nil {
			t.Fatal(err)
		}
		var cursor map[string]string
		if err := json.Unmarshal(raw, &cursor); err != nil {
			t.Fatal(err)
		}
		cursor["position"] = "knowledge:"
		raw, err = json.Marshal(cursor)
		if err != nil {
			t.Fatal(err)
		}
		status, body := requestJSON(t, server, http.MethodGet, path+"&cursor="+base64.RawURLEncoding.EncodeToString(raw), "", operatorHeaders())
		if status != http.StatusBadRequest {
			t.Fatalf("%s with wrong resource cursor: %d %v", filter, status, body)
		}
	}
}
