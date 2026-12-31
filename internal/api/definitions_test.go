package api_test

import (
	"context"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
)

func TestDefinitionsDrafts_ViewerCannotMutate(t *testing.T) {
	// The nil draft port would panic if authorization let a mutation through.
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleViewer}}
	server, _ := newTestServer(t, f)
	for _, request := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/definitions/drafts", ""},
		{http.MethodPatch, "/api/v1/definitions/drafts/draft", `{"etag":"1","definitions":{"variables":{"zone":"a"}}}`},
		{http.MethodPut, "/api/v1/definitions/drafts/draft", `{"definitions":{"workflows":{},"triggers":{}}}`},
		{http.MethodPost, "/api/v1/definitions/drafts/draft:validate", ""},
		{http.MethodPost, "/api/v1/definitions/drafts/draft:publish", ""},
		{http.MethodDelete, "/api/v1/definitions/drafts/draft", ""},
	} {
		status, body := requestJSON(t, server, request.method, request.path, request.body, operatorHeaders())
		if status != http.StatusForbidden || body["errorCode"] != string(api.InsufficientPermission) {
			t.Errorf("%s %s: %d, %v; want permission refusal", request.method, request.path, status, body)
		}
	}
}

// versionsPort answers version reads and records publications.
type versionsPort struct {
	api.DefinitionsDrafts
	cursors   []string
	published []publication
}

type publication struct {
	id, etag, author string
	metadata         map[string]string
}

func (p *versionsPort) ListVersions(_ context.Context, query definitions.VersionQuery) (api.DefinitionsVersionPage, error) {
	p.cursors = append(p.cursors, query.Cursor)
	if query.Cursor == "" {
		return api.DefinitionsVersionPage{Items: []api.DefinitionsVersionSummary{{Version: 2, Author: "bob", Metadata: map[string]string{}}}, Next: "2"}, nil
	}
	return api.DefinitionsVersionPage{Items: []api.DefinitionsVersionSummary{{Version: 1, Author: "migration", Metadata: map[string]string{}}}}, nil
}

func (p *versionsPort) GetVersion(_ context.Context, number int64) (api.DefinitionsVersion, error) {
	if number != 1 {
		return api.DefinitionsVersion{}, definitions.ErrNoVersion
	}
	return api.DefinitionsVersion{
		DefinitionsVersionSummary: api.DefinitionsVersionSummary{Version: 1, PublishedAt: testTime, Author: "alice", Metadata: map[string]string{"ticket": "FAC-12"}},
		Definitions:               api.Definitions{Workflows: map[string]api.WorkflowSpec{"build": {Steps: []api.WorkflowStep{{Name: "compile"}}}}, Triggers: map[string]definitions.EndpointDeclaration{}},
	}, nil
}

func (p *versionsPort) PublishDraft(_ context.Context, id, etag string, caller access.Caller, published api.DraftPublication) (api.DefinitionsVersionSummary, error) {
	p.published = append(p.published, publication{id, etag, caller.ID, published.Metadata})
	return api.DefinitionsVersionSummary{Version: int64(len(p.published)), PublishedAt: testTime, Author: caller.ID, Metadata: map[string]string{}}, nil
}

func TestDefinitionsVersions_ViewerPagesAndReadsVersions(t *testing.T) {
	versions := &versionsPort{}
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleViewer}, DefinitionsDrafts: versions}
	server, _ := newTestServer(t, f)
	status, page := requestJSON(t, server, http.MethodGet, "/api/v1/definitions/versions?limit=1", "", operatorHeaders())
	next, _ := page["next"].(string)
	if status != http.StatusOK || next == "" || next == "2" {
		t.Fatalf("first page: %d, %v; want an opaque continuation", status, page)
	}
	status, page = requestJSON(t, server, http.MethodGet, "/api/v1/definitions/versions?limit=1&cursor="+next, "", operatorHeaders())
	items, _ := page["items"].([]any)
	if status != http.StatusOK || len(items) != 1 || page["next"] != nil {
		t.Fatalf("last page: %d, %v", status, page)
	}
	if !slices.Equal(versions.cursors, []string{"", "2"}) {
		t.Fatalf("port cursors = %q, want the backend position back", versions.cursors)
	}

	status, version := requestJSON(t, server, http.MethodGet, "/api/v1/definitions/versions/1", "", operatorHeaders())
	if status != http.StatusOK || version["version"] != 1.0 || version["author"] != "alice" || version["workflows"] == nil || version["triggers"] == nil {
		t.Fatalf("version 1: %d, %v; want its record beside its workflows and triggers", status, version)
	}
	if metadata, _ := version["metadata"].(map[string]any); metadata["ticket"] != "FAC-12" {
		t.Fatalf("version 1 metadata = %v", version["metadata"])
	}
	status, missing := requestJSON(t, server, http.MethodGet, "/api/v1/definitions/versions/9", "", operatorHeaders())
	if status != http.StatusNotFound || missing["errorCode"] != string(api.NotFound) {
		t.Fatalf("missing version: %d, %v", status, missing)
	}
}

func TestDefinitionsVersions_ListAndReadAreSeparatePermissions(t *testing.T) {
	f := &testProject{authenticated: true, permissions: []access.Permission{access.DefinitionsVersionsList}, DefinitionsDrafts: &versionsPort{}}
	server, _ := newTestServer(t, f)
	if status, body := requestJSON(t, server, http.MethodGet, "/api/v1/definitions/versions", "", operatorHeaders()); status != http.StatusOK {
		t.Fatalf("list: %d, %v", status, body)
	}
	status, body := requestJSON(t, server, http.MethodGet, "/api/v1/definitions/versions/1", "", operatorHeaders())
	if args, _ := body["args"].(map[string]any); status != http.StatusForbidden || args["permission"] != string(access.DefinitionsVersionsGet) {
		t.Fatalf("read without definitions.versions.get: %d, %v", status, body)
	}
}

func TestDefinitionsDrafts_PublicationRecordsCallerAndMetadata(t *testing.T) {
	versions := &versionsPort{}
	f := &testProject{authenticated: true, callerID: "alice", roles: []access.Role{access.RoleUser}, DefinitionsDrafts: versions}
	server, _ := newTestServer(t, f)
	path := "/api/v1/definitions/drafts/draft-1:publish?etag=2"
	if status, body := requestJSON(t, server, http.MethodPost, path, `{"metadata":{"ticket":"FAC-12","git.commit":"0123abc"}}`, operatorHeaders()); status != http.StatusOK || body["version"] != float64(1) {
		t.Fatalf("publish with metadata: %d, %v", status, body)
	}
	if status, body := requestJSON(t, server, http.MethodPost, path, "", operatorHeaders()); status != http.StatusOK || body["version"] != float64(2) {
		t.Fatalf("publish without a body: %d, %v", status, body)
	}
	if status, _ := requestJSON(t, server, http.MethodPost, path, `{"metadata":{"ticket":12}}`, operatorHeaders()); status < 400 || status >= 500 {
		t.Fatalf("non-text metadata value: %d, want a refusal", status)
	}
	want := []publication{
		{"draft-1", "2", "alice", map[string]string{"ticket": "FAC-12", "git.commit": "0123abc"}},
		{"draft-1", "2", "alice", nil},
	}
	if !reflect.DeepEqual(versions.published, want) {
		t.Fatalf("publications = %+v, want %+v", versions.published, want)
	}
}

// editingPort records the authors of draft writes and answers stale edits
// with the current revision.
type editingPort struct {
	api.DefinitionsDrafts
	authors []string
	changed error
}

func (p *editingPort) CreateDraft(_ context.Context, author string, _ definitions.DraftStart) (api.DefinitionsDraft, error) {
	p.authors = append(p.authors, author)
	return api.DefinitionsDraft{DefinitionsDraftSummary: api.DefinitionsDraftSummary{ID: "draft-1", Revision: 1, ETag: "1", Author: author, SavedAt: testTime}, Definitions: api.Definitions{Workflows: map[string]api.WorkflowSpec{}, Triggers: map[string]definitions.EndpointDeclaration{}}}, nil
}

func (p *editingPort) SaveDraft(_ context.Context, id string, definitions api.Definitions, etag, author string) (api.DefinitionsDraft, error) {
	p.authors = append(p.authors, author)
	if p.changed != nil {
		return api.DefinitionsDraft{}, p.changed
	}
	return api.DefinitionsDraft{DefinitionsDraftSummary: api.DefinitionsDraftSummary{ID: id, Revision: 2, ETag: "2", Author: author, SavedAt: testTime.Add(time.Minute)}, Definitions: definitions}, nil
}

func (p *editingPort) PublishDraft(context.Context, string, string, access.Caller, api.DraftPublication) (api.DefinitionsVersionSummary, error) {
	return api.DefinitionsVersionSummary{}, p.changed
}

// GetDraft answers a draft holding one workflow and one variable.
func (p *editingPort) GetDraft(_ context.Context, id string) (api.DefinitionsDraft, error) {
	return api.DefinitionsDraft{
		DefinitionsDraftSummary: api.DefinitionsDraftSummary{ID: id, Revision: 1, ETag: "1"},
		Definitions: api.Definitions{
			Workflows: map[string]api.WorkflowSpec{"build": {Steps: []api.WorkflowStep{{Name: "compile"}}}},
			Triggers:  map[string]definitions.EndpointDeclaration{},
			Variables: map[string]definitions.Variable{"region": definitions.Plain("west")},
		},
	}, nil
}

func TestDefinitionsDrafts_PatchChangesOnlyTheNamedDefinitions(t *testing.T) {
	drafts := &editingPort{}
	f := &testProject{authenticated: true, callerID: "alice", roles: []access.Role{access.RoleUser}, DefinitionsDrafts: drafts}
	server, _ := newTestServer(t, f)
	body := `{"etag":"1","definitions":{"workflows":{"release":{"steps":[{"name":"ship"}]}},"variables":{"region":null,"zone":"a"}}}`
	status, saved := requestJSON(t, server, http.MethodPatch, "/api/v1/definitions/drafts/draft-1", body, operatorHeaders())
	if status != http.StatusOK {
		t.Fatalf("patch: %d, %v", status, saved)
	}
	defs := saved["definitions"].(map[string]any)
	workflows := defs["workflows"].(map[string]any)
	if _, kept := workflows["build"]; !kept || len(workflows) != 2 {
		t.Fatalf("workflows = %v, want build kept and release added", workflows)
	}
	if variables := defs["variables"].(map[string]any); len(variables) != 1 || variables["zone"] != "a" {
		t.Fatalf("variables = %v, want region removed and zone added", variables)
	}
	if status, _ := requestJSON(t, server, http.MethodPatch, "/api/v1/definitions/drafts/draft-1", `{"etag":"1","definitions":{"workflow":{}}}`, operatorHeaders()); status != http.StatusUnprocessableEntity {
		t.Fatalf("misspelled field: %d, want 422", status)
	}
}

func TestDefinitionsDrafts_RevisionsRecordTheirAuthorAndTime(t *testing.T) {
	drafts := &editingPort{}
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleUser}, DefinitionsDrafts: drafts}
	server, _ := newTestServer(t, f)
	f.callerID = "alice"
	status, created := requestJSON(t, server, http.MethodPost, "/api/v1/definitions/drafts", "", operatorHeaders())
	if status != http.StatusCreated || created["author"] != "alice" || created["savedAt"] != "2026-03-04T10:00:00Z" {
		t.Fatalf("create: %d, %v; want revision 1 by alice with its time", status, created)
	}
	f.callerID = "bob"
	status, saved := requestJSON(t, server, http.MethodPut, "/api/v1/definitions/drafts/draft-1", `{"etag":"1","definitions":{"workflows":{},"triggers":{}}}`, operatorHeaders())
	if status != http.StatusOK || saved["author"] != "bob" || saved["savedAt"] != "2026-03-04T10:01:00Z" {
		t.Fatalf("save: %d, %v; want revision 2 by bob with its time", status, saved)
	}
	if want := []string{"alice", "bob"}; !slices.Equal(drafts.authors, want) {
		t.Fatalf("draft writes by %q, want the callers %q", drafts.authors, want)
	}
}

func TestDefinitionsDrafts_StaleEditsDescribeTheCurrentRevision(t *testing.T) {
	for _, test := range []struct {
		name    string
		changed *definitions.DraftChangedError
		args    map[string]any
	}{
		{"recorded author", &definitions.DraftChangedError{Revision: 9, Author: "bob", SavedAt: testTime.Add(time.Second / 4)},
			map[string]any{"revision": "9", "author": "bob", "savedAt": "2026-03-04T10:00:00.25Z"}},
		{"revision saved before authors", &definitions.DraftChangedError{Revision: 9}, map[string]any{"revision": "9"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := &testProject{authenticated: true, callerID: "alice", roles: []access.Role{access.RoleUser}, DefinitionsDrafts: &editingPort{changed: test.changed}}
			server, _ := newTestServer(t, f)
			for _, request := range []struct{ method, path, body string }{
				{http.MethodPut, "/api/v1/definitions/drafts/draft-1", `{"etag":"8","definitions":{"workflows":{},"triggers":{}}}`},
				{http.MethodPost, "/api/v1/definitions/drafts/draft-1:publish?etag=8", ""},
			} {
				status, body := requestJSON(t, server, request.method, request.path, request.body, operatorHeaders())
				message, _ := body["message"].(string)
				if status != http.StatusConflict || body["errorCode"] != string(api.Conflict) || !reflect.DeepEqual(body["args"], test.args) || !strings.Contains(message, "revision 9") {
					t.Errorf("%s %s: %d, %v; want a conflict with args %v", request.method, request.path, status, body, test.args)
				}
			}
		})
	}
}

func TestDefinitionsDrafts_PatchRequiresTheRevisionItRead(t *testing.T) {
	drafts := &editingPort{}
	f := &testProject{authenticated: true, callerID: "alice", roles: []access.Role{access.RoleUser}, DefinitionsDrafts: drafts}
	server, _ := newTestServer(t, f)
	for _, tc := range []struct {
		body string
		want int
	}{
		{`{"etag":"2","definitions":{"variables":{"zone":"a"}}}`, http.StatusConflict},
		{`{"etag":"stale","definitions":{"variables":{"zone":"a"}}}`, http.StatusConflict},
		{`{"etag":"1"}`, http.StatusBadRequest},
		{`{"etag":"1","definitions":null}`, http.StatusBadRequest},
		{`{"definitions":{}}`, http.StatusBadRequest},
	} {
		status, _ := requestJSON(t, server, http.MethodPatch, "/api/v1/definitions/drafts/draft-1", tc.body, operatorHeaders())
		if status != tc.want {
			t.Errorf("%s: got %d, want %d", tc.body, status, tc.want)
		}
	}
	if len(drafts.authors) != 0 {
		t.Fatal("invalid patch reached SaveDraft")
	}
}

func TestDefinitionsDrafts_RejectAmbiguousWrites(t *testing.T) {
	drafts := &editingPort{}
	server, _ := newTestServer(t, &testProject{authenticated: true, callerID: "alice", roles: []access.Role{access.RoleUser}, DefinitionsDrafts: drafts})
	for _, method := range []string{http.MethodPut, http.MethodPatch} {
		for _, fields := range []string{
			`"variables":{"region":"west","region":null}`,
			`"Variables":{"region":null}`,
			`"elements":{},"prompts":{"note":"first","note":"second"}`,
		} {
			body := `{"etag":"1","definitions":{"triggers":{},"workflows":{},` + fields + `}}`
			if status, _ := requestJSON(t, server, method, "/api/v1/definitions/drafts/draft-1", body, operatorHeaders()); status != http.StatusUnprocessableEntity {
				t.Errorf("%s %s: got %d", method, fields, status)
			}
		}
	}
	if len(drafts.authors) != 0 {
		t.Fatal("ambiguous request reached SaveDraft")
	}
}
