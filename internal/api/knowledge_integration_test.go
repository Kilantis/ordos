//go:build integration

package api_test

import (
	"context"
	"io/fs"
	"net/http/httptest"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/configuration"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/knowledge"
	knowledgestore "code.kilantis.com/ordos/internal/knowledge/store"
	"code.kilantis.com/ordos/internal/memories"
	memorystore "code.kilantis.com/ordos/internal/memories/store"
	"code.kilantis.com/ordos/internal/workflow"
)

// corpusBackend serves both stored-text resources from their own stores, the
// way the server does: a knowledge entry carries a source, a memory does not, and an
// operator may write a memory but never publishes a knowledge entry.
type corpusBackend struct {
	knowledge *knowledgestore.Store
	memories  *memorystore.Store
	limits    configuration.TextLimits
	writeOnly bool
}

func (b *corpusBackend) OpenKnowledge(_ context.Context, caller access.Caller, job *access.Job) (api.KnowledgeSession, error) {
	authority := knowledge.Access{Actor: "operator", Languages: corpus.DefaultLanguages()}
	if job == nil {
		has := caller.Holds
		authority.Operator = &knowledge.OperatorRights{
			List: has(access.ProjectKnowledgeList) || has(access.IndexesKnowledgeGet),
			Read: has(access.KnowledgeGet) || has(access.KnowledgeRevisionsGet) || has(access.ProjectKnowledgeGet) || has(access.ProjectKnowledgeIndexGet) || has(access.ProjectKnowledgePassagesGet) ||
				has(access.ProjectKnowledgeRevisionsGet) || has(access.KnowledgeLookup) || has(access.KnowledgeSearch) ||
				has(access.RunsActivityList) || has(access.RunsActivityKnowledgeGet),
			Delete:  has(access.ProjectKnowledgeDelete),
			Exclude: has(access.ProjectKnowledgeExclude) || has(access.ProjectKnowledgeInclude),
			Audit:   has(access.AuditsKnowledgeGet),
			Reindex: has(access.KnowledgeReindex),
		}
	} else {
		authority.Actor, authority.Job, authority.RunID = job.Execution, job.Execution, "own-run"
		authority.Element = corpus.Scope{Kind: corpus.ElementScope, Type: "intent", ID: "own"}
		authority.Write = corpus.Filter{{Scope: corpus.Scope{Kind: corpus.ProjectScope}}}
		if !b.writeOnly {
			authority.Read = authority.Write
		}
	}
	store, err := b.knowledge.ForRequest(b.limits.StorageLimits(), nil)
	if err != nil {
		return api.KnowledgeSession{}, err
	}
	store = store.WithActor(authority.RunID, authority.Job)
	return api.KnowledgeSession{Service: knowledge.NewService(store, authority, nil), Limits: b.limits}, nil
}

func (b *corpusBackend) OpenMemories(_ context.Context, caller access.Caller, job *access.Job) (api.MemorySession, error) {
	authority := memories.Access{Actor: "operator", Languages: corpus.DefaultLanguages()}
	if job == nil {
		has := caller.Holds
		authority.Operator = &memories.OperatorRights{
			List: has(access.ProjectMemoriesList) || has(access.IndexesMemoriesGet),
			Read: has(access.MemoriesGet) || has(access.MemoriesRevisionsGet) || has(access.ProjectMemoriesGet) || has(access.ProjectMemoriesIndexGet) || has(access.ProjectMemoriesPassagesGet) ||
				has(access.ProjectMemoriesRevisionsGet) || has(access.MemoriesLookup) || has(access.MemoriesSearch) ||
				has(access.RunsActivityList) || has(access.RunsActivityMemoriesGet),
			Write:   has(access.ProjectMemoriesUpdate),
			Delete:  has(access.ProjectMemoriesDelete),
			Exclude: has(access.ProjectMemoriesExclude) || has(access.ProjectMemoriesInclude),
			Audit:   has(access.AuditsMemoriesGet),
			Reindex: has(access.MemoriesReindex),
		}
	} else {
		authority.Actor, authority.Job, authority.RunID = job.Execution, job.Execution, "own-run"
		authority.Element = corpus.Scope{Kind: corpus.ElementScope, Type: "intent", ID: "own"}
		authority.Write = corpus.Filter{{Scope: authority.Element}}
		if !b.writeOnly {
			authority.Read = authority.Write
		}
	}
	store, err := b.memories.ForRequest(b.limits.StorageLimits(), nil)
	if err != nil {
		return api.MemorySession{}, err
	}
	store = store.WithActor(authority.RunID, authority.Job)
	return api.MemorySession{Service: memories.NewService(store, authority, nil), Limits: b.limits}, nil
}

func (b *corpusBackend) CheckKnowledgeRun(context.Context, string) error { return nil }

func (b *corpusBackend) ForgetRunActivity(ctx context.Context, runID string) error {
	if err := b.knowledge.ForgetReads(ctx, runID); err != nil {
		return err
	}
	if err := b.knowledge.ForgetActivity(ctx, runID); err != nil {
		return err
	}
	if err := b.memories.ForgetReads(ctx, runID); err != nil {
		return err
	}
	return b.memories.ForgetActivity(ctx, runID)
}

func knowledgeAPI(t *testing.T, configure ...func(*api.Options)) (*api.Server, *access.Signer, *corpusBackend) {
	t.Helper()
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	for _, schema := range []struct {
		prefix string
		files  func(string) (string, fs.FS, error)
	}{{"test_knowledge_", knowledgestore.Schema}, {"test_memories_", memorystore.Schema}} {
		name, files, err := schema.files(schema.prefix)
		if err != nil {
			t.Fatal(err)
		}
		if err = database.Migrate(t.Context(), name, files); err != nil {
			t.Fatal(err)
		}
	}
	knowledgeTables, err := knowledgestore.New(database, "test_knowledge_", corpus.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	memoryTables, err := memorystore.New(database, "test_memories_", corpus.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	backend := &corpusBackend{knowledge: knowledgeTables, memories: memoryTables, limits: configuration.DefaultTextLimits()}
	options := append([]func(*api.Options){func(o *api.Options) { o.Corpus = backend }}, configure...)
	project := &testProject{
		authenticated: true, roles: []access.Role{access.RoleOperator},
		// The run the worker fixture attributes its writes to, so run-scoped
		// history routes can check it exists.
		runs: map[string]workflow.Run{"own-run": {ID: "own-run"}},
	}
	server, signer := newTestServer(t, project, options...)
	return server, signer, backend
}

// knowledgeServerFor serves the same stores to a caller whose resolved
// permissions are exactly those given, the way a custom role resolves them.
func knowledgeServerFor(t *testing.T, backend *corpusBackend, permissions ...access.Permission) *api.Server {
	t.Helper()
	project := &testProject{authenticated: true, permissions: permissions}
	server, _ := newTestServer(t, project, func(o *api.Options) { o.Corpus = backend })
	return server
}

func TestKnowledgeHTTPRevisionsAndPages(t *testing.T) {
	server, _, _ := knowledgeAPI(t)
	headers := map[string]string{"Authorization": "Bearer the-key"}
	base := "/api/v1/project/memories/" + key64("notes")
	status, created := requestJSON(t, server, "PUT", base+"?allowMissing=true", `{"mediaType":"text/plain","content":"ab🌍éfin"}`, headers)
	if status != 200 {
		t.Fatalf("create %d: %+v", status, created)
	}
	etag := created["etag"].(string)
	status, page := requestJSON(t, server, "GET", base+"?limit=4", "", headers)
	if status != 200 {
		t.Fatalf("get %d: %+v", status, page)
	}
	content, _ := page["content"].(map[string]any)
	if content["content"] != "ab" || content["nextOffset"] != float64(2) {
		t.Fatalf("content page: %+v", page)
	}
	status, page = requestJSON(t, server, "GET", base+"/passages/2.6?revision=1", "", headers)
	if status != 200 || page["content"] != "🌍" || page["offset"] != float64(2) {
		t.Fatalf("passage %d: %+v", status, page)
	}
	status, page = requestJSON(t, server, "GET", base+"/passages/2.5?revision=1", "", headers)
	if status != 400 {
		t.Fatalf("partial UTF-8 passage %d: %+v", status, page)
	}
	status, failure := requestJSON(t, server, "PUT", base, `{"mediaType":"text/plain","content":"new"}`, headers)
	if status != 428 || failure["errorCode"] != "PRECONDITION_REQUIRED" {
		t.Fatalf("missing precondition %d: %+v", status, failure)
	}
	headers["If-Match"] = etag
	status, replaced := requestJSON(t, server, "PUT", base, `{"mediaType":"text/plain","content":"new"}`, headers)
	if status != 200 || replaced["revision"] != float64(2) {
		t.Fatalf("replace %d: %+v", status, replaced)
	}
	status, failure = requestJSON(t, server, "PUT", base, `{"mediaType":"text/plain","content":"stale"}`, headers)
	if status != 412 || failure["errorCode"] != "REVISION_CONFLICT" {
		t.Fatalf("stale precondition %d: %+v", status, failure)
	}
	status, failure = requestJSON(t, server, "GET", base+"?revision=1&offset=2&limit=4", "", headers)
	if status != 409 || failure["errorCode"] != "REVISION_CONFLICT" {
		t.Fatalf("stale citation %d: %+v", status, failure)
	}
	// HEAD is the cheap way to check the current revision without pulling content.
	headRequest := httptest.NewRequest("HEAD", base, nil)
	for name, value := range headers {
		headRequest.Header.Set(name, value)
	}
	headResponse := httptest.NewRecorder()
	server.ServeHTTP(headResponse, headRequest)
	if headResponse.Code != 200 || headResponse.Header().Get("X-Memory-Revision") != "2" {
		t.Fatalf("head revision %d %+v", headResponse.Code, headResponse.Header())
	}
	status, listed := requestJSON(t, server, "GET", "/api/v1/project/memories", "", headers)
	if status != 200 || len(listed["items"].([]any)) != 1 {
		t.Fatalf("list %d: %+v", status, listed)
	}
	status, results := requestJSON(t, server, "POST", "/api/v1/memories:search", `{"query":"new","mode":"text"}`, headers)
	if status != 200 || len(results["results"].([]any)) != 1 {
		t.Fatalf("search %d: %+v", status, results)
	}
}

func TestKnowledgeWorkerScopeAndWriteOnly(t *testing.T) {
	server, signer, backend := knowledgeAPI(t)
	backend.writeOnly = true
	token, err := signer.Issue(access.Job{Execution: "attempt"}, testTime)
	if err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"Authorization": "Bearer " + token}
	key := key64("notes")
	base := "/api/v1/jobRuns/attempt/memories/" + key
	status, created := requestJSON(t, server, "PUT", base+"?scope=element&allowMissing=true", `{"title":"private","mediaType":"text/plain","content":"private"}`, headers)
	if status != 200 {
		t.Fatalf("worker create %d: %+v", status, created)
	}
	id := created["id"].(string)
	status, index := requestJSON(t, server, "GET", base+"/index?scope=element", "", headers)
	if status != 200 || index["state"] != "pending" || index["error"] != nil || index["attempts"] != nil {
		t.Fatalf("write-only indexing state %d: %+v", status, index)
	}
	status, stat := requestJSON(t, server, "POST", "/api/v1/jobRuns/attempt/memories:lookup", `{"id":"`+id+`"}`, headers)
	if status != 200 || stat["etag"] == nil || stat["title"] != nil {
		t.Fatalf("stat %d: %+v", status, stat)
	}
	status, _ = requestJSON(t, server, "GET", base+"?scope=element", "", headers)
	if status != 403 {
		t.Fatalf("write-only read: %d", status)
	}
	// Read access is checked before lookup: an absent key does not reveal itself.
	status, _ = requestJSON(t, server, "GET", strings.Replace(base, key, key64("absent"), 1)+"?scope=element", "", headers)
	if status != 403 {
		t.Fatalf("write-only read of an absent key: %d", status)
	}
	status, _ = requestJSON(t, server, "GET", "/api/v1/jobRuns/other/memories/"+key+"?scope=element", "", headers)
	if status != 403 {
		t.Fatalf("other attempt: %d", status)
	}
}

func TestKnowledgeRequestSizeLimit(t *testing.T) {
	server, _, backend := knowledgeAPI(t)
	backend.limits.RequestKiB = 1
	base := "/api/v1/project/memories/" + key64("notes") + "?allowMissing=true"
	for _, chunked := range []bool{false, true} {
		req := httptest.NewRequest("PUT", base, strings.NewReader(`{"mediaType":"text/plain","content":"`+strings.Repeat("x", 1024)+`"}`))
		req.Header.Set("Authorization", "Bearer the-key")
		req.Header.Set("Content-Type", "application/json")
		if chunked {
			req.ContentLength = -1
			req.TransferEncoding = []string{"chunked"}
		}
		response := httptest.NewRecorder()
		server.ServeHTTP(response, req)
		if response.Code != 413 {
			t.Fatalf("chunked=%v: %d %s", chunked, response.Code, response.Body)
		}
	}
}

func TestKnowledgeSearchResponseByteLimit(t *testing.T) {
	server, _, backend := knowledgeAPI(t)
	publication := knowledge.Publication{Metadata: knowledge.Metadata{
		MediaType: "text/plain", Language: "en", Source: knowledge.Source{Name: "source", ID: "notes", URL: "https://source.example/"},
	}, Text: "network"}
	doc, err := backend.knowledge.Create(t.Context(), knowledge.Identity{Scope: corpus.Scope{Kind: corpus.ProjectScope}, Key: "notes"}, publication, "operator")
	if err != nil {
		t.Fatal(err)
	}
	search := func(want int) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/v1/knowledge:search", strings.NewReader(`{"query":"network","mode":"text"}`))
		req.Header.Set("Authorization", "Bearer the-key")
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		server.ServeHTTP(response, req)
		if response.Code != want {
			t.Fatalf("search: %d %s", response.Code, response.Body)
		}
		return response
	}
	initial := search(200)
	// Make the single result exactly one byte larger than the new 1 KiB budget.
	publication.Source.URL += strings.Repeat("a", 1025-initial.Body.Len())
	if _, err := backend.knowledge.Replace(t.Context(), doc.ID, doc.Revision, publication, "operator"); err != nil {
		t.Fatal(err)
	}
	if unbounded := search(200); unbounded.Body.Len() != 1025 {
		t.Fatalf("boundary fixture: %d bytes", unbounded.Body.Len())
	}
	backend.limits.SearchResponseKiB = 1
	bounded := search(400)
	if bounded.Body.Len() > 1024 || !strings.Contains(bounded.Body.String(), "searchResponseKiB") {
		t.Fatalf("response exceeded its budget: %d %s", bounded.Body.Len(), bounded.Body)
	}
}

func TestKnowledgeIndexRequests(t *testing.T) {
	server, _, _ := knowledgeAPI(t)
	headers := map[string]string{"Authorization": "Bearer the-key"}
	base := "/api/v1/project/memories/" + key64("indexed")
	status, created := requestJSON(t, server, "PUT", base+"?allowMissing=true", `{"mediaType":"text/plain","content":"content"}`, headers)
	if status != 200 {
		t.Fatalf("create %d: %+v", status, created)
	}
	body := `{"id":"` + created["id"].(string) + `"}`
	status, result := requestJSON(t, server, "POST", "/api/v1/memories:reindex", body, headers)
	if status != 428 {
		t.Fatalf("missing reindex precondition %d: %+v", status, result)
	}
	headers["If-Match"] = created["etag"].(string)
	status, result = requestJSON(t, server, "POST", "/api/v1/memories:reindex", body, headers)
	if status != 202 {
		t.Fatalf("reindex %d: %+v", status, result)
	}
	request := result["request"].(string)
	status, result = requestJSON(t, server, "POST", "/api/v1/memories:reindex", body, headers)
	if status != 202 || result["request"] != request {
		t.Fatalf("duplicate reindex %d: %+v", status, result)
	}
	status, result = requestJSON(t, server, "GET", "/api/v1/indexes/memories?request="+request, "", headers)
	if status != 200 || result["request"].(map[string]any)["state"] != "pending" || result["engine"].(map[string]any)["available"] != false {
		t.Fatalf("status %d: %+v", status, result)
	}
}

// TestWorkerRepublishAfterDeletionOrWithdrawal covers republishing the same
// identity after each way it can stop being active. A deletion, the
// operator's or the worker's own withdrawal alike, does not block
// republication. An operator's exclusion is different: a worker's
// delete-as-withdrawal against an excluded knowledge entry is a metadata-wiping
// no-op that leaves it excluded, and republishing keeps it excluded rather
// than silently reactivating it — a worker cannot override that decision.
func TestWorkerRepublishAfterDeletionOrWithdrawal(t *testing.T) {
	for _, mode := range []string{"withdraw", "exclude", "delete"} {
		t.Run(mode, func(t *testing.T) {
			server, signer, _ := knowledgeAPI(t)
			token, err := signer.Issue(access.Job{Execution: "attempt"}, testTime)
			if err != nil {
				t.Fatal(err)
			}
			worker := map[string]string{"Authorization": "Bearer " + token}
			operator := map[string]string{"Authorization": "Bearer the-key"}
			key := key64("summary")
			workerBase := "/api/v1/jobRuns/attempt/knowledge/" + key
			operatorBase := "/api/v1/project/knowledge/" + key
			body := `{"source":{"name":"ordos-board","id":"topic-1"},"mediaType":"text/plain","content":"Summary"}`
			status, created := requestJSON(t, server, "PUT", workerBase+"?scope=project&allowMissing=true", body, worker)
			if status != 200 {
				t.Fatalf("create: %d %+v", status, created)
			}
			etag := created["etag"].(string)
			if mode != "withdraw" {
				operator["If-Match"] = etag
				method, action := "POST", ":exclude"
				if mode == "delete" {
					method, action = "DELETE", ""
				}
				var changed map[string]any
				status, changed = requestJSON(t, server, method, operatorBase+action, "", operator)
				if status != 200 {
					t.Fatalf("operator: %d %+v", status, changed)
				}
				etag = changed["etag"].(string)
			}
			worker["If-Match"] = etag
			status, removed := requestJSON(t, server, "DELETE", workerBase+"?scope=project", "", worker)
			if status != 200 {
				t.Fatalf("withdraw: %d %+v", status, removed)
			}
			status, page := requestJSON(t, server, "GET", operatorBase, "", operator)
			content, _ := page["content"].(map[string]any)
			if mode == "exclude" {
				if status != 200 || content["content"] != "" {
					t.Fatalf("excluded content: %d %+v", status, page)
				}
			} else if status != 200 || content["content"] != "" {
				t.Fatalf("withdrawn content: %d %+v", status, page)
			}
			// A retry is a no-op and must not lift operator decisions.
			worker["If-Match"] = removed["etag"].(string)
			status, retry := requestJSON(t, server, "DELETE", workerBase+"?scope=project", "", worker)
			if status != 200 || retry["etag"] != removed["etag"] {
				t.Fatalf("retry: %d %+v", status, retry)
			}
			worker["If-Match"] = retry["etag"].(string)
			status, replaced := requestJSON(t, server, "PUT", workerBase+"?scope=project", `{"source":{"name":"ordos-board","id":"topic-1"},"mediaType":"text/plain","content":"New summary"}`, worker)
			want := "active"
			if mode == "exclude" {
				want = "excluded"
			}
			if status != 200 || replaced["state"] != want {
				t.Fatalf("republish: %d %+v, want %s", status, replaced, want)
			}
		})
	}
}

func TestWorkerOtherResourceFamilyWithWriteOnlyAccess(t *testing.T) {
	server, signer, backend := knowledgeAPI(t)
	backend.writeOnly = true
	token, err := signer.Issue(access.Job{Execution: "attempt"}, testTime)
	if err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"Authorization": "Bearer " + token}
	key := key64("notes")
	memoryBase := "/api/v1/jobRuns/attempt/memories/" + key
	knowledgeBase := "/api/v1/jobRuns/attempt/knowledge/" + key
	status, created := requestJSON(t, server, "PUT", memoryBase+"?scope=element&allowMissing=true", `{"mediaType":"text/plain","content":"initial"}`, headers)
	if status != 200 {
		t.Fatalf("create: %d %+v", status, created)
	}
	etag := created["etag"].(string)
	status, _ = requestJSON(t, server, "GET", memoryBase+"?scope=element", "", headers)
	if status != 403 {
		t.Fatalf("write-only read: %d", status)
	}
	headers["If-Match"] = etag
	replacement := `{"mediaType":"text/plain","content":"updated"}`
	for _, method := range []string{"PUT", "DELETE"} {
		payload := ""
		if method == "PUT" {
			// A knowledge entry names the source it copies; the refusal below is the
			// missing grant, not the missing field.
			payload = `{"source":{"name":"ordos-board","id":"topic-1"},"mediaType":"text/plain","content":"updated"}`
		}
		status, result := requestJSON(t, server, method, knowledgeBase+"?scope=element", payload, headers)
		if status != 404 {
			t.Fatalf("opposite resource family %s: %d %+v", method, status, result)
		}
	}
	status, updated := requestJSON(t, server, "PUT", memoryBase+"?scope=element", replacement, headers)
	if status != 200 {
		t.Fatalf("write-only replacement: %d %+v", status, updated)
	}
}

func TestKnowledgeListCursorBindsOrdering(t *testing.T) {
	server, _, backend := knowledgeAPI(t)
	headers := map[string]string{"Authorization": "Bearer the-key"}
	for _, title := range []string{"Bravo", "Alpha", "Charlie"} {
		_, err := backend.memories.Create(t.Context(), memories.Identity{Scope: corpus.Scope{Kind: corpus.ProjectScope}, Key: strings.ToLower(title)}, memories.Publication{Metadata: memories.Metadata{Title: title, MediaType: "text/plain", Language: "en"}, Text: "body"}, "operator")
		if err != nil {
			t.Fatal(err)
		}
	}
	path := "/api/v1/project/memories?sort=title&order=asc&limit=1"
	status, first := requestJSON(t, server, "GET", path, "", headers)
	if status != 200 {
		t.Fatalf("list %d: %+v", status, first)
	}
	items := first["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["title"] != "Alpha" {
		t.Fatalf("first page: %+v", first)
	}
	cursor := first["next"].(string)
	status, second := requestJSON(t, server, "GET", path+"&cursor="+cursor, "", headers)
	if status != 200 || second["items"].([]any)[0].(map[string]any)["title"] != "Bravo" {
		t.Fatalf("second page %d: %+v", status, second)
	}
	for _, altered := range []string{strings.Replace(path, "order=asc", "order=desc", 1), strings.Replace(path, "sort=title", "sort=updated", 1)} {
		status, body := requestJSON(t, server, "GET", altered+"&cursor="+cursor, "", headers)
		if status != 400 {
			t.Fatalf("foreign cursor accepted %d: %+v", status, body)
		}
	}
	for _, invalid := range []string{"sort=invalid", "sort=title&order=invalid", "order=desc"} {
		status, body := requestJSON(t, server, "GET", "/api/v1/project/memories?"+invalid, "", headers)
		if status != 400 && status != 422 {
			t.Fatalf("invalid order accepted %d: %+v", status, body)
		}
	}
}

// TestRunActivityReportsWorkerCorpusReadsAndWrites covers what the knowledge entry and
// memory stores record for a job, read back through runs.activity.
func TestRunActivityReportsWorkerCorpusReadsAndWrites(t *testing.T) {
	server, signer, _ := knowledgeAPI(t)
	token, err := signer.Issue(access.Job{Execution: "attempt"}, testTime)
	if err != nil {
		t.Fatal(err)
	}
	worker := map[string]string{"Authorization": "Bearer " + token}
	operator := map[string]string{"Authorization": "Bearer the-key"}
	key := key64("plan")
	base := "/api/v1/jobRuns/attempt/memories/" + key
	status, created := requestJSON(t, server, "PUT", base+"?scope=element&allowMissing=true", `{"title":"Plan","mediaType":"text/plain","content":"unique content"}`, worker)
	if status != 200 {
		t.Fatalf("create: %d %+v", status, created)
	}
	// The list records one read-direction row; the merged GET records two,
	// one for the metadata and one for the content page.
	for _, path := range []string{"/api/v1/jobRuns/attempt/memories?scope=element", base + "?scope=element"} {
		if status, response := requestJSON(t, server, "GET", path, "", worker); status != 200 {
			t.Fatalf("read: %d %+v", status, response)
		}
	}
	if status, response := requestJSON(t, server, "POST", "/api/v1/jobRuns/attempt/memories:search", `{"query":"unique","mode":"text"}`, worker); status != 200 {
		t.Fatalf("search: %d %+v", status, response)
	}
	endpoint := "/api/v1/runs/own-run/activity"
	status, page := requestJSON(t, server, "GET", endpoint+"?direction=read&resource=memories&jobRunId=attempt", "", operator)
	if status != 200 || len(page["items"].([]any)) != 4 {
		t.Fatalf("read references: %d %+v", status, page)
	}
	status, page = requestJSON(t, server, "GET", endpoint+"?direction=write&q=plan&resource=memories", "", operator)
	if status != 200 || len(page["items"].([]any)) != 1 {
		t.Fatalf("write references: %d %+v", status, page)
	}
	status, page = requestJSON(t, server, "GET", endpoint+"?resource=knowledge", "", operator)
	if status != 200 || len(page["items"].([]any)) != 0 {
		t.Fatalf("resource filter: %d %+v", status, page)
	}
	status, page = requestJSON(t, server, "GET", endpoint+"?limit=1&resource=memories", "", operator)
	if status != 200 || page["next"] == nil {
		t.Fatalf("pagination: %d %+v", status, page)
	}
	cursor := page["next"].(string)
	status, page = requestJSON(t, server, "GET", endpoint+"?limit=2&resource=memories&cursor="+cursor, "", operator)
	if status != 200 || len(page["items"].([]any)) != 2 {
		t.Fatalf("page size change: %d %+v", status, page)
	}
	status, page = requestJSON(t, server, "GET", endpoint+"?limit=1&direction=write&resource=memories&cursor="+cursor, "", operator)
	if status != 400 {
		t.Fatalf("cursor filter binding: %d %+v", status, page)
	}
}

// TestMemoryMetadataPatchOnItsOwnPath covers PATCH on the resource's own URI:
// the body is the metadata envelope with no content field, so the stored text
// survives the write, and the same update permission that admits PUT admits
// it.
func TestMemoryMetadataPatchOnItsOwnPath(t *testing.T) {
	server, _, backend := knowledgeAPI(t)
	headers := map[string]string{"Authorization": "Bearer the-key"}
	base := "/api/v1/project/memories/" + key64("notes")
	status, created := requestJSON(t, server, "PUT", base+"?allowMissing=true",
		`{"mediaType":"text/plain","title":"first","content":"kept text"}`, headers)
	if status != 200 {
		t.Fatalf("create %d: %+v", status, created)
	}
	headers["If-Match"] = created["etag"].(string)
	status, patched := requestJSON(t, server, "PATCH", base, `{"mediaType":"text/markdown","title":"second"}`, headers)
	if status != 200 || patched["revision"] != float64(2) {
		t.Fatalf("patch %d: %+v", status, patched)
	}
	status, read := requestJSON(t, server, "GET", base, "", headers)
	if status != 200 || read["title"] != "second" || read["mediaType"] != "text/markdown" {
		t.Fatalf("metadata after patch %d: %+v", status, read)
	}
	if content, _ := read["content"].(map[string]any); content["content"] != "kept text" {
		t.Fatalf("content after patch: %+v", read["content"])
	}
	// The single update permission admits the metadata write; a caller that
	// may only read the memory is refused before the handler runs.
	writer := knowledgeServerFor(t, backend, access.ProjectMemoriesGet, access.ProjectMemoriesUpdate)
	headers["If-Match"] = patched["etag"].(string)
	status, again := requestJSON(t, writer, "PATCH", base, `{"mediaType":"text/plain","title":"third"}`, headers)
	if status != 200 || again["revision"] != float64(3) {
		t.Fatalf("patch holding only the update permission %d: %+v", status, again)
	}
	reader := knowledgeServerFor(t, backend, access.ProjectMemoriesGet)
	headers["If-Match"] = again["etag"].(string)
	status, refused := requestJSON(t, reader, "PATCH", base, `{"mediaType":"text/plain","title":"fourth"}`, headers)
	if status != 403 {
		t.Fatalf("patch without the update permission %d: %+v", status, refused)
	}
}
