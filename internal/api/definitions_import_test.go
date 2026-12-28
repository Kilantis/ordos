package api_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/objects"
	objectstore "code.kilantis.com/ordos/internal/objects/store"
)

// importDrafts holds one draft and records saves in the shared journal.
type importDrafts struct {
	api.DefinitionsDrafts
	draft   api.DefinitionsDraft
	saveErr error
	journal *[]string
}

func (d *importAssets) allowResources(keys ...string) error {
	for _, key := range keys {
		if d.refused != "" && strings.HasPrefix(key, d.refused) {
			return &access.Refusal{Want: access.DefinitionsDraftsUpdate}
		}
	}
	return nil
}

func (d *importDrafts) GetDraft(_ context.Context, id string) (api.DefinitionsDraft, error) {
	if id != d.draft.ID {
		return api.DefinitionsDraft{}, definitions.ErrNoDraft
	}
	return d.draft, nil
}

func (d *importDrafts) SaveDraft(_ context.Context, id string, defs api.Definitions, etag, author string) (api.DefinitionsDraft, error) {
	*d.journal = append(*d.journal, "save")
	if d.saveErr != nil {
		return api.DefinitionsDraft{}, d.saveErr
	}
	if id != d.draft.ID || etag != d.draft.ETag {
		return api.DefinitionsDraft{}, definitions.ErrDraftChanged
	}
	d.draft = api.DefinitionsDraft{DefinitionsDraftSummary: api.DefinitionsDraftSummary{ID: id, Revision: d.draft.Revision + 1, ETag: "8", Author: author}, Definitions: defs}
	return d.draft, nil
}

// importAssets stores asset uploads in memory and can fail one key.
type importAssets struct {
	api.Files
	api.FileStore
	stored     map[string]string
	failOn     string
	failDelete string
	journal    *[]string
	refused    string
}

func (a *importAssets) Open(_ context.Context, caller access.Caller, set api.FileSet, _ *activity.Group) (api.FileSession, error) {
	if caller.ID != "alice" || set.Kind != api.DraftFiles || set.Draft != "draft-1" || set.Import == nil || set.Import.ETag == "" {
		return api.FileSession{}, errors.New("unexpected set of files")
	}
	return api.FileSession{AllowResources: a.allowResources, Files: draftAssets{a}, Namespace: "draft/draft-1/assets"}, nil
}

// draftAssets resolves the Open both interfaces declare.
type draftAssets struct{ *importAssets }

func (a draftAssets) Open(context.Context, objects.Address, string, objects.Range) (io.ReadCloser, objects.Object, error) {
	return nil, objects.Object{}, errors.New("unexpected download")
}

func (a *importAssets) List(context.Context, string, objects.ListOptions) (objects.Page, error) {
	page := objects.Page{}
	for _, key := range slices.Sorted(maps.Keys(a.stored)) {
		etag, err := objects.ContentETag(strings.NewReader(a.stored[key]))
		if err != nil {
			return page, err
		}
		page.Items = append(page.Items, objects.Object{Key: key, Kind: "file", ETag: etag, Mode: 0o644})
	}
	return page, nil
}

func (a *importAssets) Delete(_ context.Context, address objects.Address, _ objects.Condition) error {
	if address.Key == a.failDelete {
		return errors.New("storage unavailable")
	}
	*a.journal = append(*a.journal, "delete "+address.Key)
	delete(a.stored, address.Key)
	return nil
}

func (a *importAssets) Put(_ context.Context, address objects.Address, object objects.Object, content io.Reader, size int64, options objectstore.PutOptions) (objects.Object, error) {
	if address.Key == a.failOn {
		return objects.Object{}, errors.New("storage unavailable")
	}
	previous, exists := a.stored[address.Key]
	want := objects.Condition{Create: !exists}
	if exists {
		want.ETag, _ = objects.ContentETag(strings.NewReader(previous))
	}
	data, err := io.ReadAll(content)
	if err != nil || int64(len(data)) != size || options.Condition != want || object.Kind != "file" {
		return objects.Object{}, errors.New("unexpected upload")
	}
	*a.journal = append(*a.journal, "put "+address.Key)
	a.stored[address.Key] = string(data)
	return objects.Object{Key: address.Key, Size: size}, nil
}

type importFixture struct {
	server  *api.Server
	drafts  *importDrafts
	assets  *importAssets
	journal []string
}

func newImportFixture(t *testing.T, permissions ...access.Permission) *importFixture {
	t.Helper()
	fixture := &importFixture{}
	fixture.drafts = &importDrafts{journal: &fixture.journal, draft: api.DefinitionsDraft{DefinitionsDraftSummary: api.DefinitionsDraftSummary{ID: "draft-1", Revision: 7, ETag: "7", Author: "bob", SavedAt: testTime}, Definitions: api.Definitions{
		Workflows: map[string]api.WorkflowSpec{"old": {Steps: []api.WorkflowStep{{Name: "keep"}}}},
		Triggers:  map[string]definitions.EndpointDeclaration{},
	}}}
	fixture.assets = &importAssets{stored: map[string]string{}, journal: &fixture.journal}
	f := &testProject{authenticated: true, callerID: "alice", roles: []access.Role{access.RoleOperator}, permissions: permissions}
	fixture.server, _ = newTestServer(t, f, func(options *api.Options) {
		options.DefinitionsDrafts = fixture.drafts
		options.Files = fixture.assets
	})
	return fixture
}

func zipArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var content bytes.Buffer
	writer := zip.NewWriter(&content)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		target, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := target.Write([]byte(files[name])); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return content.Bytes()
}

// definitionsFiles is a folder archived under its own name, as file managers do.
func definitionsFiles() map[string]string {
	return map[string]string{
		"project/README.md": "# Demo project",
		"project/build/workflow.yaml": `type: workflow
id: build
workflow:
  triggers: [{endpoint: source, trigger: push}]
steps:
  - name: compile
    jobs: [compile]
`,
		"project/build/jobs.yaml": `type: workflow
id: build
jobs:
  compile:
    image: golang
    commands: [{run: go build ./...}]
`,
		"project/source.json":                        `{"type":"trigger","id":"source","definition":{"path":"/api/v1/hooks/source"}}`,
		"project/assets/demo/v1/skills/SKILL.md":     "# Skill",
		"project/assets/demo/v1/schemas/review.yaml": "type: object",
		"project/assets/.DS_Store":                   "ignored",
	}
}

func importArchive(t *testing.T, server *api.Server, query string, archive []byte) (int, api.DraftImport, map[string]any) {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/definitions/drafts/draft-1:import?"+query, bytes.NewReader(archive))
	request.Header.Set("Content-Type", "application/zip")
	for name, value := range operatorHeaders() {
		request.Header.Set(name, value)
	}
	answer := httptest.NewRecorder()
	server.ServeHTTP(answer, request)
	var summary api.DraftImport
	failure := map[string]any{}
	if answer.Code == http.StatusOK {
		if err := json.Unmarshal(answer.Body.Bytes(), &summary); err != nil {
			t.Fatalf("summary %q: %v", answer.Body.String(), err)
		}
	} else if err := json.Unmarshal(answer.Body.Bytes(), &failure); err != nil {
		t.Fatalf("status %d, failure %q: %v", answer.Code, answer.Body.String(), err)
	}
	return answer.Code, summary, failure
}

func descriptions(failure map[string]any) string {
	encoded, _ := json.Marshal(failure)
	return string(encoded)
}

func TestImportDraft_UploadsAssetsThenSavesDefinitions(t *testing.T) {
	fixture := newImportFixture(t)
	status, summary, failure := importArchive(t, fixture.server, "etag=7", zipArchive(t, definitionsFiles()))
	if status != http.StatusOK {
		t.Fatalf("status %d: %v", status, failure)
	}
	want := api.DraftImport{
		ID: "draft-1", Revision: 8, ETag: "8",
		Changes: made("created triggers/source", "created workflows/build", "created resources/demo/v1/schemas/review.yaml", "created resources/demo/v1/skills/SKILL.md"),
	}
	if string(mustMarshal(t, summary)) != string(mustMarshal(t, want)) {
		t.Fatalf("summary = %s", mustMarshal(t, summary))
	}
	if want := []string{"put demo/v1/schemas/review.yaml", "put demo/v1/skills/SKILL.md", "save"}; !slices.Equal(fixture.journal, want) {
		t.Fatalf("operations = %v, want %v", fixture.journal, want)
	}
	if fixture.assets.stored["demo/v1/skills/SKILL.md"] != "# Skill" {
		t.Fatalf("stored assets = %v", fixture.assets.stored)
	}
	if author := fixture.drafts.draft.Author; author != "alice" {
		t.Fatalf("import saved the draft as %q, want the caller alice", author)
	}
	saved := fixture.drafts.draft.Definitions
	build := saved.Workflows["build"]
	if _, kept := saved.Workflows["old"]; !kept || len(build.Steps) != 1 || build.Steps[0].Name != "compile" || build.Jobs["compile"].Image != "golang" || len(build.Triggers) != 1 {
		t.Fatalf("saved workflows = %+v", saved.Workflows)
	}
	if saved.Triggers["source"].Path != "/api/v1/hooks/source" {
		t.Fatalf("saved triggers = %+v", saved.Triggers)
	}
}

// made writes changes as "created workflows/build".
func made(changes ...string) []api.DefinitionChange {
	written := make([]api.DefinitionChange, len(changes))
	for at, change := range changes {
		written[at].Change, written[at].Path, _ = strings.Cut(change, " ")
	}
	return written
}

func TestImportDraft_PruneAndUnchangedDefinitions(t *testing.T) {
	fixture := newImportFixture(t)
	fixture.assets.stored["keep.txt"] = "untouched"
	archive := zipArchive(t, map[string]string{
		"old.yaml": "type: workflow\nid: old\nworkflow: {}\nsteps: [{name: keep}]\n",
	})
	status, summary, failure := importArchive(t, fixture.server, "etag=7", archive)
	if status != http.StatusOK || !slices.Equal(summary.Changes, made("unchanged workflows/old")) || summary.ETag != "7" || len(fixture.journal) != 0 {
		t.Fatalf("unchanged import: %d %+v %v, operations %v", status, summary, failure, fixture.journal)
	}
	status, summary, failure = importArchive(t, fixture.server, "etag=7&prune=true", zipArchive(t, map[string]string{
		"new.yaml":        "type: workflow\nid: new\nworkflow: {}\n---\ntype: trigger\nid: source\ndefinition: {path: /api/v1/hooks/source}\n",
		"parameters.yaml": "type: parameters\nparameters: {channel: '#builds'}\n",
	}))
	if status != http.StatusOK || !slices.Equal(summary.Changes, made("created triggers/source", "created workflows/new", "removed workflows/old")) {
		t.Fatalf("prune: %d %+v %v", status, summary, failure)
	}
	if _, kept := fixture.drafts.draft.Definitions.Workflows["old"]; kept || len(fixture.drafts.draft.Definitions.Workflows) != 1 {
		t.Fatalf("prune kept %v", fixture.drafts.draft.Definitions.Workflows)
	}
	fixture.assets.stored = map[string]string{"stale.txt": "old", "demo/v1/skills/SKILL.md": "# Old", "demo/v1/schemas/review.yaml": "type: object"}
	fixture.drafts.draft.ETag = "8"
	status, summary, failure = importArchive(t, fixture.server, "etag=8&prune=true&prefix=resources/", zipArchive(t, definitionsFiles()))
	if status != http.StatusOK || !slices.Equal(summary.Changes, made("unchanged triggers/source", "created workflows/build", "unchanged resources/demo/v1/schemas/review.yaml", "updated resources/demo/v1/skills/SKILL.md", "removed resources/stale.txt")) {
		t.Fatalf("prune assets: %d %+v %v", status, summary, failure)
	}
	if _, kept := fixture.assets.stored["stale.txt"]; kept || fixture.assets.stored["demo/v1/skills/SKILL.md"] != "# Skill" {
		t.Fatalf("draft assets after prune = %v", fixture.assets.stored)
	}
}

func TestImportDraft_StaleETagChangesNothing(t *testing.T) {
	fixture := newImportFixture(t)
	status, _, failure := importArchive(t, fixture.server, "etag=6", zipArchive(t, definitionsFiles()))
	if status != http.StatusConflict || failure["errorCode"] != string(api.Conflict) || len(fixture.journal) != 0 {
		t.Fatalf("stale import: %d %v, operations %v", status, failure, fixture.journal)
	}
	want := map[string]any{"revision": "7", "author": "bob", "savedAt": "2026-03-04T10:00:00Z"}
	if !reflect.DeepEqual(failure["args"], want) {
		t.Fatalf("stale import args = %v, want the current revision %v", failure["args"], want)
	}
	status, _, failure = importArchive(t, fixture.server, "", zipArchive(t, definitionsFiles()))
	if status == http.StatusOK || len(fixture.journal) != 0 {
		t.Fatalf("import without etag: %d %v", status, failure)
	}
}

func TestImportDraft_ChecksAssetsBeforeUploading(t *testing.T) {
	fixture := newImportFixture(t)
	fixture.assets.refused = "demo/"
	status, _, failure := importArchive(t, fixture.server, "etag=7", zipArchive(t, definitionsFiles()))
	if status != http.StatusForbidden || len(fixture.assets.stored) != 0 || len(fixture.journal) != 0 {
		t.Fatalf("refused asset: %d %v, operations %v", status, failure, fixture.journal)
	}
}

func TestImportDraft_AssetsNeedOnlyTheDraftPermission(t *testing.T) {
	fixture := newImportFixture(t, access.DefinitionsDraftsUpdate)
	if status, _, failure := importArchive(t, fixture.server, "etag=7", zipArchive(t, definitionsFiles())); status != http.StatusOK || fixture.assets.stored["demo/v1/skills/SKILL.md"] != "# Skill" {
		t.Fatalf("draft permission only: %d %v, operations %v", status, failure, fixture.journal)
	}
	fixture = newImportFixture(t, access.FilesUpdate)
	if status, _, failure := importArchive(t, fixture.server, "etag=7", zipArchive(t, definitionsFiles())); status != http.StatusForbidden || len(fixture.journal) != 0 {
		t.Fatalf("without definitions permission: %d %v", status, failure)
	}
}

func TestImportDraft_FailedUploadStopsBeforeTheDraft(t *testing.T) {
	fixture := newImportFixture(t)
	fixture.assets.failOn = "demo/v1/skills/SKILL.md"
	status, _, failure := importArchive(t, fixture.server, "etag=7", zipArchive(t, definitionsFiles()))
	shown := descriptions(failure)
	if status != http.StatusInternalServerError || !slices.Equal(fixture.journal, []string{"put demo/v1/schemas/review.yaml"}) ||
		!strings.Contains(shown, "uploaded assets: demo/v1/schemas/review.yaml; uploading demo/v1/skills/SKILL.md failed; the draft definitions were not changed") {
		t.Fatalf("failed upload: %d %s, operations %v", status, shown, fixture.journal)
	}
	fixture = newImportFixture(t)
	fixture.drafts.saveErr = definitions.ErrDraftChanged
	status, _, failure = importArchive(t, fixture.server, "etag=7", zipArchive(t, definitionsFiles()))
	if shown := descriptions(failure); status != http.StatusConflict ||
		!strings.Contains(shown, "uploaded assets: demo/v1/schemas/review.yaml, demo/v1/skills/SKILL.md; the draft definitions were not saved") {
		t.Fatalf("failed save: %d %s", status, shown)
	}
}

func TestImportDraft_RefusesInvalidArchivesBeforeWriting(t *testing.T) {
	oversizedAsset := definitionsFiles()
	oversizedAsset["project/assets/big.bin"] = strings.Repeat("x", 1<<20+1)
	conflicting := definitionsFiles()
	conflicting["project/build/more.yaml"] = "type: workflow\nid: build\njobs: {compile: {image: alpine}}\n"
	misspelled := definitionsFiles()
	misspelled["project/build/jobs.yaml"] = "type: workflow\nid: build\njobs: {compile: {imgae: golang}}\n"
	many := map[string]string{}
	for index := range 4097 {
		many[fmt.Sprintf("files/%04d.txt", index)] = ""
	}
	for _, test := range []struct {
		name    string
		archive []byte
		status  int
		want    string
	}{
		{"not an archive", []byte("type: workflow\n"), http.StatusBadRequest, "ZIP file or a gzip-compressed tar file"},
		{"escaping path", zipArchive(t, map[string]string{"../escape.yaml": "type: workflow\nid: x\nworkflow: {}\n"}), http.StatusBadRequest, "relative component"},
		{"conflicting fragments", zipArchive(t, conflicting), http.StatusBadRequest, `build/more.yaml: job \"compile\" is also declared in build/jobs.yaml`},
		{"misspelled field", zipArchive(t, misspelled), http.StatusBadRequest, `workflows/build (build/jobs.yaml, build/workflow.yaml): json: unknown field \"imgae\"`},
		{"oversized asset", zipArchive(t, oversizedAsset), http.StatusBadRequest, "assets/big.bin: the file exceeds the 1048576-byte object size limit"},
		{"too many entries", zipArchive(t, many), http.StatusRequestEntityTooLarge, "4096 entries"},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newImportFixture(t)
			status, _, failure := importArchive(t, fixture.server, "etag=7", test.archive)
			if shown := descriptions(failure); status != test.status || !strings.Contains(shown, test.want) || len(fixture.journal) != 0 {
				t.Fatalf("status %d, failure %s, operations %v; want %d with %q", status, shown, fixture.journal, test.status, test.want)
			}
		})
	}
}

// An archive declared larger than the limit is refused before it is read.
func TestImportDraft_RefusesADeclaredOversizedArchive(t *testing.T) {
	fixture := newImportFixture(t)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/definitions/drafts/draft-1:import?etag=7", strings.NewReader("PK"))
	request.ContentLength = api.MaxImportArchiveBytes + 1
	request.Header.Set("Content-Type", "application/zip")
	for name, value := range operatorHeaders() {
		request.Header.Set(name, value)
	}
	answer := httptest.NewRecorder()
	fixture.server.ServeHTTP(answer, request)
	if answer.Code != http.StatusRequestEntityTooLarge || !strings.Contains(answer.Body.String(), "1024 MiB limit") || len(fixture.journal) != 0 {
		t.Fatalf("status %d: %s", answer.Code, answer.Body.String())
	}
}

func mustMarshal(t *testing.T, value any) []byte {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

// Files name a workflow under workflow and a trigger under definition.
func TestImportDraft_KeepsDisplayNames(t *testing.T) {
	fixture := newImportFixture(t)
	files := definitionsFiles()
	files["project/build/workflow.yaml"] = strings.Replace(files["project/build/workflow.yaml"], "workflow:\n", "workflow:\n  name: Construction du projet\n", 1)
	files["project/source.json"] = `{"type":"trigger","id":"source","definition":{"name":"Forge GitLab","path":"/api/v1/hooks/source"}}`
	if status, _, failure := importArchive(t, fixture.server, "etag=7", zipArchive(t, files)); status != http.StatusOK {
		t.Fatalf("status %d: %v", status, failure)
	}
	saved := fixture.drafts.draft.Definitions
	if saved.Workflows["build"].Name != "Construction du projet" || saved.Triggers["source"].Name != "Forge GitLab" {
		t.Fatalf("saved names: workflow %q, trigger %q", saved.Workflows["build"].Name, saved.Triggers["source"].Name)
	}
	if saved.Workflows["old"].Name != "" {
		t.Fatalf("a workflow without a name gained %q", saved.Workflows["old"].Name)
	}
}

// Prompts written in files reach the draft as their text.
func TestImportDraft_ReadsPromptFiles(t *testing.T) {
	fixture := newImportFixture(t)
	files := definitionsFiles()
	files["project/project.yaml"] = "type: project\ncontext: [{prompt: vocabulary}]\nprompts:\n  vocabulary: {file: prompts/vocabulary.md}\n"
	files["project/prompts/vocabulary.md"] = "Say knowledge base.\n"
	files["project/build/prompts.yaml"] = "type: workflow\nid: build\nprompts:\n  plan: {file: plan.md}\n"
	files["project/build/plan.md"] = "# Plan\n"
	status, summary, failure := importArchive(t, fixture.server, "etag=7", zipArchive(t, files))
	if status != http.StatusOK {
		t.Fatalf("status %d: %v", status, failure)
	}
	if !slices.Contains(summary.Changes, made("created prompts/vocabulary")[0]) || !slices.Contains(summary.Changes, made("created context")[0]) {
		t.Fatalf("summary = %s", mustMarshal(t, summary))
	}
	saved := fixture.drafts.draft.Definitions
	if saved.Prompts["vocabulary"] != "Say knowledge base.\n" || saved.Workflows["build"].Prompts["plan"] != "# Plan\n" {
		t.Fatalf("saved prompts = %v, %v", saved.Prompts, saved.Workflows["build"].Prompts)
	}
	if len(saved.Context) != 1 || saved.Context[0].Name != "vocabulary" {
		t.Fatalf("saved context = %v", saved.Context)
	}
}

// A replacement can delete assets before a later deletion or draft save fails.
func TestImportDraft_FailureReportsRemovedAssets(t *testing.T) {
	for _, stage := range []string{"delete", "save"} {
		t.Run(stage, func(t *testing.T) {
			fixture := newImportFixture(t)
			fixture.assets.stored = map[string]string{"a.txt": "first", "b.txt": "second"}
			wantStatus := http.StatusConflict
			wantRemoved := "removed assets: a.txt, b.txt"
			if stage == "delete" {
				fixture.assets.failDelete = "b.txt"
				wantStatus = http.StatusInternalServerError
				wantRemoved = "removed assets: a.txt;"
			} else {
				fixture.drafts.saveErr = definitions.ErrDraftChanged
			}
			status, _, failure := importArchive(t, fixture.server, "etag=7&prune=true&prefix=resources/", zipArchive(t, map[string]string{
				"new.yaml": "type: workflow\nid: new\nworkflow: {}\n",
			}))
			shown := descriptions(failure)
			if status != wantStatus || !strings.Contains(shown, wantRemoved) {
				t.Fatalf("failed %s: status %d, response %s", stage, status, shown)
			}
			if _, exists := fixture.assets.stored["a.txt"]; exists {
				t.Fatal("first asset was not removed before the failure")
			}
			if fixture.drafts.draft.ETag != "7" {
				t.Fatal("failed import changed draft definitions")
			}
		})
	}
}

func TestImportDraft_RefusedRemovalPreventsUploads(t *testing.T) {
	fixture := newImportFixture(t)
	fixture.assets.refused = "protected/"
	fixture.assets.stored["protected/file"] = "keep"
	status, _, failure := importArchive(t, fixture.server, "etag=7&prune=true", zipArchive(t, definitionsFiles()))
	if status != http.StatusForbidden || len(fixture.journal) != 0 {
		t.Fatalf("refused removal: %d %v, operations %v", status, failure, fixture.journal)
	}
}

func TestImportDraft_PatchChangesDeclaredFields(t *testing.T) {
	fixture := newImportFixture(t)
	if status, _, _ := importArchive(t, fixture.server, "etag=7&patch=true&prune=true", zipArchive(t, definitionsFiles())); status != http.StatusBadRequest || len(fixture.journal) != 0 {
		t.Fatalf("patch and prune: %d %v", status, fixture.journal)
	}
	status, summary, failure := importArchive(t, fixture.server, "etag=7&patch=true", zipArchive(t, map[string]string{
		"old.yaml": "type: workflow\nid: old\nworkflow: {name: Renamed}\njobs: {check: {image: alpine}}\n",
	}))
	if status != http.StatusOK || !slices.Equal(summary.Changes, made("updated workflows/old")) {
		t.Fatalf("patch: %d %+v %v", status, summary, failure)
	}
	if old := fixture.drafts.draft.Definitions.Workflows["old"]; old.Name != "Renamed" || len(old.Steps) != 1 || old.Jobs["check"].Image != "alpine" {
		t.Fatalf("patched workflow = %+v", old)
	}
	status, _, failure = importArchive(t, fixture.server, "etag=8&prefix=workflows/", zipArchive(t, definitionsFiles()))
	if status != http.StatusBadRequest || !strings.Contains(descriptions(failure), "a prefix limits the deletion") {
		t.Fatalf("prefix without prune: %d %v", status, failure)
	}
}

func TestImportDraft_ConfigurationOnlyLeavesEverythingIntact(t *testing.T) {
	fixture := newImportFixture(t)
	fixture.assets.stored["keep"] = "keep"
	status, summary, failure := importArchive(t, fixture.server, "etag=7&prune=true", zipArchive(t, map[string]string{"config.yaml": "type: parameters\n"}))
	if status != http.StatusOK || summary.Changes == nil || len(summary.Changes) != 0 || len(fixture.journal) != 0 {
		t.Fatalf("%d %+v %v %v", status, summary, failure, fixture.journal)
	}
}
