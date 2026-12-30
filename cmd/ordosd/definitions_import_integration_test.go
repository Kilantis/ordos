//go:build integration

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
)

// importedFolder is a definitions folder split into fragments, archived under its own name.
var importedFolder = map[string]string{
	"project/build/workflow.yaml": `type: workflow
id: build
workflow:
  triggers: [{endpoint: source, trigger: push, step: compile}]
steps:
  - name: compile
    jobs: [compile]
`,
	"project/build/jobs.yaml": `type: workflow
id: build
jobs:
  compile:
    image: golang
    commands:
      - objects: get assets/tools/ tools -r
      - run: make > build.log
`,
	"project/triggers/source.yaml": `type: trigger
id: source
definition:
  path: /api/v1/hooks/source
  proof: {type: none}
  triggers:
    push: {when: "true", identifier: "'repo/one'"}
`,
	"project/assets/tools/check.sh": "#!/bin/sh\nexit 0\n",
}

func zipFolder(t *testing.T, files map[string]string) []byte {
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

func importFolder(t *testing.T, s *server, token string, draft api.DefinitionsDraft, etag string, archive []byte, status int) api.DraftImport {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/definitions/drafts/"+draft.ID+":import?etag="+etag, bytes.NewReader(archive))
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/zip")
	response := httptest.NewRecorder()
	s.api.ServeHTTP(response, request)
	if response.Code != status {
		t.Fatalf("import = %d, want %d: %s", response.Code, status, response.Body.String())
	}
	var imported api.DraftImport
	if status == http.StatusOK {
		if err := json.Unmarshal(response.Body.Bytes(), &imported); err != nil {
			t.Fatal(err)
		}
	}
	return imported
}

func TestDefinitionsImport_PublishesAnImportedFolder(t *testing.T) {
	s := definitionServer(t)
	draft := createDraft(t, s)
	archive := zipFolder(t, importedFolder)
	imported := importFolder(t, s, "test-operator", draft, draft.ETag, archive, http.StatusOK)
	if !slices.Equal(imported.Workflows.Created, []string{"build"}) || !slices.Equal(imported.Triggers.Created, []string{"source"}) ||
		!slices.Equal(imported.Assets, []string{"tools/check.sh"}) || imported.Revision != draft.Revision+1 {
		t.Fatalf("summary = %+v", imported)
	}
	content := definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/drafts/"+draft.ID+"/assets/objects/"+key64("tools/check.sh"), nil, http.StatusOK)
	if string(content) != importedFolder["project/assets/tools/check.sh"] {
		t.Fatalf("draft asset content = %q", content)
	}
	definitionRequest(t, s, http.MethodGet, "/api/v1/assets/objects/"+key64("tools/check.sh"), nil, http.StatusNotFound)
	var saved api.DefinitionsDraft
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/drafts/"+draft.ID, nil, http.StatusOK), &saved); err != nil {
		t.Fatal(err)
	}
	build := saved.Definitions.Workflows["build"]
	if len(build.Steps) != 1 || build.Jobs["compile"].Image != "golang" || len(build.Jobs["compile"].Commands) != 2 || len(build.Triggers) != 1 {
		t.Fatalf("saved workflow = %+v", build)
	}

	// The same folder again changes no definition and keeps the draft version.
	again := importFolder(t, s, "test-operator", draft, imported.ETag, archive, http.StatusOK)
	if !slices.Equal(again.Workflows.Unchanged, []string{"build"}) || !slices.Equal(again.Triggers.Unchanged, []string{"source"}) || again.ETag != imported.ETag {
		t.Fatalf("second import = %+v", again)
	}
	// The draft version it was read with is now stale.
	importFolder(t, s, "test-operator", draft, draft.ETag, archive, http.StatusConflict)

	draftAction(t, s, api.DefinitionsDraft{DefinitionsDraftSummary: api.DefinitionsDraftSummary{ID: draft.ID, ETag: imported.ETag}}, "validate", http.StatusNoContent)
	draftAction(t, s, api.DefinitionsDraft{DefinitionsDraftSummary: api.DefinitionsDraftSummary{ID: draft.ID, ETag: imported.ETag}}, "publish", http.StatusOK)
	definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/workflows/build", nil, http.StatusOK)
	definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/triggers/source", nil, http.StatusOK)
	content = definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/versions/1/assets/objects/"+key64("tools/check.sh"), nil, http.StatusOK)
	if string(content) != importedFolder["project/assets/tools/check.sh"] {
		t.Fatalf("version asset content = %q", content)
	}
}

// draftEditor may edit drafts but not the shared assets.
type draftEditor struct{ testOperatorAuthenticator }

func (e draftEditor) Identify(ctx context.Context, token, origin string) (access.Caller, error) {
	if token == "draft-editor" {
		return access.Caller{Permissions: []access.Permission{access.DefinitionsDraftsCreate, access.DefinitionsDraftsGet, access.DefinitionsDraftsUpdate}, Proof: access.ByServiceToken, Origin: origin}, nil
	}
	return e.testOperatorAuthenticator.Identify(ctx, token, origin)
}

func TestDefinitionsImport_AssetsGoToTheDraft(t *testing.T) {
	s := definitionServer(t, func(options *api.Options) { options.Authenticator = draftEditor{} })
	draft := createDraft(t, s)
	imported := importFolder(t, s, "draft-editor", draft, draft.ETag, zipFolder(t, importedFolder), http.StatusOK)
	if !slices.Equal(imported.Assets, []string{"tools/check.sh"}) {
		t.Fatalf("summary = %+v", imported)
	}
	definitionRequest(t, s, http.MethodGet, "/api/v1/assets/objects/"+key64("tools/check.sh"), nil, http.StatusNotFound)
	definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/drafts/"+draft.ID+"/assets/objects/"+key64("tools/check.sh"), nil, http.StatusOK)
}

// exampleFolder reads a definitions folder of the repository as an archive's files.
func exampleFolder(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		relative, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(name)
		files["project/"+filepath.ToSlash(relative)] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestDefinitionsImport_ExampleFolderPublishes(t *testing.T) {
	s := definitionServer(t)
	draft := createDraft(t, s)
	imported := importFolder(t, s, "test-operator", draft, draft.ETag, zipFolder(t, exampleFolder(t, "../../examples/definitions")), http.StatusOK)
	if !slices.Equal(imported.Workflows.Created, []string{"review"}) || !slices.Equal(imported.Triggers.Created, []string{"demo-source"}) ||
		!slices.Equal(imported.Assets, []string{"skills/review/SKILL.md"}) {
		t.Fatalf("summary = %+v", imported)
	}
	published := api.DefinitionsDraft{DefinitionsDraftSummary: api.DefinitionsDraftSummary{ID: draft.ID, ETag: imported.ETag}}
	draftAction(t, s, published, "validate", http.StatusNoContent)
	draftAction(t, s, published, "publish", http.StatusOK)
}

// The Confluence connector publishes once its example configuration exists:
// that configuration declares every variable and secret its workflow uses.
func TestDefinitionsImport_ConfluenceExamplePublishes(t *testing.T) {
	var variables struct {
		Type      string            `yaml:"type"`
		Variables map[string]string `yaml:"variables"`
	}
	var secrets struct {
		Type    string         `yaml:"type"`
		Secrets map[string]any `yaml:"secrets"`
	}
	for file, into := range map[string]any{"variables.yaml": &variables, "secrets.yaml": &secrets} {
		data, err := os.ReadFile("../../examples/confluence/config/" + file)
		if err != nil {
			t.Fatal(err)
		}
		if err := yaml.Unmarshal(data, into); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
	}
	if variables.Type != "variables" || len(variables.Variables) == 0 || secrets.Type != "secrets" || len(secrets.Secrets) == 0 {
		t.Fatalf("configuration = %+v, %+v", variables, secrets)
	}
	s := definitionServer(t)
	for _, name := range slices.Sorted(maps.Keys(variables.Variables)) {
		definitionRequest(t, s, http.MethodPut, "/api/v1/variables/"+name+"?allowMissing=true", map[string]string{"value": variables.Variables[name]}, http.StatusNoContent)
	}
	values := map[string]string{}
	for name := range secrets.Secrets {
		values[name] = "synthetic-" + name
	}
	putTestSecrets(t, s, values)
	draft := createDraft(t, s)
	imported := importFolder(t, s, "test-operator", draft, draft.ETag, zipFolder(t, exampleFolder(t, "../../examples/confluence/definitions")), http.StatusOK)
	assets := slices.Sorted(slices.Values(imported.Assets))
	wantAssets := []string{"confluence/confluence.py", "confluence/confluence_api.py", "confluence/confluence_config.py",
		"confluence/confluence_entries.py", "confluence/confluence_markdown.py", "confluence/confluence_sync.py",
		"confluence/ordos_job.py"}
	if !slices.Equal(imported.Workflows.Created, []string{"confluence-knowledge"}) || !slices.Equal(imported.Triggers.Created, []string{"confluence-schedule"}) ||
		!slices.Equal(assets, wantAssets) {
		t.Fatalf("summary = %+v", imported)
	}
	published := api.DefinitionsDraft{DefinitionsDraftSummary: api.DefinitionsDraftSummary{ID: draft.ID, ETag: imported.ETag}}
	draftAction(t, s, published, "validate", http.StatusNoContent)
	draftAction(t, s, published, "publish", http.StatusOK)
}
