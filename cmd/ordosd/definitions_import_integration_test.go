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

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
)

// importedFolder is a project folder whose workflow is split into files, archived under its own name.
var importedFolder = map[string]string{
	"project/build/workflow.yaml": `type: workflow
id: build
workflow:
  description: Builds the project.
  triggers: [{endpoint: source, trigger: push, step: compile}]
steps:
  - name: compile
    description: Compiles the sources.
    jobs: [compile]
`,
	"project/build/jobs.yaml": `type: workflow
id: build
jobs:
  compile:
    description: Keeps the build log.
    image: golang
    files:
      ./tools/: {resource: tools/}
    commands:
      - run: sh tools/check.sh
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

// made writes changes as "created workflows/build".
func made(changes []api.DefinitionChange) []string {
	written := make([]string, len(changes))
	for at, change := range changes {
		written[at] = change.Change + " " + change.Path
	}
	return written
}

func importFolder(t *testing.T, s *server, token string, draft api.DefinitionsDraft, etag string, archive []byte, status int) api.DraftImport {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/definitions/drafts/"+draft.ID+":import?etag="+etag+"&assetsETag="+draft.AssetsETag, bytes.NewReader(archive))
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
	if got := made(imported.Changes); !slices.Equal(got, []string{"created triggers/source", "created workflows/build", "created resources/tools/check.sh"}) || imported.Revision != draft.Revision+1 {
		t.Fatalf("summary = %+v", imported)
	}
	content := definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/drafts/"+draft.ID+"/assets/objects/"+key64("tools/check.sh"), nil, http.StatusOK)
	if string(content) != importedFolder["project/assets/tools/check.sh"] {
		t.Fatalf("draft asset content = %q", content)
	}
	definitionRequest(t, s, http.MethodGet, "/api/v1/files/"+key64("tools/check.sh"), nil, http.StatusNotFound)
	var saved api.DefinitionsDraft
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/drafts/"+draft.ID, nil, http.StatusOK), &saved); err != nil {
		t.Fatal(err)
	}
	build := saved.Definitions.Workflows["build"]
	if len(build.Steps) != 1 || build.Jobs["compile"].Image != "golang" || len(build.Jobs["compile"].Commands) != 2 || len(build.Triggers) != 1 {
		t.Fatalf("saved workflow = %+v", build)
	}

	// The same folder again changes no definition and keeps the draft version.
	again := importFolder(t, s, "test-operator", saved, imported.ETag, archive, http.StatusOK)
	if got := made(again.Changes); !slices.Equal(got, []string{"unchanged triggers/source", "unchanged workflows/build", "unchanged resources/tools/check.sh"}) || again.ETag != imported.ETag {
		t.Fatalf("second import = %+v", again)
	}
	// The draft version it was read with is now stale.
	importFolder(t, s, "test-operator", draft, draft.ETag, archive, http.StatusConflict)

	draftAction(t, s, api.DefinitionsDraft{DefinitionsDraftSummary: api.DefinitionsDraftSummary{ID: draft.ID, ETag: imported.ETag}}, "validate", http.StatusOK)
	draftAction(t, s, api.DefinitionsDraft{DefinitionsDraftSummary: api.DefinitionsDraftSummary{ID: draft.ID, ETag: imported.ETag}}, "publish", http.StatusOK)
	definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/workflows/build", nil, http.StatusOK)
	definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/triggers/source", nil, http.StatusOK)
	content = definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/versions/1/assets/objects/"+key64("tools/check.sh"), nil, http.StatusOK)
	if string(content) != importedFolder["project/assets/tools/check.sh"] {
		t.Fatalf("version asset content = %q", content)
	}
}

// draftEditor may edit drafts but not the global files.
type draftEditor struct{ testOperatorAuthenticator }

func (e draftEditor) Identify(ctx context.Context, token, origin string) (access.Caller, error) {
	if token == "draft-editor" {
		return access.Caller{Grants: []access.Grant{{Permissions: []access.Permission{access.DefinitionsDraftsCreate, access.DefinitionsDraftsGet, access.DefinitionsDraftsUpdate}}}, Proof: access.ByServiceToken, Origin: origin}, nil
	}
	return e.testOperatorAuthenticator.Identify(ctx, token, origin)
}

func TestDefinitionsImport_AssetsGoToTheDraft(t *testing.T) {
	s := definitionServer(t, func(options *api.Options) { options.Authenticator = draftEditor{} })
	draft := createDraft(t, s)
	imported := importFolder(t, s, "draft-editor", draft, draft.ETag, zipFolder(t, importedFolder), http.StatusOK)
	if !slices.Contains(made(imported.Changes), "created resources/tools/check.sh") {
		t.Fatalf("summary = %+v", imported)
	}
	definitionRequest(t, s, http.MethodGet, "/api/v1/files/"+key64("tools/check.sh"), nil, http.StatusNotFound)
	definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/drafts/"+draft.ID+"/assets/objects/"+key64("tools/check.sh"), nil, http.StatusOK)
}

func TestDefinitionsImport_ExampleFoldersPublish(t *testing.T) {
	for folder, example := range map[string]struct{ secrets, parameters, changes []string }{
		"definitions": {
			changes: []string{"created triggers/demo-source", "created workflows/review", "created resources/skills/review/SKILL.md"},
		},
		"first-workflows/gitea": {
			secrets: []string{"anthropic-api-key", "gitea-token", "gitea-hook"},
			changes: []string{"created triggers/gitea", "created workflows/review"},
		},
		"first-workflows/github": {
			secrets: []string{"anthropic-api-key", "github-token", "github-hook"},
			changes: []string{"created triggers/github", "created workflows/review"},
		},
		"first-workflows/gitlab": {
			secrets: []string{"anthropic-api-key", "gitlab-token", "gitlab-hook"},
			changes: []string{"created triggers/gitlab", "created workflows/review"},
		},
		"first-workflows/ordos-board": {
			secrets:    []string{"anthropic-api-key"},
			parameters: []string{"ordos-board-url", "ordos-board-ca"},
			changes:    []string{"created triggers/ordos-board", "created workflows/questions"},
		},
	} {
		t.Run(folder, func(t *testing.T) {
			s := definitionServer(t)
			secrets := map[string]string{}
			for _, name := range example.secrets {
				secrets[name] = "synthetic-" + name
			}
			putTestSecrets(t, s, secrets)
			for _, name := range example.parameters {
				if err := s.vault.PutParameter(t.Context(), name, "value", "operator", true); err != nil {
					t.Fatal(err)
				}
			}
			draft := createDraft(t, s)
			imported := importFolder(t, s, "test-operator", draft, draft.ETag, zipFolder(t, readExample(t, folder)), http.StatusOK)
			if got := made(imported.Changes); !slices.Equal(got, example.changes) {
				t.Fatalf("summary = %+v", imported)
			}
			published := api.DefinitionsDraft{DefinitionsDraftSummary: api.DefinitionsDraftSummary{ID: draft.ID, ETag: imported.ETag}}
			draftAction(t, s, published, "validate", http.StatusOK)
			draftAction(t, s, published, "publish", http.StatusOK)
		})
	}
}

func readExample(t *testing.T, folder string) map[string]string {
	t.Helper()
	root := filepath.Join("../../examples", folder)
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

func TestImportRollbackIncludesReplacedAndPrunedAssets(t *testing.T) {
	s := definitionServer(t)
	draft := createDraft(t, s)
	putDraftAsset(t, s, draft, "tools/check.sh", "original")
	putDraftAsset(t, s, draft, "keep", "untouched")
	path := "/api/v1/definitions/drafts/" + draft.ID
	draft = readJSON[api.DefinitionsDraft](t, s, path)
	recoverySQL(t, s.database, `CREATE TRIGGER refuse_import BEFORE UPDATE ON ordos_definitions_drafts BEGIN SELECT RAISE(ABORT,'save unavailable'); END`)
	folder := maps.Clone(importedFolder)
	folder["project/assets/added"] = "new"
	rawRequest(t, s, http.MethodPost, path+":import?prune=true&etag="+draft.ETag+"&assetsETag="+draft.AssetsETag, "application/zip", zipFolder(t, folder), http.StatusInternalServerError)
	after := readJSON[api.DefinitionsDraft](t, s, path)
	if after.ETag != draft.ETag || after.AssetsETag != draft.AssetsETag {
		t.Fatal("failed save changed the draft or its files")
	}
	for key, want := range map[string]string{"tools/check.sh": "original", "keep": "untouched"} {
		if got := definitionRequest(t, s, http.MethodGet, path+"/assets/objects/"+key64(key), nil, 200); string(got) != want {
			t.Fatalf("%s = %s", key, got)
		}
	}
}

func TestImportRefusesStaleAssetSnapshot(t *testing.T) {
	s := definitionServer(t)
	draft := createDraft(t, s)
	putDraftAsset(t, s, draft, "tools/check.sh", "other edit")
	importFolder(t, s, "test-operator", draft, draft.ETag, zipFolder(t, importedFolder), 409)
	if got := definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/drafts/"+draft.ID+"/assets/objects/"+key64("tools/check.sh"), nil, 200); string(got) != "other edit" {
		t.Fatal("overwrote concurrent edit")
	}
}
