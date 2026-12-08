package api_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/objects"
)

// key64 encodes a raw object key the way every keyed objects route now
// addresses it: base64url (RFC 4648 §5, unpadded).
func key64(key string) string { return base64.RawURLEncoding.EncodeToString([]byte(key)) }

type objectBackend struct {
	getByID       func(string) (objects.Object, error)
	revision      func(string, int64) (objects.Object, error)
	openRevision  func(string, int64, string, objects.Range) (io.ReadCloser, objects.Object, error)
	search        func(objects.SearchQuery) (objects.SearchPage, error)
	openSession   func(*access.Job, api.ObjectTarget, bool) error
	head          func(context.Context, objects.Address) (objects.Object, error)
	put           func(context.Context, objects.Address, objects.Object, io.Reader, int64, objects.Condition) (objects.Object, error)
	open          func(context.Context, objects.Address, string, objects.Range) (io.ReadCloser, objects.Object, error)
	remove        func(objects.Condition) error
	list          func(objects.ListOptions) (objects.Page, error)
	rename        func(objects.Address, objects.Address, string) (objects.Object, error)
	metadata      func(objects.Address) (objects.Object, error)
	setMetadata   func(objects.Address, map[string]string, objects.MetadataLimits, objects.Condition) (objects.Object, error)
	patchMetadata func(objects.Address, map[string]*string, objects.MetadataLimits, objects.Condition) (objects.Object, error)
}

func (b *objectBackend) OpenObjects(_ context.Context, _ access.Caller, job *access.Job, target api.ObjectTarget, write bool) (api.ObjectSession, error) {
	if b.openSession != nil {
		if err := b.openSession(job, target, write); err != nil {
			return api.ObjectSession{}, err
		}
	}
	return api.ObjectSession{Objects: b, Namespace: "resolved"}, nil
}
func (b *objectBackend) InputManifest(context.Context, access.Caller, *access.Job, api.ObjectTarget) (api.InputManifest, error) {
	return api.InputManifest{Latest: "event-1", Events: []api.InputEvent{{ID: "event-1", Event: "comment", Files: []objects.Object{{Key: "proof", ETag: "v1", Kind: "file"}}}}}, nil
}
func (b *objectBackend) ForgetRun(context.Context, string) error { return nil }
func (b *objectBackend) Head(ctx context.Context, a objects.Address) (objects.Object, error) {
	if b.head != nil {
		return b.head(ctx, a)
	}
	return objects.Object{Key: "proof", ETag: "v1", Kind: "file", Size: 4}, nil
}
func (b *objectBackend) Open(ctx context.Context, a objects.Address, etag string, r objects.Range) (io.ReadCloser, objects.Object, error) {
	if b.open != nil {
		return b.open(ctx, a, etag, r)
	}
	return io.NopCloser(strings.NewReader("data")), objects.Object{ETag: "v1", Size: 4, Kind: "file"}, nil
}
func (b *objectBackend) Put(ctx context.Context, a objects.Address, o objects.Object, r io.Reader, n int64, c objects.Condition) (objects.Object, error) {
	if b.put != nil {
		return b.put(ctx, a, o, r, n, c)
	}
	_, err := io.Copy(io.Discard, r)
	o.Key = a.Key
	o.ETag = "v2"
	return o, err
}
func (b *objectBackend) Delete(_ context.Context, _ objects.Address, c objects.Condition) error {
	if b.remove != nil {
		return b.remove(c)
	}
	return nil
}
func (b *objectBackend) List(_ context.Context, _ string, options objects.ListOptions) (objects.Page, error) {
	if b.list != nil {
		return b.list(options)
	}
	return objects.Page{}, nil
}
func (b *objectBackend) Rename(_ context.Context, source, destination objects.Address, match string) (objects.Object, error) {
	if b.rename != nil {
		return b.rename(source, destination, match)
	}
	return objects.Object{Key: destination.Key, ETag: "v1", Kind: "file", Size: 4}, nil
}
func (b *objectBackend) Metadata(_ context.Context, a objects.Address) (objects.Object, error) {
	if b.metadata != nil {
		return b.metadata(a)
	}
	return objects.Object{Key: a.Key, ETag: "v1", Kind: "file", Size: 4, Metadata: map[string]string{"description": "a proof"}}, nil
}
func (b *objectBackend) SetMetadata(_ context.Context, a objects.Address, metadata map[string]string, limits objects.MetadataLimits, c objects.Condition) (objects.Object, error) {
	if b.setMetadata != nil {
		return b.setMetadata(a, metadata, limits, c)
	}
	return objects.Object{Key: a.Key, ETag: "v1", Kind: "file", Size: 4, Metadata: metadata}, nil
}
func (b *objectBackend) PatchMetadata(_ context.Context, a objects.Address, changes map[string]*string, limits objects.MetadataLimits, c objects.Condition) (objects.Object, error) {
	if b.patchMetadata != nil {
		return b.patchMetadata(a, changes, limits, c)
	}
	metadata := map[string]string{}
	for name, value := range changes {
		if value != nil {
			metadata[name] = *value
		}
	}
	return objects.Object{Key: a.Key, ETag: "v1", Kind: "file", Size: 4, Metadata: metadata}, nil
}
func resourceRequest(server http.Handler, method, path, token, body string, headers map[string]string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	request.Header.Set("Content-Type", "application/octet-stream")
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	answer := httptest.NewRecorder()
	server.ServeHTTP(answer, request)
	return answer
}
func resourceServer(t *testing.T, b *objectBackend, configure ...func(*api.Options)) (*api.Server, string) {
	t.Helper()
	options := []func(*api.Options){func(o *api.Options) { o.Objects = b }}
	options = append(options, configure...)
	server, signer := newTestServer(t, &testProject{}, options...)
	token, err := signer.Issue(access.Job{Execution: "e-1"}, testTime)
	if err != nil {
		t.Fatal(err)
	}
	return server, token
}
func TestObjectsWriteConditions(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		headers     map[string]string
		want        objects.Condition
		status      int
	}{
		{name: "create", headers: map[string]string{"If-None-Match": "*"}, status: 200},
		{name: "implicit create", status: 200},
		{name: "update", headers: map[string]string{"If-Match": `"v1"`}, want: objects.Condition{ETag: "v1"}, status: 200},
		{name: "force", query: "&force=true", want: objects.Condition{Force: true}, status: 200},
		{name: "unquoted", headers: map[string]string{"If-Match": "v1"}, status: 400},
		{name: "single quote", headers: map[string]string{"If-Match": "'v'"}, status: 400},
		{name: "backtick", headers: map[string]string{"If-Match": "`v`"}, status: 400},
		{name: "weak", headers: map[string]string{"If-Match": `W/"v1"`}, status: 400},
		{name: "contradictory", query: "&force=true", headers: map[string]string{"If-Match": `"v1"`}, status: 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			b := &objectBackend{put: func(_ context.Context, a objects.Address, o objects.Object, r io.Reader, size int64, c objects.Condition) (objects.Object, error) {
				calls++
				if c != tc.want || a.Namespace != "resolved" || a.Key != "file" {
					t.Fatalf("wrong mutation: %+v %+v", a, c)
				}
				data, _ := io.ReadAll(r)
				if string(data) != "data" || size != 4 {
					t.Fatalf("body %q size %d", data, size)
				}
				return objects.Object{Key: "file", ETag: "v2", Kind: "file"}, nil
			}}
			server, token := resourceServer(t, b)
			answer := resourceRequest(server, "PUT", "/api/v1/jobRuns/e-1/objects/"+key64("file")+"?scope=run&allowMissing=true"+tc.query, token, "data", tc.headers)
			if answer.Code != tc.status {
				t.Fatalf("status %d want %d: %s", answer.Code, tc.status, answer.Body)
			}
			if tc.status == 200 {
				if calls != 1 || answer.Header().Get("ETag") != `"v2"` {
					t.Fatal("missing write or quoted ETag")
				}
			} else if calls != 0 {
				t.Fatal("invalid mutation reached store")
			}
		})
	}
}
func TestObjectsAllowMissing(t *testing.T) {
	b := &objectBackend{head: func(context.Context, objects.Address) (objects.Object, error) {
		return objects.Object{}, objects.ErrNotFound
	}}
	server, token := resourceServer(t, b)
	if answer := resourceRequest(server, "PUT", "/api/v1/jobRuns/e-1/objects/"+key64("file")+"?scope=run", token, "data", nil); answer.Code != 404 {
		t.Fatalf("write without allowMissing: %d %s", answer.Code, answer.Body)
	}
	if answer := resourceRequest(server, "PUT", "/api/v1/jobRuns/e-1/objects/"+key64("file")+"?scope=run&allowMissing=true", token, "data", nil); answer.Code != 200 {
		t.Fatalf("write with allowMissing: %d %s", answer.Code, answer.Body)
	}
}
func TestObjectsConflictAndDelete(t *testing.T) {
	b := &objectBackend{put: func(context.Context, objects.Address, objects.Object, io.Reader, int64, objects.Condition) (objects.Object, error) {
		return objects.Object{}, objects.ErrConflict
	}}
	server, token := resourceServer(t, b)
	if answer := resourceRequest(server, "PUT", "/api/v1/jobRuns/e-1/objects/"+key64("file")+"?scope=run&allowMissing=true", token, "data", nil); answer.Code != 412 {
		t.Fatalf("conflict %d %s", answer.Code, answer.Body)
	}
	b.put = func(context.Context, objects.Address, objects.Object, io.Reader, int64, objects.Condition) (objects.Object, error) {
		return objects.Object{}, objects.ErrReadOnly
	}
	if answer := resourceRequest(server, "PUT", "/api/v1/jobRuns/e-1/output/content?key=file&force=true", token, "data", nil); answer.Code != 403 || strings.Contains(answer.Body.String(), "use force") {
		t.Fatalf("closed output %d %s", answer.Code, answer.Body)
	}
	if answer := resourceRequest(server, "DELETE", "/api/v1/jobRuns/e-1/objects/"+key64("file")+"?scope=run", token, "", nil); answer.Code != 428 {
		t.Fatalf("unguarded deletion %d", answer.Code)
	}
	b.remove = func(c objects.Condition) error {
		if c.ETag != "v1" || c.Force {
			t.Fatal(c)
		}
		return nil
	}
	if answer := resourceRequest(server, "DELETE", "/api/v1/jobRuns/e-1/objects/"+key64("file")+"?scope=run", token, "", map[string]string{"If-Match": `"v1"`}); answer.Code != 204 {
		t.Fatalf("delete %d %s", answer.Code, answer.Body)
	}
}
func TestObjectsInvalidKeyEncoding(t *testing.T) {
	server, token := resourceServer(t, &objectBackend{})
	if answer := resourceRequest(server, "GET", "/api/v1/jobRuns/e-1/objects/not-base64!!!?scope=run", token, "", nil); answer.Code != 400 {
		t.Fatalf("invalid key: %d %s", answer.Code, answer.Body)
	}
}
func TestObjectsHead(t *testing.T) {
	server, token := resourceServer(t, &objectBackend{})
	answer := resourceRequest(server, "HEAD", "/api/v1/jobRuns/e-1/objects/"+key64("proof")+"?scope=run", token, "", nil)
	if answer.Code != 200 || answer.Header().Get("ETag") != `"v1"` || answer.Header().Get("X-Object-Size") != "4" || answer.Header().Get("X-Object-Kind") != "file" || answer.Body.Len() != 0 {
		t.Fatalf("head response %d %s %v", answer.Code, answer.Body, answer.Header())
	}
}
func TestObjectsRangeAndDedicatedScopes(t *testing.T) {
	b := &objectBackend{open: func(_ context.Context, a objects.Address, match string, r objects.Range) (io.ReadCloser, objects.Object, error) {
		if a.Key != "proof" || match != "v1" || r.Offset != 1 || r.Length != 2 {
			t.Fatalf("range %+v %s %+v", a, match, r)
		}
		return io.NopCloser(strings.NewReader("at")), objects.Object{Kind: "file", ETag: "v1", Size: 4}, nil
	}}
	server, token := resourceServer(t, b)
	answer := resourceRequest(server, "GET", "/api/v1/jobRuns/e-1/objects/"+key64("proof")+"?scope=run&offset=1&length=2", token, "", map[string]string{"If-Match": `"v1"`})
	if answer.Code != 200 || answer.Body.String() != "at" || answer.Header().Get("Content-Length") != "2" || answer.Header().Get("ETag") != `"v1"` || answer.Header().Get("X-Object-Kind") != "file" {
		t.Fatalf("range response %d %s %v", answer.Code, answer.Body, answer.Header())
	}
	// The dedicated-scope loop below only checks routing (openSession's
	// target/write assertions), not content, so relax the open mock.
	b.open = func(_ context.Context, a objects.Address, match string, r objects.Range) (io.ReadCloser, objects.Object, error) {
		return io.NopCloser(strings.NewReader("data")), objects.Object{ETag: "v1", Size: 4, Kind: "file"}, nil
	}
	for _, tc := range []struct {
		method, path string
		scope        objects.Scope
		input        string
		write        bool
	}{
		{"GET", "input", objects.Input, "", false},
		{"GET", "input/event-1/" + key64("proof"), objects.Input, "event-1", false},
		{"PUT", "output/content?key=proof", objects.Output, "", true},
	} {
		b.openSession = func(job *access.Job, target api.ObjectTarget, write bool) error {
			if job == nil || job.Execution != "e-1" || target.Scope != tc.scope || !target.Dedicated || write != tc.write || target.InputID != tc.input {
				t.Fatalf("dedicated access: %+v %+v %v", job, target, write)
			}
			return nil
		}
		answer := resourceRequest(server, tc.method, "/api/v1/jobRuns/e-1/"+tc.path, token, "", nil)
		if answer.Code != 200 {
			t.Fatalf("dedicated %s: %d %s", tc.path, answer.Code, answer.Body)
		}
		if tc.path == "input" {
			var manifest api.InputManifest
			if err := json.Unmarshal(answer.Body.Bytes(), &manifest); err != nil || manifest.Latest != "event-1" || manifest.Events[0].Files[0].Key != "proof" {
				t.Fatal("lost input manifest", answer.Body)
			}
		}
	}
}
func TestObjectsAuthenticationBoundaries(t *testing.T) {
	calls := 0
	b := &objectBackend{openSession: func(*access.Job, api.ObjectTarget, bool) error { calls++; return nil }}
	server, token := resourceServer(t, b)
	for _, tc := range []struct{ path, token string }{{"/api/v1/jobRuns/e-1/objects?scope=run", ""}, {"/api/v1/jobRuns/other/objects?scope=run", token}, {"/api/v1/project/objects", token}} {
		if answer := resourceRequest(server, "GET", tc.path, tc.token, "", nil); answer.Code != 403 {
			t.Fatalf("unauthorized route %s: %d", tc.path, answer.Code)
		}
	}
	if calls != 0 {
		t.Fatal("unauthorized request reached backend")
	}
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleViewer}}
	operator, _ := newTestServer(t, f, func(o *api.Options) { o.Objects = b })
	if answer := resourceRequest(operator, "GET", "/api/v1/project/objects", "the-key", "", nil); answer.Code != 200 {
		t.Fatalf("viewer read %d %s", answer.Code, answer.Body)
	}
	if answer := resourceRequest(operator, "PUT", "/api/v1/project/objects/"+key64("file")+"?allowMissing=true", "the-key", "data", map[string]string{"Origin": testOrigin}); answer.Code != 403 {
		t.Fatalf("viewer write %d", answer.Code)
	}
}

func TestObjectsPrefixListing(t *testing.T) {
	backend := &objectBackend{list: func(options objects.ListOptions) (objects.Page, error) {
		if options.Prefix != "toto/" || options.Delimiter != "/" || options.Cursor != "next-page" || options.Limit != 12 {
			t.Fatalf("lost listing options: %+v", options)
		}
		return objects.Page{Prefixes: []string{"toto/child/"}, Next: "last-page"}, nil
	}}
	server, token := resourceServer(t, backend)
	answer := resourceRequest(server, "GET", "/api/v1/jobRuns/e-1/objects?scope=run&prefix=toto%2F&delimiter=%2F&cursor=next-page&limit=12", token, "", nil)
	var page objects.Page
	if answer.Code != 200 || json.Unmarshal(answer.Body.Bytes(), &page) != nil || page.Items == nil || page.Next != "last-page" || len(page.Prefixes) != 1 {
		t.Fatalf("invalid listing: %d %s", answer.Code, answer.Body)
	}
}

func TestScopedObjectRoutes(t *testing.T) {
	var lastNamespace string
	b := &objectBackend{
		list: func(objects.ListOptions) (objects.Page, error) { return objects.Page{}, nil },
		put: func(_ context.Context, a objects.Address, o objects.Object, r io.Reader, size int64, c objects.Condition) (objects.Object, error) {
			lastNamespace = a.Namespace
			io.Copy(io.Discard, r)
			return objects.Object{Key: a.Key, ETag: "v2", Kind: "file"}, nil
		},
	}
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleOperator}}
	server, _ := newTestServer(t, f, func(o *api.Options) { o.Objects = b })
	for _, tc := range []struct {
		name, listPath, keyPath string
		target                  api.ObjectTarget
	}{
		{"project", "/api/v1/project/objects", "/api/v1/project/objects/" + key64("file"), api.ObjectTarget{Scope: objects.Project}},
		{"assets", "/api/v1/assets/objects", "/api/v1/assets/objects/" + key64("file"), api.ObjectTarget{Scope: objects.Assets}},
		{"workflow", "/api/v1/workflows/w-1/objects", "/api/v1/workflows/w-1/objects/" + key64("file"), api.ObjectTarget{Scope: objects.Workflow, WorkflowID: "w-1"}},
		{"element", "/api/v1/elements/issue/42/objects", "/api/v1/elements/issue/42/objects/" + key64("file"), api.ObjectTarget{Scope: objects.Element, ElementType: "issue", ElementID: "42"}},
		{"run", "/api/v1/runs/r-1/objects", "/api/v1/runs/r-1/objects/" + key64("file"), api.ObjectTarget{Scope: objects.Run, RunID: "r-1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lastNamespace = ""
			b.openSession = func(job *access.Job, target api.ObjectTarget, _ bool) error {
				if job != nil || target != tc.target {
					t.Fatalf("scope resolution: job=%+v target=%+v want=%+v", job, target, tc.target)
				}
				return nil
			}
			if status, _ := requestJSON(t, server, http.MethodGet, tc.listPath, "", operatorHeaders()); status != 200 {
				t.Fatalf("list %s: %d", tc.name, status)
			}
			if answer := resourceRequest(server, "HEAD", tc.keyPath, "the-key", "", map[string]string{"Origin": testOrigin}); answer.Code != 200 {
				t.Fatalf("head %s: %d %s", tc.name, answer.Code, answer.Body)
			}
			if answer := resourceRequest(server, "GET", tc.keyPath, "the-key", "", map[string]string{"Origin": testOrigin}); answer.Code != 200 {
				t.Fatalf("get %s: %d %s", tc.name, answer.Code, answer.Body)
			}
			if answer := resourceRequest(server, "PUT", tc.keyPath+"?allowMissing=true", "the-key", "data", map[string]string{"Origin": testOrigin}); answer.Code != 200 {
				t.Fatalf("put %s: %d %s", tc.name, answer.Code, answer.Body)
			}
			if lastNamespace == "" {
				t.Fatal("put did not reach the backend")
			}
			b.remove = func(objects.Condition) error { return nil }
			if answer := resourceRequest(server, "DELETE", tc.keyPath, "the-key", "", map[string]string{"Origin": testOrigin, "If-Match": `"v2"`}); answer.Code != 204 {
				t.Fatalf("delete %s: %d %s", tc.name, answer.Code, answer.Body)
			}
		})
	}
}

func TestObjectTransferGroupParameters(t *testing.T) {
	b := &objectBackend{openSession: func(job *access.Job, target api.ObjectTarget, _ bool) error {
		if job == nil || target.GroupID != strings.Repeat("a", 32) || target.GroupOperation != "sync" || target.GroupRoot != "run/docs/" {
			t.Fatalf("transfer attribution: job=%+v target=%+v", job, target)
		}
		return nil
	}}
	server, token := resourceServer(t, b)
	query := "?scope=run&groupId=" + strings.Repeat("a", 32) + "&groupOperation=sync&groupRoot=run%2Fdocs%2F"
	answer := resourceRequest(server, "HEAD", "/api/v1/jobRuns/e-1/objects/"+key64("proof")+query, token, "", nil)
	if answer.Code != 200 {
		t.Fatalf("group request: %d %s", answer.Code, answer.Body)
	}
}

func (b *objectBackend) GetByID(_ context.Context, id string) (objects.Object, error) {
	if b.getByID != nil {
		return b.getByID(id)
	}
	return objects.Object{}, objects.ErrNotFound
}
func (b *objectBackend) Revision(_ context.Context, id string, revision int64) (objects.Object, error) {
	if b.revision != nil {
		return b.revision(id, revision)
	}
	return objects.Object{}, objects.ErrNotFound
}
func (b *objectBackend) OpenRevision(_ context.Context, id string, revision int64, match string, part objects.Range) (io.ReadCloser, objects.Object, error) {
	if b.openRevision != nil {
		return b.openRevision(id, revision, match, part)
	}
	return nil, objects.Object{}, objects.ErrNotFound
}
func (b *objectBackend) SearchAcrossScopes(_ context.Context, q objects.SearchQuery) (objects.SearchPage, error) {
	if b.search != nil {
		return b.search(q)
	}
	return objects.SearchPage{Items: []objects.Object{}}, nil
}
func (b *objectBackend) ObjectActivity(context.Context, objects.ActivityFilter) (objects.ActivityPage, error) {
	return objects.ActivityPage{Items: []objects.Operation{}}, nil
}
func (b *objectBackend) ActivityVersion(context.Context, string, string, int64) (objects.Object, error) {
	return objects.Object{}, objects.ErrNotFound
}
func (b *objectBackend) OpenActivityVersion(context.Context, string, string, int64, string, objects.Range) (io.ReadCloser, objects.Object, error) {
	return nil, objects.Object{}, objects.ErrNotFound
}
