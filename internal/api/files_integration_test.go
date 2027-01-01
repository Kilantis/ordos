//go:build integration

package api_test

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/objects"
	objectstore "code.kilantis.com/ordos/internal/objects/store"
)

// fileBackend serves all file sets from one store and uses the same job
// permissions as the corpus backend.
type fileBackend struct {
	api.Files
	store   *objectstore.Store
	corpus  *corpusBackend
	added   []api.NewOutput
	inputs  []api.Input
	outputs []api.Output
}

func newFileBackend(t *testing.T, database *db.Database, calls *activity.Store, corpus *corpusBackend) *fileBackend {
	t.Helper()
	blobs, err := blobstore.OnDisk(blobstore.Disk{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { blobs.Close() })
	return &fileBackend{store: objectstore.New(database, blobs.Files(), calls), corpus: corpus}
}

func (b *fileBackend) Open(_ context.Context, _ access.Caller, set api.FileSet, _ *activity.Group) (api.FileSession, error) {
	switch set.Kind {
	case api.SharedFiles:
		return api.FileSession{Files: b.store, Namespace: objects.Files}, nil
	case api.ContextFiles:
		return api.FileSession{Files: b.store, Namespace: objects.Layer(set.Element)}, nil
	}
	return api.FileSession{Files: b.store, Namespace: strings.Join([]string{string(set.Kind), set.Entry, set.Run, set.Item, set.Draft, strconv.FormatInt(set.Version, 10)}, "/")}, nil
}

func (b *fileBackend) OpenForJob(_ context.Context, job access.Job, set api.FileSet, group *activity.Group) (api.FileSession, error) {
	granted := b.corpus.granted
	binding := objectstore.Binding{Caller: activity.Caller{RunID: "own-run", JobRunID: job.Execution, API: activity.Context, Group: group}, Resource: activity.Resource(set.Kind)}
	session := api.FileSession{Namespace: string(set.Kind) + "/" + set.Entry + set.Item, Reads: true}
	switch set.Kind {
	case api.SharedFiles:
		binding.Over, session.Namespace = true, objects.Layer("ticket/one")
		session.Reads, session.Writes = granted.ReadsFiles(), granted.Write.Files
	case api.ScratchFiles:
		session.Reads, session.Writes = granted.ReadsScratch(), granted.Write.Scratch
	case api.InputFiles:
		session.Reads = granted.ReadsInput()
	case api.OutputFiles:
		session.Writes, session.Outcome = true, activity.Retained
	}
	session.Files = b.store.Bind(binding)
	return session, nil
}

func (b *fileBackend) OfKnowledge(ctx context.Context, key string) ([]objects.Object, error) {
	page, err := b.store.List(ctx, strings.Join([]string{string(api.KnowledgeFiles), key, "", "", "", "0"}, "/"), objects.ListOptions{Limit: 10})
	return page.Items, err
}

func (b *fileBackend) JobInputs(context.Context, access.Job) ([]api.Input, error) {
	return b.inputs, nil
}

func (b *fileBackend) RunInputs(context.Context, string) ([]api.Input, error) { return b.inputs, nil }

func (b *fileBackend) RunOutputs(context.Context, string) ([]api.Output, error) {
	return b.outputs, nil
}

func (b *fileBackend) AddOutput(_ context.Context, _ access.Job, item api.NewOutput) (activity.Outcome, error) {
	b.added = append(b.added, item)
	return activity.Retained, nil
}

func (b *fileBackend) Recorded(ctx context.Context, run string, version activity.Version) (objects.Object, error) {
	return b.store.Recorded(ctx, run, version)
}

func (b *fileBackend) OpenRecorded(ctx context.Context, run string, version activity.Version, etag string, part objects.Range) (io.ReadCloser, objects.Object, error) {
	return b.store.OpenRecorded(ctx, run, version, etag, part)
}

const bytesType = "Content-Type: application/octet-stream"

func (f *corpusAPI) send(status int, path, content string, headers ...string) answer {
	f.Helper()
	return f.want(status, "PUT", path, content, append(headers, bytesType)...)
}

// recorded returns the run's calls, oldest first, as resource, operation, key
// and outcome.
func (f *corpusAPI) recorded() []string {
	f.Helper()
	page, err := f.calls.List(f.Context(), activity.Filter{RunID: "own-run", Limit: 100})
	if err != nil {
		f.Fatal(err)
	}
	var lines []string
	for _, call := range slices.Backward(page.Calls) {
		lines = append(lines, strings.Join([]string{string(call.Resource), call.Operation, call.Key, string(call.Outcome)}, " "))
	}
	return lines
}

func TestPeopleChangeFiles(t *testing.T) {
	f := newCorpusAPI(t)
	// A key may contain what a path may not.
	path := "files/" + key64("docs/../plan ?#é.md")
	f.want(http.StatusNotFound, "GET", path, "")
	f.send(http.StatusPreconditionRequired, path, "one")
	created := f.send(http.StatusCreated, path, "one", createOnly)
	if created.body["key"] != "docs/../plan ?#é.md" || created.body["size"] != float64(3) || created.body["revision"] != float64(1) || created.etag == "" {
		t.Fatalf("created %v", created)
	}
	f.send(http.StatusPreconditionFailed, path, "two", createOnly)
	f.send(http.StatusPreconditionFailed, path, "two", `If-Match: "other"`)
	f.send(http.StatusBadRequest, path, "two", createOnly, "If-Match: "+created.etag)
	f.send(http.StatusBadRequest, path, "two", "If-Match: W/"+created.etag)
	f.send(http.StatusOK, path, "content", "If-Match: "+created.etag)

	read := f.want(http.StatusOK, "GET", path, "")
	head := f.want(http.StatusOK, "HEAD", path, "")
	for _, got := range []answer{read, head} {
		if got.header.Get("X-Object-Size") != "7" || got.header.Get("Content-Length") != "7" || got.header.Get("X-Object-Kind") != "file" || got.header.Get("X-Object-Mode") != "420" || got.etag == created.etag {
			t.Errorf("headers %v", got.header)
		}
	}
	if read.content != "content" {
		t.Errorf("read %q", read.content)
	}
	if part := f.want(http.StatusOK, "GET", path+"?offset=3&length=2", "", "If-Match: "+read.etag); part.content != "te" || part.header.Get("Content-Length") != "2" || part.header.Get("X-Object-Size") != "7" {
		t.Errorf("part %q %v", part.content, part.header)
	}
	f.want(http.StatusPreconditionFailed, "GET", path, "", "If-Match: "+created.etag)
	f.want(http.StatusBadRequest, "GET", "files/not+base64", "")

	f.want(http.StatusPreconditionRequired, "DELETE", path, "")
	f.want(http.StatusPreconditionFailed, "DELETE", path, "", "If-Match: "+created.etag)
	f.want(http.StatusNoContent, "DELETE", path, "", "If-Match: "+read.etag)
	f.want(http.StatusNotFound, "DELETE", path, "", anyVersion)
	// No run records what a person does.
	if calls := f.recorded(); calls != nil {
		t.Errorf("recorded %v", calls)
	}
}

func TestFileKinds(t *testing.T) {
	f := newCorpusAPI(t)
	link := f.send(http.StatusCreated, "files/"+key64("link")+"?kind=symlink&mode=511", "../target", createOnly)
	if link.body["kind"] != "symlink" || link.body["target"] != "../target" || link.body["mode"] != float64(511) {
		t.Errorf("link %v", link.body)
	}
	if read := f.want(http.StatusOK, "GET", "files/"+key64("link"), ""); read.content != "../target" || read.header.Get("X-Object-Kind") != "symlink" {
		t.Errorf("read %q %v", read.content, read.header)
	}
	f.send(http.StatusBadRequest, "files/"+key64("link")+"?kind=symlink", strings.Repeat("a", 4097), anyVersion)
	f.send(http.StatusUnprocessableEntity, "files/"+key64("x")+"?kind=hidden", "x", createOnly)
	f.send(http.StatusRequestEntityTooLarge, "files/"+key64("x"), strings.Repeat("a", 1<<20+1), createOnly)
	f.want(http.StatusNotFound, "GET", "files/"+key64("x"), "")
}

func TestListAloneDoesNotReadLinks(t *testing.T) {
	f := newCorpusAPI(t)
	f.send(201, "files/"+key64("link")+"?kind=symlink", "target", createOnly)
	f.project.roles = nil
	f.project.permissions = []access.Permission{access.FilesList}
	file := f.want(200, "GET", "files", "").body["items"].([]any)[0].(map[string]any)
	if file["target"] != nil {
		t.Fatalf("list exposed link content: %v", file)
	}
}

func TestFileLabels(t *testing.T) {
	f := newCorpusAPI(t, func(o *api.Options) { o.FileLabelsLimit = func() int64 { return 40 } })
	path := "files/" + key64("plan")
	created := f.send(http.StatusCreated, path, "plan", createOnly)
	labels := func(got answer) string {
		t.Helper()
		if got.etag != created.etag {
			t.Errorf("the ETag changed from %s to %s", created.etag, got.etag)
		}
		held, _ := got.body["labels"].(map[string]any)
		stage, _ := held["stage"].(string)
		team, _ := held["team"].(string)
		return strconv.Itoa(len(held)) + stage + team
	}
	if got := labels(f.want(http.StatusOK, "PUT", path+"/labels", `{"labels":{"stage":"draft","team":"core"}}`, "If-Match: "+created.etag)); got != "2draftcore" {
		t.Errorf("replaced by %s", got)
	}
	if got := labels(f.want(http.StatusOK, "PATCH", path+"/labels", `{"labels":{"stage":"final"},"remove":["team"]}`, "If-Match: "+created.etag)); got != "1final" {
		t.Errorf("changed to %s", got)
	}
	if got := labels(f.send(http.StatusOK, path, "plan", anyVersion)); got != "1final" {
		t.Errorf("a write left %s", got)
	}
	if got := labels(f.want(http.StatusOK, "GET", path+"/labels", "")); got != "1final" {
		t.Errorf("read %s", got)
	}
	f.want(http.StatusBadRequest, "PATCH", path+"/labels", `{"labels":{"a":"b"},"remove":["a"]}`, "If-Match: "+created.etag)
	f.want(http.StatusBadRequest, "PUT", path+"/labels", `{"labels":{"Stage":"draft"}}`, "If-Match: "+created.etag)
	f.want(http.StatusRequestEntityTooLarge, "PUT", path+"/labels", `{"labels":{"stage":"`+strings.Repeat("a", 40)+`"}}`, "If-Match: "+created.etag)
	f.want(http.StatusPreconditionFailed, "PATCH", path+"/labels", `{"labels":{"a":"b"}}`, `If-Match: "other"`)
	f.want(http.StatusNotFound, "PATCH", "files/"+key64("absent")+"/labels", `{"labels":{"a":"b"}}`, anyVersion)
	f.want(http.StatusOK, "PATCH", path+"/labels", `{"remove":["absent"]}`, anyVersion)
}

func TestRenameFile(t *testing.T) {
	f := newCorpusAPI(t)
	created := f.send(http.StatusCreated, "files/"+key64("a"), "a", createOnly)
	f.send(http.StatusCreated, "files/"+key64("b"), "b", createOnly)
	f.want(http.StatusPreconditionFailed, "POST", "files/"+key64("a")+":rename", `{"key":"b"}`)
	f.want(http.StatusPreconditionFailed, "POST", "files/"+key64("a")+":rename", `{"key":"b"}`, "If-Match: "+created.etag)
	f.want(http.StatusPreconditionFailed, "POST", "files/"+key64("a")+":rename", `{"key":"c"}`, `If-Match: "other"`)
	if moved := f.want(http.StatusOK, "POST", "files/"+key64("a")+":rename", `{"key":"docs/a"}`, "If-Match: "+created.etag); moved.body["key"] != "docs/a" || moved.etag != created.etag {
		t.Errorf("moved %v", moved)
	}
	f.want(http.StatusNotFound, "GET", "files/"+key64("a"), "")
	f.want(http.StatusOK, "POST", "files/"+key64("docs/a")+":rename", `{"key":"a"}`)
	f.project.permissions = []access.Permission{access.FilesUpdate}
	f.project.roles = nil
	f.want(http.StatusForbidden, "POST", "files/"+key64("b")+":rename", `{"key":"d"}`)
}

func TestListFiles(t *testing.T) {
	f := newCorpusAPI(t)
	for _, key := range []string{"docs/a", "docs/b/c", "docs/b/d", "docs/e", "other"} {
		f.send(http.StatusCreated, "files/"+key64(key), strings.Repeat(key, 2), createOnly)
	}
	f.want(http.StatusOK, "PUT", "files/"+key64("docs/e")+"/labels", `{"labels":{"stage":"draft","team":"core"}}`, anyVersion)
	list := func(query string) answer { return f.want(http.StatusOK, "GET", "files?"+query, "") }
	folder := list("prefix=docs/&delimiter=/")
	if folder.keys() != "docs/a docs/e" || !slices.Equal(folder.body["prefixes"].([]any), []any{"docs/b/"}) {
		t.Errorf("folder %v", folder.body)
	}
	for query, want := range map[string]string{
		"prefix=docs/b":                              "docs/b/c docs/b/d",
		"q=OTH":                                      "other",
		"q=draft":                                    "docs/e",
		"label=stage=draft&label=team=core":          "docs/e",
		"label=stage=draft&label=team=x":             "",
		"labelPrefix=stage=dr":                       "docs/e",
		"labelPrefix=stage=":                         "docs/e",
		"orderBy=updated&prefix=docs/":               "docs/e docs/b/d docs/b/c docs/a",
		"orderBy=size&order=asc&prefix=docs/b":       "docs/b/c docs/b/d",
		"order=desc&prefix=docs/b":                   "docs/b/d docs/b/c",
		"updatedBefore=2020-01-01T00:00:00Z":         "",
		"updatedAfter=2020-01-01T00:00:00Z&q=docs/a": "docs/a",
	} {
		if got := list(query).keys(); got != want {
			t.Errorf("%s: %s, want %s", query, got, want)
		}
	}
	var keys []string
	query := "prefix=docs/&pageSize=2"
	for token := ""; ; {
		page := list(query + "&pageToken=" + token)
		keys = append(keys, page.keys())
		if token, _ = page.body["nextPageToken"].(string); token == "" {
			break
		}
		// The size may change between pages, and nothing else.
		query = "prefix=docs/&pageSize=1"
		f.want(http.StatusBadRequest, "GET", "files?prefix=other&pageToken="+token, "")
		f.want(http.StatusBadRequest, "GET", "contexts/ticket/one/files?prefix=docs/&pageToken="+token, "")
	}
	if !slices.Equal(keys, []string{"docs/a docs/b/c", "docs/b/d", "docs/e"}) {
		t.Errorf("pages %q", keys)
	}
	for _, query := range []string{"label=stage", "label=stage=a&label=stage=b", "orderBy=size&delimiter=/", "pageToken=x"} {
		f.want(http.StatusBadRequest, "GET", "files?"+query, "")
	}
}

func TestJobSeesItsElementsFiles(t *testing.T) {
	f := newCorpusAPI(t)
	f.granted.Write.Files = true
	path := key64("plan")
	global := f.send(http.StatusCreated, "files/"+path, "global", createOnly)
	seen := f.want(http.StatusOK, "GET", "job/files/"+path, "")
	if seen.content != "global" || seen.etag != global.etag {
		t.Fatalf("job reads %q %s", seen.content, seen.etag)
	}
	changed := f.send(http.StatusOK, "job/files/"+path, "adapted", "If-Match: "+seen.etag)
	file := changed.body["file"].(map[string]any)
	if changed.body["outcome"] != "retained" || file["key"] != "plan" || file["element"] != nil || file["base"] != nil {
		t.Errorf("job wrote %v", changed.body)
	}
	if got := f.want(http.StatusOK, "GET", "files/"+path, "").content; got != "global" {
		t.Errorf("the global file is %q", got)
	}
	own := f.want(http.StatusOK, "GET", "contexts/ticket/one/files", "").body["items"].([]any)[0].(map[string]any)
	if own["element"] != "ticket/one" || own["base"] != strings.Trim(global.etag, `"`) || own["stale"] != nil {
		t.Errorf("the element's file %v", own)
	}

	// The element's version accounts for the global one it started from.
	revised := f.send(http.StatusOK, "files/"+path, "revised", anyVersion)
	if own := f.want(http.StatusOK, "GET", "contexts/ticket/one/files/"+path+"/labels", ""); own.body["stale"] != true {
		t.Errorf("the element's file %v", own.body)
	}
	if listed := f.want(http.StatusOK, "GET", "job/files", "").body["items"].([]any)[0].(map[string]any); listed["stale"] != nil {
		t.Errorf("a job lists %v", listed)
	}
	base := strings.Trim(revised.etag, `"`)
	if merged := f.send(http.StatusOK, "contexts/ticket/one/files/"+path+"?base="+base, "merged", anyVersion); merged.body["stale"] != nil || merged.body["base"] != base {
		t.Errorf("merged %v", merged.body)
	}
	if older := f.send(http.StatusOK, "contexts/ticket/one/files/"+path+"?base="+strings.Trim(global.etag, `"`), "merged", anyVersion); older.body["stale"] != true {
		t.Errorf("merged with an older version %v", older.body)
	}

	f.want(http.StatusNoContent, "DELETE", "files/"+path, "", anyVersion)
	if own := f.want(http.StatusOK, "GET", "contexts/ticket/one/files/"+path+"/labels", ""); own.body["stale"] != true {
		t.Errorf("after the global file is deleted, the element's is %v", own.body)
	}
	if settled := f.send(http.StatusOK, "contexts/ticket/one/files/"+path+"?base=none", "merged", anyVersion); settled.body["stale"] != nil || settled.body["base"] != nil {
		t.Errorf("a version made without a global file %v", settled.body)
	}
	f.send(http.StatusCreated, "files/"+path, "revised", createOnly)

	f.want(http.StatusOK, "DELETE", "job/files/"+path, "", anyVersion)
	f.want(http.StatusNotFound, "GET", "job/files/"+path, "")
	if hidden := f.want(http.StatusOK, "GET", "contexts/ticket/one/files", "").body["items"].([]any)[0].(map[string]any); hidden["kind"] != "hidden" {
		t.Errorf("the element's file %v", hidden)
	}
	f.want(http.StatusNoContent, "DELETE", "contexts/ticket/one/files/"+path, "", anyVersion)
	if got := f.want(http.StatusOK, "GET", "job/files/"+path, "").content; got != "revised" {
		t.Errorf("job reads %q", got)
	}
}

func TestJobFileAccessIsRecorded(t *testing.T) {
	f := newCorpusAPI(t)
	f.granted.Read.Files = new(false)
	plan, group := "job/files/"+key64("plan"), "?groupId="+strings.Repeat("ab", 16)+"&groupOperation=put&groupRoot=docs"
	for _, request := range []struct{ method, path string }{{"GET", plan}, {"HEAD", plan}, {"GET", "job/files?prefix=docs/"}, {"GET", plan + "/labels"}} {
		f.want(http.StatusForbidden, request.method, request.path, "")
	}
	// The preconditions of a write that is only recorded do not matter.
	for _, got := range []answer{
		f.send(http.StatusOK, plan+group, "kept aside"),
		f.want(http.StatusOK, "DELETE", plan, ""),
		f.want(http.StatusOK, "PATCH", plan+"/labels", `{"labels":{"a":"b"}}`),
	} {
		if got.body["outcome"] != "unretained" || got.body["file"] != nil {
			t.Errorf("answered %v", got.body)
		}
	}
	f.want(http.StatusNotFound, "GET", "contexts/ticket/one/files/"+key64("plan"), "")
	want := []string{
		"files read plan refused", "files read plan refused", "files list docs/ refused", "files read plan refused",
		"files write plan unretained", "files delete plan unretained", "files label plan unretained",
	}
	if got := f.recorded(); !slices.Equal(got, want) {
		t.Errorf("recorded %q, want %q", got, want)
	}

	label := f.want(200, "GET", "runs/own-run/activity?operation=label", "").body["items"].([]any)[0].(map[string]any)
	if label["submitted"] != `{"labels":{"a":"b"}}` {
		t.Errorf("label change: %v", label)
	}
	write := f.want(http.StatusOK, "GET", "runs/own-run/activity?operation=write", "").body["items"].([]any)[0].(map[string]any)
	if group := write["group"].(map[string]any); group["root"] != "docs" || group["operation"] != "put" {
		t.Errorf("group %v", group)
	}
	version := write["version"].(map[string]any)
	recorded := "runs/own-run/activity/files/" + version["item"].(string) + "/revisions/1"
	if got := f.want(http.StatusOK, "GET", recorded+"?offset=5", ""); got.content != "aside" || got.header.Get("X-Object-Size") != "10" {
		t.Errorf("the recorded file is %q", got.content)
	}
	if got := f.want(http.StatusOK, "GET", recorded+"/labels", ""); got.body["key"] != "plan" || got.etag == "" {
		t.Errorf("the recorded file is %v", got.body)
	}
	f.want(http.StatusPreconditionFailed, "GET", recorded, "", `If-Match: "other"`)
	f.want(http.StatusNotFound, "GET", "runs/own-run/activity/files/other/revisions/1", "")
	f.want(http.StatusNotFound, "GET", strings.Replace(recorded, "own-run", "other-run", 1), "")
	f.send(http.StatusBadRequest, plan+"?groupId=x&groupOperation=put&groupRoot=docs", "x")
}

func TestJobReachesOnlyItsSets(t *testing.T) {
	f := newCorpusAPI(t)
	f.granted.Write.Scratch = true
	f.send(http.StatusCreated, "job/scratch/"+key64("a/b"), "shared", createOnly)
	if got := f.want(http.StatusOK, "GET", "job/scratch?delimiter=/", ""); !slices.Equal(got.body["prefixes"].([]any), []any{"a/"}) {
		t.Errorf("scratch %v", got.body)
	}
	for _, request := range []struct {
		method, path string
		status       int
	}{
		{"PUT", "job/resources/" + key64("a"), http.StatusMethodNotAllowed},
		{"DELETE", "job/resources/" + key64("a"), http.StatusMethodNotAllowed},
		{"POST", "job/files/" + key64("a") + ":rename", http.StatusMethodNotAllowed},
		{"GET", "job/outputs/" + strings.Repeat("ab", 16) + "/files/" + key64("a"), http.StatusMethodNotAllowed},
		{"GET", "jobRuns/another/files", http.StatusForbidden},
	} {
		if got := f.call(request.method, request.path, ""); got.status != request.status {
			t.Errorf("%s %s: %d, want %d", request.method, request.path, got.status, request.status)
		}
	}
	if status, _ := requestJSON(t, f.server, "GET", "/api/v1/files", "", map[string]string{"Authorization": "Bearer " + f.job}); status != http.StatusForbidden {
		t.Errorf("a job token reads the standard API: %d", status)
	}
}

func TestFilePermissionsOpenTheirRoutesOnly(t *testing.T) {
	f := newCorpusAPI(t)
	k := key64("k")
	routes := []struct {
		permission   access.Permission
		method, path string
	}{
		{access.FilesList, "GET", "files"},
		{access.FilesGet, "GET", "files/" + k},
		{access.FilesGet, "GET", "files/" + k + "/labels"},
		{access.FilesUpdate, "PUT", "files/" + k},
		{access.FilesUpdate, "PATCH", "files/" + k + "/labels"},
		{access.FilesDelete, "DELETE", "files/" + k},
		{access.ContextsList, "GET", "contexts/ticket/one/files"},
		{access.ContextsGet, "GET", "contexts/ticket/one/files/" + k},
		{access.ContextsUpdate, "PUT", "contexts/ticket/one/files/" + k},
		{access.ContextsDelete, "DELETE", "contexts/ticket/one/files/" + k},
		{access.KnowledgeList, "GET", "knowledge/" + k + "/files"},
		{access.KnowledgeGet, "GET", "knowledge/" + k + "/files/" + k},
		{access.KnowledgeUpdate, "PUT", "knowledge/" + k + "/files/" + k},
		{access.KnowledgeDelete, "DELETE", "knowledge/" + k + "/files/" + k},
		{access.DefinitionsDraftsGet, "GET", "definitions/drafts/d/assets/objects"},
		{access.DefinitionsDraftsUpdate, "PUT", "definitions/drafts/d/assets/objects/" + k},
		{access.DefinitionsDraftsUpdate, "DELETE", "definitions/drafts/d/assets/objects/" + k},
		{access.DefinitionsVersionsGet, "GET", "definitions/versions/1/assets/objects/" + k},
		{access.RunsGet, "GET", "runs/own-run/input"},
		{access.RunsGet, "GET", "runs/own-run/outputs"},
		{access.RunsGet, "GET", "runs/own-run/outputs/i/files/" + k},
		{access.RunsActivityGet, "GET", "runs/own-run/activity"},
		{access.RunsActivityGet, "GET", "runs/own-run/activity/files/i/revisions/1"},
		{access.RunsActivityDelete, "DELETE", "runs/own-run/activity"},
	}
	f.project.roles = nil
	for _, granted := range routes {
		f.project.permissions = []access.Permission{granted.permission}
		for _, route := range routes {
			status := f.call(route.method, route.path, "").status
			if allowed := status != http.StatusForbidden; allowed != (route.permission == granted.permission) {
				t.Errorf("with %s, %s %s answers %d", granted.permission, route.method, route.path, status)
			}
		}
	}
}

func TestInputsAndOutputs(t *testing.T) {
	f := newCorpusAPI(t)
	f.files.inputs = []api.Input{{ID: "1", Name: "opened", At: testTime, Origin: api.Origin{EventSource: api.EventSource{Kind: "hook"}}, Data: api.InlineData(`{"n":1}`), Files: []objects.Object{}},
		{ID: "2", Name: "note", At: testTime, Data: api.InlineData("not JSON"), Files: []objects.Object{}}}
	f.files.outputs = []api.Output{{Input: f.files.inputs[0], State: api.OutputPending}}
	for _, path := range []string{"job/input", "runs/own-run/input"} {
		items := f.want(http.StatusOK, "GET", path, "").body["items"].([]any)
		if data := items[0].(map[string]any)["data"].(map[string]any); data["n"] != float64(1) || items[1].(map[string]any)["data"] != "not JSON" {
			t.Errorf("%s answers %v", path, items)
		}
	}
	if items := f.want(http.StatusOK, "GET", "runs/own-run/outputs", "").body["items"].([]any); items[0].(map[string]any)["state"] != "pending" {
		t.Errorf("outputs %v", items)
	}
	f.granted.Read.Input = new(false)
	f.want(http.StatusForbidden, "GET", "job/input", "")
	f.want(http.StatusForbidden, "GET", "job/input/1/files/"+key64("payload"), "")

	id := strings.Repeat("ab", 16)
	f.send(http.StatusPreconditionRequired, "job/outputs/"+id+"/files/"+key64("report"), "{}")
	if sent := f.send(http.StatusCreated, "job/outputs/"+id+"/files/"+key64("report"), "{}", createOnly); sent.body["outcome"] != "retained" {
		t.Errorf("sent %v", sent.body)
	}
	if added := f.want(http.StatusOK, "POST", "job/outputs", `{"id":"`+id+`","name":"findings","data":{"count":3}}`); added.body["outcome"] != "retained" {
		t.Errorf("added %v", added.body)
	}
	if got := f.files.added; len(got) != 1 || got[0].ID != id || got[0].Name != "findings" || string(got[0].Data) != `{"count":3}` {
		t.Errorf("added %+v", got)
	}
	f.want(http.StatusUnprocessableEntity, "POST", "job/outputs", `{"id":"short","name":"findings"}`)
	want := []string{"input list  retained", "input list  refused", "input read payload refused", "output write report retained"}
	if got := f.recorded(); !slices.Equal(got, want) {
		t.Errorf("recorded %q, want %q", got, want)
	}
}

func TestKnowledgeEntryShowsItsFiles(t *testing.T) {
	f := newCorpusAPI(t)
	f.want(http.StatusCreated, "PUT", "knowledge/"+key64("guide"), copyBody("page", "text"), createOnly)
	f.send(http.StatusCreated, "knowledge/"+key64("guide")+"/files/"+key64("img/a.png"), "png", createOnly)
	files := f.want(http.StatusOK, "GET", "knowledge/"+key64("guide"), "").body["files"].([]any)
	if len(files) != 1 || files[0].(map[string]any)["key"] != "img/a.png" {
		t.Errorf("files %v", files)
	}
}
