//go:build integration

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/corpus"
	corpusstore "code.kilantis.com/ordos/internal/corpus/store"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/layers"
	"code.kilantis.com/ordos/internal/objects"
	objectstore "code.kilantis.com/ordos/internal/objects/store"
	"code.kilantis.com/ordos/internal/workflow"
)

// corpusBackend serves memory and knowledge from their store. Its one job
// works for the element ticket/one with the given access.
type corpusBackend struct {
	entries *corpusstore.Store
	calls   *activity.Store
	granted objects.Access
}

func (b *corpusBackend) Entries(caller access.Caller) *corpusstore.Store {
	return b.entries.For(caller.ID, activity.Caller{}, nil)
}

func (b *corpusBackend) JobEntries(_ context.Context, job access.Job) (*corpusstore.Store, corpus.JobContext, error) {
	caller := activity.Caller{RunID: "own-run", JobRunID: job.Execution, API: activity.Context}
	return b.entries.For(job.Execution, caller, nil), corpus.JobContext{RunID: "own-run", Element: "ticket/one", Access: b.granted}, nil
}

func (b *corpusBackend) MaxEntryBytes(corpus.Collection) int { return maxTestEntry }

const maxTestEntry = 1 << 10

// corpusAPI is a server with memory, knowledge and files, seen by an operator
// and by one job.
type corpusAPI struct {
	*testing.T
	*corpusBackend
	files   *fileBackend
	layers  *layers.Store
	project *testProject
	server  *api.Server
	job     string
}

func newCorpusAPI(t *testing.T, configure ...func(*api.Options)) *corpusAPI {
	t.Helper()
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	for _, schema := range []func() (string, fs.FS, error){activity.Schema, corpusstore.Schema, objectstore.Schema} {
		name, files, err := schema()
		if err != nil {
			t.Fatal(err)
		}
		if err := database.Migrate(t.Context(), name, files); err != nil {
			t.Fatal(err)
		}
	}
	calls := activity.New(database)
	elementState := func(string) string { return "'open'=?" }
	backend := &corpusBackend{calls: calls, entries: corpusstore.New(corpusstore.Options{
		Database: database, Activity: calls,
		Limits: func() corpusstore.Limits {
			return corpusstore.Limits{Language: "en", EntryBytes: map[corpus.Collection]int{corpus.Memory: maxTestEntry, corpus.Knowledge: maxTestEntry}}
		},
		ElementState: elementState,
	})}
	project := &testProject{authenticated: true, callerID: "alice", roles: []access.Role{access.RoleOperator}, runs: map[string]workflow.Run{"own-run": {ID: "own-run"}}}
	files := newFileBackend(t, database, calls, backend)
	changed := layers.New(database, elementState)
	server, signer := newTestServer(t, project, append([]func(*api.Options){func(o *api.Options) {
		o.Corpus, o.Files, o.Activity = backend, files, calls
		o.Layers = changed
	}}, configure...)...)
	token, err := signer.Issue(access.Job{Execution: "attempt"}, testTime)
	if err != nil {
		t.Fatal(err)
	}
	return &corpusAPI{T: t, corpusBackend: backend, files: files, layers: changed, project: project, server: server, job: token}
}

type answer struct {
	status int
	etag   string
	header http.Header
	body   map[string]any
	// content is the body of an answer that is not JSON.
	content string
}

// call sends a request: below the job's routes with the job's token when path
// starts with "job/", otherwise as the operator. Headers are "Name: value".
func (f *corpusAPI) call(method, path, body string, headers ...string) answer {
	f.Helper()
	token := "the-key"
	if rest, ok := strings.CutPrefix(path, "job/"); ok {
		path, token = "jobRuns/attempt/"+rest, f.job
	}
	request := httptest.NewRequest(method, "/api/v1/"+path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	for _, header := range headers {
		name, value, _ := strings.Cut(header, ": ")
		request.Header.Set(name, value)
	}
	recorder := httptest.NewRecorder()
	f.server.ServeHTTP(recorder, request)
	result := answer{status: recorder.Code, etag: recorder.Header().Get("ETag"), header: recorder.Header(), body: map[string]any{}}
	if recorder.Header().Get("Content-Type") == "application/octet-stream" {
		result.content = recorder.Body.String()
	} else if recorder.Body.Len() > 0 {
		if err := json.Unmarshal(recorder.Body.Bytes(), &result.body); err != nil {
			f.Fatalf("%s %s answered %q: %v", method, path, recorder.Body, err)
		}
	}
	return result
}

// want sends a request and stops the test unless it answers with status.
func (f *corpusAPI) want(status int, method, path, body string, headers ...string) answer {
	f.Helper()
	got := f.call(method, path, body, headers...)
	if got.status != status {
		f.Fatalf("%s %s: %d %v, want %d", method, path, got.status, got.body, status)
	}
	return got
}

func documentBody(text string) string {
	return fmt.Sprintf(`{"summary":"About %s","content":%q}`, text, text)
}

// copyBody is a knowledge document: the copy of the page id.
func copyBody(id, text string) string {
	return fmt.Sprintf(`{"summary":"About %s","content":%q,"source":{"name":"wiki","id":%q}}`, text, text, id)
}

const (
	createOnly = "If-None-Match: *"
	anyVersion = "If-Match: *"
)

// keys returns the keys of a page or of a search, in order.
func (a answer) keys() string {
	var keys []string
	for _, item := range a.body["items"].([]any) {
		keys = append(keys, item.(map[string]any)["key"].(string))
	}
	return strings.Join(keys, " ")
}

func TestStandardEntries(t *testing.T) {
	for base, body := range map[string]func(string) string{
		"memories":                     documentBody,
		"knowledge":                    func(text string) string { return copyBody("page", text) },
		"contexts/ticket/one/memories": documentBody,
	} {
		t.Run(base, func(t *testing.T) {
			f := newCorpusAPI(t)
			path := base + "/" + key64("guides/a")

			f.want(http.StatusPreconditionRequired, "PUT", path, body("first"))
			created := f.want(http.StatusCreated, "PUT", path, body("first"), createOnly)
			if created.etag == "" || created.etag != `"`+created.body["etag"].(string)+`"` || created.body["updatedBy"] != "alice" {
				t.Fatalf("created %q: %v", created.etag, created.body)
			}
			if again := f.want(http.StatusConflict, "PUT", path, body("second"), createOnly); again.body["errorCode"] != "ALREADY_EXISTS" {
				t.Fatalf("a second creation answered %v", again.body)
			}
			replaced := f.want(http.StatusOK, "PUT", path, body("second"), "If-Match: "+created.etag)
			if stale := f.want(http.StatusPreconditionFailed, "PUT", path, body("third"), "If-Match: "+created.etag); stale.body["errorCode"] != "REVISION_CONFLICT" {
				t.Fatalf("a write over another version answered %v", stale.body)
			}
			if read := f.want(http.StatusOK, "GET", path, ""); read.body["content"] != "second" || read.etag != replaced.etag || read.body["index"] == nil {
				t.Fatalf("read %v", read.body)
			}
			if read := f.want(http.StatusOK, "GET", path+"/revisions/2", ""); read.body["content"] != "second" {
				t.Fatalf("revision 2: %v", read.body)
			}
			if list := f.want(http.StatusOK, "GET", path+"/revisions?pageSize=1", ""); len(list.body["items"].([]any)) != 1 || list.body["nextPageToken"] == "" {
				t.Fatalf("revisions: %v", list.body)
			}

			f.want(http.StatusPreconditionRequired, "POST", path+":exclude", "")
			excluded := f.want(http.StatusOK, "POST", path+":exclude", "", "If-Match: "+replaced.etag)
			if excluded.body["state"] != "excluded" {
				t.Fatalf("excluded: %v", excluded.body)
			}
			if included := f.want(http.StatusOK, "POST", path+":include", "", anyVersion); included.body["state"] != "active" {
				t.Fatalf("included: %v", included.body)
			}
			if request := f.want(http.StatusAccepted, "POST", path+":reindex", ""); request.body["request"] == "" {
				t.Fatalf("reindex: %v", request.body)
			}

			f.want(http.StatusOK, "DELETE", path, "", anyVersion)
			f.want(http.StatusNotFound, "GET", path, "")
			if list := f.want(http.StatusOK, "GET", base, ""); list.keys() != "" {
				t.Fatalf("list after the deletion: %v", list.body)
			}
			if list := f.want(http.StatusOK, "GET", base+"?state=deleted", ""); list.keys() != "guides/a" {
				t.Fatalf("deleted entries: %v", list.body)
			}
		})
	}
}

func TestStandardListPagesUnderItsFilters(t *testing.T) {
	f := newCorpusAPI(t)
	for _, key := range []string{"b", "guides/a", "guides/c", "a"} {
		f.want(http.StatusCreated, "PUT", "knowledge/"+key64(key), copyBody(key, key), createOnly)
	}
	first := f.want(http.StatusOK, "GET", "knowledge?pageSize=3", "")
	token := "&pageToken=" + first.body["nextPageToken"].(string)
	if rest := f.want(http.StatusOK, "GET", "knowledge?pageSize=50"+token, ""); first.keys()+" "+rest.keys() != "a b guides/a guides/c" || rest.body["nextPageToken"] != nil {
		t.Fatalf("pages: %q then %q", first.keys(), rest.keys())
	}
	f.want(http.StatusBadRequest, "GET", "knowledge?prefix=guides"+token, "")
	f.want(http.StatusBadRequest, "GET", "memories?pageSize=3"+token, "")
	if latest := f.want(http.StatusOK, "GET", "knowledge?orderBy=updated&prefix=guides/", ""); latest.keys() != "guides/c guides/a" {
		t.Fatalf("latest first: %q", latest.keys())
	}
}

func TestInvalidEntriesAreRefused(t *testing.T) {
	f := newCorpusAPI(t)
	for name, test := range map[string]struct {
		status     int
		path, body string
	}{
		"no summary":       {http.StatusUnprocessableEntity, "memories/" + key64("a"), `{"content":"text"}`},
		"no source":        {http.StatusBadRequest, "knowledge/" + key64("a"), documentBody("text")},
		"key":              {http.StatusBadRequest, "memories/" + key64("Not a key"), documentBody("text")},
		"too much content": {http.StatusBadRequest, "memories/" + key64("a"), documentBody(strings.Repeat("a", maxTestEntry+1))},
		"huge request":     {http.StatusRequestEntityTooLarge, "memories/" + key64("a"), documentBody(strings.Repeat("a", 4<<20))},
		"source of memory": {http.StatusBadRequest, "memories/" + key64("a"), `{"summary":"s","content":"text","source":{"name":"wiki","id":"1"}}`},
	} {
		if got := f.call("PUT", test.path, test.body, createOnly); got.status != test.status || got.body["message"] == "" {
			t.Errorf("%s: %d %v, want %d", name, got.status, got.body, test.status)
		}
	}
}

func TestEachPermissionOpensItsRoutesOnly(t *testing.T) {
	f := newCorpusAPI(t)
	for _, base := range []string{"memories", "contexts/ticket/one/memories"} {
		f.want(http.StatusCreated, "PUT", base+"/"+key64("a"), documentBody("text"), createOnly)
	}
	f.want(http.StatusCreated, "PUT", "knowledge/"+key64("a"), copyBody("a", "text"), createOnly)
	search, entry := `{"query":"text"}`, "/"+key64("a")
	routes := []struct {
		permission         access.Permission
		method, path, body string
	}{
		{access.MemoriesList, "GET", "memories", ""},
		{access.MemoriesGet, "GET", "memories" + entry, ""},
		{access.MemoriesGet, "GET", "memories" + entry + "/revisions/1", ""},
		{access.MemoriesGet, "POST", "memories:search", search},
		{access.MemoriesUpdate, "PUT", "memories" + entry, documentBody("text")},
		{access.MemoriesUpdate, "POST", "memories" + entry + ":include", ""},
		{access.KnowledgeList, "GET", "knowledge", ""},
		{access.KnowledgeGet, "GET", "knowledge" + entry, ""},
		{access.KnowledgeGet, "POST", "knowledge:search", search},
		{access.KnowledgeUpdate, "PUT", "knowledge" + entry, copyBody("a", "text")},
		{access.ContextsList, "GET", "contexts", ""},
		{access.ContextsList, "GET", "contexts/ticket/one/memories", ""},
		{access.ContextsGet, "GET", "contexts/ticket/one/memories" + entry, ""},
		{access.ContextsGet, "POST", "contexts:search", search},
		{access.ContextsUpdate, "PUT", "contexts/ticket/one/memories" + entry, documentBody("text")},
		{access.IndexGet, "GET", "searchIndex", ""},
		{access.IndexRebuild, "POST", "searchIndex:rebuild", ""},
		{access.IndexRebuild, "POST", "knowledge" + entry + ":reindex", ""},
		{access.MemoriesDelete, "DELETE", "memories" + entry, ""},
		{access.KnowledgeDelete, "DELETE", "knowledge" + entry, ""},
		{access.ContextsDelete, "DELETE", "contexts/ticket/one/memories" + entry, ""},
	}
	for _, held := range routes {
		project := &testProject{authenticated: true, permissions: []access.Permission{held.permission}}
		server, _ := newTestServer(t, project, func(o *api.Options) { o.Corpus, o.Layers = f.corpusBackend, f.layers })
		limited := &corpusAPI{T: t, corpusBackend: f.corpusBackend, server: server}
		for _, route := range routes {
			// Routes that change something run once, under their permission.
			allowed := route.permission == held.permission
			if allowed && route != held {
				continue
			}
			got := limited.call(route.method, route.path, route.body, anyVersion)
			if allowed && got.status >= 300 || !allowed && got.status != http.StatusForbidden {
				t.Errorf("with %s, %s %s: %d %v", held.permission, route.method, route.path, got.status, got.body)
			}
		}
	}
}

func TestConditionsBoundRequests(t *testing.T) {
	f := newCorpusAPI(t)
	for _, key := range []string{"docs/a", "notes"} {
		f.want(http.StatusCreated, "PUT", "memories/"+key64(key), documentBody("text"), createOnly)
		f.want(http.StatusCreated, "PUT", "knowledge/"+key64(key), copyBody(key, "text"), createOnly)
		f.want(http.StatusCreated, "PUT", "files/"+key64(key), "text", createOnly)
		for _, element := range []string{"ticket/one", "issue/one"} {
			f.want(http.StatusCreated, "PUT", "contexts/"+element+"/memories/"+key64(key), documentBody("text"), createOnly)
			f.want(http.StatusCreated, "PUT", "contexts/"+element+"/files/"+key64(key), "text", createOnly)
		}
	}
	docs, notes := key64("docs/a"), key64("notes")
	type request struct{ method, path, body string }
	for _, test := range []struct {
		name             string
		condition        access.Condition
		allowed, refused []request
	}{
		{"prefix", access.Condition{Prefix: "docs/"}, []request{
			{"GET", "memories?prefix=docs/", ""},
			{"GET", "memories/" + docs, ""},
			{"GET", "memories/" + docs + "/revisions", ""},
			{"POST", "memories:search", `{"query":"text","prefix":"docs/"}`},
			{"PUT", "knowledge/" + docs, copyBody("docs/a", "text")},
			{"GET", "knowledge/" + docs + "/files", ""},
			{"GET", "files?prefix=docs/a", ""},
			{"PUT", "files/" + docs, "text"},
			{"POST", "files/" + docs + ":rename", `{"key":"docs/b"}`},
			{"GET", "contexts?prefix=docs/", ""},
			{"GET", "contexts/ticket/one/memories?prefix=docs/", ""},
			{"GET", "contexts/issue/one/files/" + docs, ""},
			{"POST", "contexts:search", `{"query":"text","prefix":"docs/"}`},
			{"DELETE", "memories/" + docs, ""},
		}, []request{
			{"GET", "memories", ""},
			{"GET", "memories?prefix=doc", ""},
			{"GET", "memories/" + notes, ""},
			{"PUT", "memories/" + notes, documentBody("text")},
			{"DELETE", "memories/" + notes, ""},
			{"POST", "memories/" + notes + ":exclude", ""},
			{"POST", "memories:search", `{"query":"text"}`},
			{"GET", "knowledge/" + notes + "/files", ""},
			{"GET", "files", ""},
			{"GET", "files/" + notes, ""},
			{"POST", "files/" + key64("docs/b") + ":rename", `{"key":"notes-b"}`},
			{"POST", "files/" + notes + ":rename", `{"key":"docs/notes"}`},
			{"GET", "contexts/ticket/one/memories", ""},
			{"POST", "contexts:search", `{"query":"text"}`},
			{"GET", "contexts", ""},
			{"GET", "searchIndex", ""},
			{"GET", "runs", ""},
		}},
		{"both limits", access.Condition{Prefix: "docs/", ElementType: "ticket"}, []request{
			{"GET", "contexts?prefix=docs/&elementType=ticket", ""},
			{"GET", "contexts/ticket/one/files/" + docs, ""},
			{"POST", "contexts:search", `{"query":"text","prefix":"docs/","elementType":"ticket"}`},
		}, []request{
			{"GET", "contexts/ticket/one/files/" + notes, ""},
			{"GET", "contexts/issue/one/memories/" + docs, ""},
			{"GET", "contexts?elementType=ticket", ""},
			{"POST", "contexts:search", `{"query":"text","elementType":"ticket"}`},
			{"POST", "contexts:search", `{"query":"text","prefix":"docs/"}`},
		}},
		{"element type", access.Condition{ElementType: "ticket"}, []request{
			{"GET", "contexts?elementType=ticket", ""},
			{"GET", "contexts/ticket/one/memories", ""},
			{"GET", "contexts/ticket/one/files/" + notes, ""},
			{"POST", "contexts:search", `{"query":"text","elementType":"ticket"}`},
		}, []request{
			{"GET", "contexts", ""},
			{"GET", "contexts?elementType=issue", ""},
			{"GET", "contexts/issue/one/memories", ""},
			{"PUT", "contexts/issue/one/files/" + notes, "text"},
			{"POST", "contexts:search", `{"query":"text"}`},
			{"GET", "memories", ""},
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f.T, f.project.condition = t, test.condition
			for _, r := range test.allowed {
				version := anyVersion
				if strings.HasSuffix(r.path, ":rename") {
					version = "If-Match: " + f.call("GET", strings.TrimSuffix(r.path, ":rename"), "").etag
				}
				if got := f.call(r.method, r.path, r.body, version); got.status >= 300 {
					t.Errorf("%s %s: %d %v", r.method, r.path, got.status, got.body)
				}
			}
			for _, r := range test.refused {
				if got := f.call(r.method, r.path, r.body, anyVersion); got.status != http.StatusForbidden || got.body["errorCode"] != "INSUFFICIENT_PERMISSION" {
					t.Errorf("%s %s: %d %v, want a refusal", r.method, r.path, got.status, got.body)
				}
			}
		})
	}
	f.T, f.project.condition = t, access.Condition{ElementType: "ticket"}
	limited := f.want(http.StatusForbidden, "GET", "contexts", "")
	if got, want := fmt.Sprint(limited.body["details"]), "[map[limits:[map[elementType:ticket]] type:permission_limits]]"; got != want {
		t.Errorf("refusal details = %s, want %s", got, want)
	}
}

func TestJobSeesItsElementsMemory(t *testing.T) {
	f := newCorpusAPI(t)
	f.granted.Write.Memory = true
	f.want(http.StatusCreated, "PUT", "memories/"+key64("a"), documentBody("global"), createOnly)
	f.want(http.StatusCreated, "PUT", "memories/"+key64("b"), documentBody("other"), createOnly)

	read := f.want(http.StatusOK, "GET", "job/memory/"+key64("a"), "")
	if read.body["content"] != "global" {
		t.Fatalf("the job reads %v", read.body)
	}
	written := f.want(http.StatusOK, "PUT", "job/memory/"+key64("a"), documentBody("own"), "If-Match: "+read.etag)
	entry, _ := written.body["entry"].(map[string]any)
	if written.body["outcome"] != "retained" || entry["key"] != "a" || entry["element"] != nil || written.etag == read.etag {
		t.Fatalf("the job's write answered %q %v", written.etag, written.body)
	}
	f.want(http.StatusPreconditionFailed, "PUT", "job/memory/"+key64("a"), documentBody("late"), "If-Match: "+read.etag)
	if hidden := f.want(http.StatusOK, "DELETE", "job/memory/"+key64("b"), "", anyVersion); hidden.body["outcome"] != "retained" {
		t.Fatalf("the job's deletion answered %v", hidden.body)
	}

	if got := f.want(http.StatusOK, "GET", "job/memory", ""); got.keys() != "a" {
		t.Fatalf("the job lists %v", got.body)
	}
	if got := f.want(http.StatusOK, "GET", "job/memory/"+key64("a"), ""); got.body["content"] != "own" {
		t.Fatalf("the job reads %v", got.body)
	}
	if got := f.want(http.StatusOK, "GET", "memories/"+key64("a"), ""); got.body["content"] != "global" {
		t.Fatalf("global memory reads %v", got.body)
	}
	layers := f.want(http.StatusOK, "GET", "contexts?elementType=ticket", "").body["items"].([]any)
	if len(layers) != 1 {
		t.Fatalf("contexts: %v", layers)
	}
	if layer := layers[0].(map[string]any); layer["elementId"] != "one" || layer["memories"] != float64(1) || layer["hidden"] != float64(1) {
		t.Fatalf("the element's context: %v", layer)
	}
	if got := f.want(http.StatusOK, "POST", "contexts:search", `{"query":"own"}`); got.keys() != "a" {
		t.Fatalf("contexts search: %v", got.body)
	}
}

func TestJobAccessBoundsItsCalls(t *testing.T) {
	f := newCorpusAPI(t)
	f.granted = objects.Access{Read: objects.ReadAccess{Memory: new(false), Knowledge: []string{"guides/"}}, Write: objects.WriteAccess{Knowledge: []string{"guides/own"}}}
	for _, key := range []string{"guides/a", "private/a"} {
		f.want(http.StatusCreated, "PUT", "knowledge/"+key64(key), copyBody(key, "shared text"), createOnly)
	}
	f.want(http.StatusCreated, "PUT", "memories/"+key64("a"), documentBody("shared text"), createOnly)

	if got := f.want(http.StatusOK, "GET", "job/knowledge", ""); got.keys() != "guides/a" {
		t.Errorf("the job lists %q", got.keys())
	}
	if got := f.want(http.StatusOK, "POST", "job/search", `{"query":"shared"}`); got.keys() != "guides/a" {
		t.Errorf("the job finds %q", got.keys())
	}
	f.want(http.StatusCreated, "PUT", "job/knowledge/"+key64("guides/own/a"), copyBody("own", "own"), createOnly)

	f.want(http.StatusForbidden, "GET", "job/memory", "")
	f.want(http.StatusForbidden, "GET", "job/memory/"+key64("a"), "")
	f.want(http.StatusForbidden, "GET", "job/knowledge/"+key64("private/a"), "")
	f.want(http.StatusForbidden, "POST", "job/search", `{"query":"shared","in":["memory"]}`)

	for _, change := range []struct{ method, path, body string }{
		{"PUT", "job/knowledge/" + key64("guides/a"), copyBody("guides/a", "changed")},
		{"DELETE", "job/knowledge/" + key64("guides/a"), ""},
		{"PUT", "job/memory/" + key64("new"), documentBody("new")},
	} {
		if got := f.want(http.StatusOK, change.method, change.path, change.body, anyVersion); got.body["outcome"] != "unretained" || got.body["entry"] != nil || got.etag != "" {
			t.Errorf("%s %s answered %q %v", change.method, change.path, got.etag, got.body)
		}
	}
	if got := f.want(http.StatusOK, "GET", "knowledge/"+key64("guides/a"), ""); got.body["content"] != "shared text" {
		t.Errorf("a write without the grant changed knowledge: %v", got.body)
	}

	calls := f.want(http.StatusOK, "GET", "runs/own-run/activity?resource=memory", "").body["items"].([]any)
	var outcomes []string
	for _, call := range calls {
		call := call.(map[string]any)
		outcomes = append(outcomes, fmt.Sprint(call["operation"], " ", call["outcome"]))
	}
	if got, want := strings.Join(outcomes, ", "), "write unretained, search refused, read refused, list refused"; got != want {
		t.Errorf("recorded memory calls: %s; want %s", got, want)
	}
	version := calls[0].(map[string]any)["version"].(map[string]any)
	kept := f.want(http.StatusOK, "GET", fmt.Sprintf("runs/own-run/activity/entries/%s/revisions/%v", version["item"], version["revision"]), "")
	if kept.body["content"] != "new" {
		t.Errorf("the unretained write kept %v", kept.body)
	}
}

func TestUnretainedWriteDoesNotCiteUnreadContent(t *testing.T) {
	f := newCorpusAPI(t)
	f.granted.Read.Knowledge = []string{"public/"}
	path := "knowledge/" + key64("private/a")
	current := f.want(http.StatusCreated, "PUT", path, copyBody("original", "private"), createOnly)
	f.want(http.StatusOK, "PUT", "job/"+path, copyBody("other", "attempt"), anyVersion)
	f.want(http.StatusNotFound, "GET", fmt.Sprintf("runs/own-run/activity/entries/%s/revisions/1", current.body["id"]), "")
}

func TestCorpusRequestValidation(t *testing.T) {
	f := newCorpusAPI(t)
	f.want(http.StatusBadRequest, "GET", "contexts/ticket/Bad/memories", "")
	f.want(http.StatusBadRequest, "DELETE", "job/memory/"+key64("Bad"), "", anyVersion)
	f.want(http.StatusBadRequest, "POST", "job/search", `{"query":"a","in":["memory","memory"]}`)
}

func TestWriteOnlyJobCannotReadMetadataThroughDelete(t *testing.T) {
	f := newCorpusAPI(t)
	f.granted.Read.Knowledge = []string{"public/"}
	f.granted.Write.Knowledge = []string{"private/"}
	path := "knowledge/" + key64("private/a")
	f.want(http.StatusCreated, "PUT", path, copyBody("original", "private"), createOnly)
	got := f.want(http.StatusOK, "DELETE", "job/"+path, "", anyVersion)
	if got.body["entry"] != nil || got.body["outcome"] != "retained" {
		t.Fatalf("write-only delete: %v", got.body)
	}
}

func TestRepeatedEntryFilters(t *testing.T) {
	f := newCorpusAPI(t)
	path := "knowledge/" + key64("guide")
	f.want(http.StatusCreated, "PUT", path, `{"summary":"Guide","content":"Start","language":"en","source":{"name":"wiki","id":"guide"}}`, createOnly)
	for _, query := range []string{"state=excluded&state=active", "language=fr&language=en", "source=manual&source=wiki"} {
		if list := f.want(http.StatusOK, "GET", "knowledge?"+query, ""); list.keys() != "guide" {
			t.Errorf("%s returned %q", query, list.keys())
		}
	}
}
