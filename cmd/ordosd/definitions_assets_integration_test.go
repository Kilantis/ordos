//go:build integration

package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

func rawRequest(t *testing.T, s *server, method, path, contentType string, body []byte, status int, headers ...string) []byte {
	t.Helper()
	return rawRequestAs(t, s, "test-operator", method, path, contentType, body, status, headers...)
}

func rawRequestAs(t *testing.T, s *server, token, method, path, contentType string, body []byte, status int, headers ...string) []byte {
	t.Helper()
	request := httptest.NewRequest(method, path, bytes.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	for _, header := range headers {
		name, value, _ := strings.Cut(header, ": ")
		request.Header.Set(name, value)
	}
	response := httptest.NewRecorder()
	s.api.ServeHTTP(response, request)
	if response.Code != status {
		t.Fatalf("%s %s = %d, want %d: %s", method, path, response.Code, status, response.Body.String())
	}
	return response.Body.Bytes()
}

func listedKeys(t *testing.T, data []byte) []string {
	t.Helper()
	var page objects.Page
	if err := json.Unmarshal(data, &page); err != nil {
		t.Fatal(err)
	}
	keys := []string{}
	for _, item := range page.Items {
		keys = append(keys, item.Key)
	}
	return keys
}

// Assets travel with the definitions: the draft holds its own, publication
// gives them to the version, a job of a run of that version reads them as its
// resources, and export and import carry them both ways.
func TestDefinitionsAssets_TravelWithTheVersion(t *testing.T) {
	s := definitionServer(t)
	draft := createDraft(t, s)
	draftAssets := "/api/v1/definitions/drafts/" + draft.ID + "/assets/objects"
	rawRequest(t, s, http.MethodPut, draftAssets+"/"+key64("skills/SKILL.md"), "application/octet-stream", []byte("# Skill v1"), http.StatusCreated, newFile)
	for _, key := range []string{"../project.yaml", "/root", "a//b", `..\outside`} {
		rawRequest(t, s, "PUT", draftAssets+"/"+key64(key), "application/octet-stream", []byte("x"), 400, newFile)
		rawRequest(t, s, "POST", draftAssets+"/"+key64("skills/SKILL.md")+":rename", "application/json", []byte(`{"key":`+strconv.Quote(key)+"}"), 400)
	}
	spec := api.WorkflowSpec{
		Description: "Builds.\nThen reports.",
		Steps:       []api.WorkflowStep{{Name: "compile", Jobs: []string{"build"}}},
		Jobs:        map[string]api.WorkflowJob{"build": {Image: "alpine", Commands: []definitions.Command{{Run: new("true")}}}},
	}
	draft.Definitions.Workflows["build"] = spec
	draft.Definitions.Variables = map[string]definitions.Variable{"channel": definitions.Plain("#builds"), "notes": definitions.Plain("first line\nsecond line")}
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusOK)

	var history api.DefinitionsVersionPage
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/versions?limit=1", nil, http.StatusOK), &history); err != nil {
		t.Fatal(err)
	}
	version := history.Items[0].Version
	versionAssets := "/api/v1/definitions/versions/" + strconv.FormatInt(version, 10) + "/assets/objects"
	if keys := listedKeys(t, definitionRequest(t, s, http.MethodGet, versionAssets, nil, http.StatusOK)); len(keys) != 1 || keys[0] != "skills/SKILL.md" {
		t.Fatalf("version assets = %v", keys)
	}
	if got := rawRequest(t, s, http.MethodGet, versionAssets+"/"+key64("skills/SKILL.md"), "", nil, http.StatusOK); string(got) != "# Skill v1" {
		t.Fatalf("version asset = %q", got)
	}
	rawRequest(t, s, http.MethodPut, versionAssets+"/"+key64("skills/SKILL.md"), "application/octet-stream", []byte("changed"), http.StatusMethodNotAllowed)
	rawRequest(t, s, http.MethodGet, draftAssets, "", nil, http.StatusNotFound)

	run, err := s.engine.CreateRun(t.Context(), workflow.RunRequest{WorkflowID: "build", Element: workflow.Element{Type: "repo", ID: "one"}})
	if err != nil {
		t.Fatal(err)
	}
	job := startAttempt(t, s, run, "compile", 1, "build", objects.Access{})
	if got := job.want(http.StatusOK, http.MethodGet, "/resources/"+key64("skills/SKILL.md"), ""); string(got) != "# Skill v1" {
		t.Fatalf("the job reads %q", got)
	}
	if keys := listedKeys(t, job.want(http.StatusOK, http.MethodGet, "/resources", "")); len(keys) != 1 {
		t.Fatalf("the job lists %v", keys)
	}
	job.want(http.StatusMethodNotAllowed, http.MethodPut, "/resources/"+key64("skills/SKILL.md"), "changed", anyVersion)

	// A new draft starts with the version's assets; changing them leaves the
	// version and the run unchanged until the next publication.
	draft = createDraft(t, s)
	draftAssets = "/api/v1/definitions/drafts/" + draft.ID + "/assets/objects"
	if keys := listedKeys(t, definitionRequest(t, s, http.MethodGet, draftAssets, nil, http.StatusOK)); len(keys) != 1 || keys[0] != "skills/SKILL.md" {
		t.Fatalf("new draft assets = %v", keys)
	}
	rawRequest(t, s, http.MethodPut, draftAssets+"/"+key64("skills/SKILL.md"), "application/octet-stream", []byte("# Skill v2"), http.StatusOK, anyVersion)
	if got := rawRequest(t, s, http.MethodGet, versionAssets+"/"+key64("skills/SKILL.md"), "", nil, http.StatusOK); string(got) != "# Skill v1" {
		t.Fatalf("version asset after a draft edit = %q", got)
	}

	// Restoring the version brings its assets back into the draft.
	var restored api.DefinitionsDraft
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodPost, "/api/v1/definitions/drafts/"+draft.ID+":restore", map[string]any{"version": version, "etag": draft.ETag}, http.StatusOK), &restored); err != nil {
		t.Fatal(err)
	}
	if got := rawRequest(t, s, http.MethodGet, draftAssets+"/"+key64("skills/SKILL.md"), "", nil, http.StatusOK); string(got) != "# Skill v1" || restored.Revision != draft.Revision+1 {
		t.Fatalf("restored draft asset = %q at revision %d", got, restored.Revision)
	}

	// The export is a project folder that imports back to the same content.
	exported := rawRequest(t, s, http.MethodGet, "/api/v1/definitions/versions/"+strconv.FormatInt(version, 10)+":export", "", nil, http.StatusOK)
	files := map[string]string{}
	archive, err := zip.NewReader(bytes.NewReader(exported), int64(len(exported)))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range archive.File {
		reader, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(reader)
		reader.Close()
		if err != nil {
			t.Fatal(err)
		}
		files[file.Name] = string(data)
	}
	if files["assets/skills/SKILL.md"] != "# Skill v1" || !strings.Contains(files["workflows/build/workflow.yaml"], "description: |-") || !strings.Contains(files["variables.yaml"], "channel: '#builds'") {
		t.Fatalf("exported files = %v", files)
	}
	rawRequest(t, s, http.MethodDelete, draftAssets+"/"+key64("skills/SKILL.md"), "", nil, http.StatusNoContent, anyVersion)
	delete(restored.Definitions.Workflows, "build")
	restored.Definitions.Variables = nil
	restored = saveDraft(t, s, restored)
	var imported api.DraftImport
	if err := json.Unmarshal(rawRequest(t, s, http.MethodPost, "/api/v1/definitions/drafts/"+draft.ID+":import?etag="+restored.ETag, "application/zip", exported, http.StatusOK), &imported); err != nil {
		t.Fatal(err)
	}
	if got := made(imported.Changes); !slices.Equal(got, []string{"created variables/channel", "created variables/notes", "created workflows/build", "created resources/skills/SKILL.md"}) {
		t.Fatalf("import of the export = %+v", imported)
	}
	var after api.DefinitionsDraft
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/drafts/"+draft.ID, nil, http.StatusOK), &after); err != nil {
		t.Fatal(err)
	}
	if got := after.Definitions.Workflows["build"]; got.Description != spec.Description || len(got.Steps) != 1 {
		t.Fatalf("imported workflow = %+v", got)
	}
	if got := after.Definitions.Variables; got["channel"].Value != "#builds" || got["notes"].Value != "first line\nsecond line" {
		t.Fatalf("imported variables = %v", got)
	}
	if got := rawRequest(t, s, http.MethodGet, draftAssets+"/"+key64("skills/SKILL.md"), "", nil, http.StatusOK); string(got) != "# Skill v1" {
		t.Fatalf("imported draft asset = %q", got)
	}

	// The assets alone, under a prefix, import back without touching the
	// definitions.
	rawRequest(t, s, http.MethodPut, draftAssets+"/"+key64("notes.md"), "application/octet-stream", []byte("notes"), http.StatusCreated, newFile)
	assetsOnly := rawRequest(t, s, http.MethodGet, "/api/v1/definitions/drafts/"+draft.ID+":export?assetsOnly=true&prefix=skills/", "", nil, http.StatusOK)
	archive, err = zip.NewReader(bytes.NewReader(assetsOnly), int64(len(assetsOnly)))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, file := range archive.File {
		names = append(names, file.Name)
	}
	if len(names) != 1 || names[0] != "assets/skills/SKILL.md" {
		t.Fatalf("assets-only export = %v, want the skill alone", names)
	}
	rawRequest(t, s, http.MethodGet, "/api/v1/definitions/drafts/"+draft.ID+":export?prefix=skills/", "", nil, http.StatusBadRequest)
	rawRequest(t, s, http.MethodDelete, draftAssets+"/"+key64("skills/SKILL.md"), "", nil, http.StatusNoContent, anyVersion)
	imported = api.DraftImport{}
	if err := json.Unmarshal(rawRequest(t, s, http.MethodPost, "/api/v1/definitions/drafts/"+draft.ID+":import?etag="+after.ETag, "application/zip", assetsOnly, http.StatusOK), &imported); err != nil {
		t.Fatal(err)
	}
	if got := made(imported.Changes); !slices.Equal(got, []string{"created resources/skills/SKILL.md"}) {
		t.Fatalf("import of the assets alone = %+v", imported)
	}
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/drafts/"+draft.ID, nil, http.StatusOK), &after); err != nil {
		t.Fatal(err)
	}
	if _, kept := after.Definitions.Workflows["build"]; !kept {
		t.Fatal("importing the assets alone removed a workflow")
	}
}

func TestDefinitionsAssets_ExportImportPreservesExecutableBits(t *testing.T) {
	s := definitionServer(t)
	source := createDraft(t, s)
	assetPath := "/api/v1/definitions/drafts/" + source.ID + "/assets/objects"
	rawRequest(t, s, http.MethodPut, assetPath+"/"+key64("scripts/build.sh")+"?mode=489", "application/octet-stream", []byte("#!/bin/sh\nexit 0\n"), http.StatusCreated, newFile) // 0751
	exported := rawRequest(t, s, http.MethodGet, "/api/v1/definitions/drafts/"+source.ID+":export", "", nil, http.StatusOK)
	target := createDraft(t, s)
	rawRequest(t, s, http.MethodPost, "/api/v1/definitions/drafts/"+target.ID+":import?etag="+target.ETag, "application/zip", exported, http.StatusOK)
	var page struct {
		Items []objects.Object `json:"items"`
	}
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/drafts/"+target.ID+"/assets/objects", nil, http.StatusOK), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].Mode != 0o755 {
		t.Fatalf("imported assets = %+v, want executable mode 0755", page.Items)
	}
}
