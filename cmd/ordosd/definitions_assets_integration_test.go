//go:build integration

package main

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

func rawRequest(t *testing.T, s *server, method, path, contentType string, body []byte, status int) []byte {
	t.Helper()
	request := httptest.NewRequest(method, path, bytes.NewReader(body))
	request.Header.Set("Authorization", "Bearer test-operator")
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	response := httptest.NewRecorder()
	s.api.ServeHTTP(response, request)
	if response.Code != status {
		t.Fatalf("%s %s = %d, want %d: %s", method, path, response.Code, status, response.Body.String())
	}
	return response.Body.Bytes()
}

func objectKey(key string) string { return base64.RawURLEncoding.EncodeToString([]byte(key)) }

// runAttempt starts a running job of run with the given access.
func runAttempt(t *testing.T, s *server, run workflow.Run, name string, permissions objects.Access) access.Job {
	t.Helper()
	job := definitions.Job{Image: "alpine", Commands: []definitions.Command{{Run: new("true")}}, Access: permissions}
	attempt := workflow.JobRun[definitions.Job]{ID: "attempt-" + name, Spec: workflow.JobRunSpec[definitions.Job]{RunID: run.ID, WorkflowID: run.Spec.WorkflowID, StepName: "compile", StepEntry: 1, JobName: name, Attempt: 1, Element: run.Spec.Element, Job: job}, Status: workflow.JobRunStatus{State: workflow.JobRunRunning, StateSince: time.Now().UTC()}}
	if err := s.workflows.CreateJobRuns(t.Context(), []workflow.JobRun[definitions.Job]{attempt}); err != nil {
		t.Fatal(err)
	}
	return access.Job{Execution: attempt.ID, Run: run.ID, Element: run.Spec.Element.String(), Step: "compile", Name: name}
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
// gives them to the version, a job of a run of that version reads them under
// workflow/assets/ beside its workflow's stored objects, and export and
// import carry them both ways.
func TestDefinitionsAssets_TravelWithTheVersion(t *testing.T) {
	s := definitionServer(t)
	draft := createDraft(t, s)
	draftAssets := "/api/v1/definitions/drafts/" + draft.ID + "/assets/objects"
	rawRequest(t, s, http.MethodPut, draftAssets+"/"+objectKey("skills/SKILL.md")+"?allowMissing=true", "application/octet-stream", []byte("# Skill v1"), http.StatusOK)
	spec := api.WorkflowSpec{
		Description: "Builds.\nThen reports.",
		Steps:       []api.WorkflowStep{{Name: "compile", Jobs: []string{"build"}}},
		Jobs:        map[string]api.WorkflowJob{"build": {Image: "alpine", Commands: []definitions.Command{{Run: new("true")}}}},
	}
	draft.Definitions.Workflows["build"] = spec
	draft.Definitions.Variables = map[string]string{"channel": "#builds", "notes": "first line\nsecond line"}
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
	if got := rawRequest(t, s, http.MethodGet, versionAssets+"/"+objectKey("skills/SKILL.md"), "", nil, http.StatusOK); string(got) != "# Skill v1" {
		t.Fatalf("version asset = %q", got)
	}
	rawRequest(t, s, http.MethodPut, versionAssets+"/"+objectKey("skills/SKILL.md"), "application/octet-stream", []byte("changed"), http.StatusMethodNotAllowed)
	rawRequest(t, s, http.MethodGet, draftAssets, "", nil, http.StatusNotFound)

	run, err := s.engine.CreateRun(t.Context(), workflow.RunRequest{WorkflowID: "build", Element: workflow.Element{Type: "repo", ID: "one"}})
	if err != nil {
		t.Fatal(err)
	}
	readWrite := objects.Access{Read: objects.ReadAccess{Objects: []objects.Scope{objects.Workflow, objects.Assets}}, Write: objects.WriteAccess{Objects: []objects.Scope{objects.Workflow}}}
	job := runAttempt(t, s, run, "with-workflow", readWrite)
	port := &objectsPort{server: s}
	// The shared assets are read as they are, with no copy for the run.
	rawRequest(t, s, http.MethodPut, "/api/v1/assets/objects/"+objectKey("house/rules.md")+"?allowMissing=true", "application/octet-stream", []byte("rules"), http.StatusOK)
	shared, err := port.OpenObjects(t.Context(), access.Caller{}, &job, api.ObjectTarget{Scope: objects.Assets}, false)
	if err != nil || shared.Namespace != "assets" {
		t.Fatalf("shared assets session = %+v, %v", shared, err)
	}
	stored, err := port.OpenObjects(t.Context(), access.Caller{}, &job, api.ObjectTarget{Scope: objects.Workflow}, true)
	if err != nil {
		t.Fatal(err)
	}
	asset := objects.Address{Namespace: stored.Namespace, Key: "assets/skills/SKILL.md"}
	body, object, err := stored.Objects.Open(t.Context(), asset, "", objects.Range{Length: -1})
	if err != nil {
		t.Fatalf("workflow/assets/skills/SKILL.md: %v", err)
	}
	content, _ := io.ReadAll(body)
	body.Close()
	if string(content) != "# Skill v1" || object.Key != "assets/skills/SKILL.md" {
		t.Fatalf("version asset read by the job = %q as %s", content, object.Key)
	}
	if _, err := stored.Objects.Put(t.Context(), asset, objects.Object{Kind: objects.File, Mode: 0o644}, strings.NewReader("x"), 1, objects.Condition{Force: true}); !errors.Is(err, objects.ErrReadOnly) {
		t.Fatalf("writing workflow/assets: %v", err)
	}
	notes := objects.Address{Namespace: stored.Namespace, Key: "notes/learned.md"}
	if _, err := stored.Objects.Put(t.Context(), notes, objects.Object{Kind: objects.File, Mode: 0o644}, strings.NewReader("kept"), 4, objects.Condition{}); err != nil {
		t.Fatal(err)
	}
	grouped, err := stored.Objects.List(t.Context(), stored.Namespace, objects.ListOptions{Delimiter: "/", Limit: 50})
	if err != nil || !slices.Equal(grouped.Prefixes, []string{"assets/", "notes/"}) {
		t.Fatalf("grouped listing = %+v, %v", grouped, err)
	}
	var everything []string
	options := objects.ListOptions{Limit: 50}
	for {
		page, err := stored.Objects.List(t.Context(), stored.Namespace, options)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range page.Items {
			everything = append(everything, item.Key)
		}
		if page.Next == "" {
			break
		}
		options.Cursor = page.Next
	}
	if !slices.Equal(everything, []string{"notes/learned.md", "assets/skills/SKILL.md"}) {
		t.Fatalf("whole listing = %v", everything)
	}
	// The stored objects outlive the run: the operator reads them by workflow.
	if got := rawRequest(t, s, http.MethodGet, "/api/v1/workflows/build/objects/"+objectKey("notes/learned.md"), "", nil, http.StatusOK); string(got) != "kept" {
		t.Fatalf("operator read of the workflow's objects = %q", got)
	}
	rawRequest(t, s, http.MethodPut, "/api/v1/workflows/build/objects/"+objectKey("assets/x")+"?allowMissing=true", "application/octet-stream", []byte("x"), http.StatusForbidden)
	// The workflow scope is declared like any other.
	undeclared := runAttempt(t, s, run, "without-workflow", objects.Access{})
	if _, err := port.OpenObjects(t.Context(), access.Caller{}, &undeclared, api.ObjectTarget{Scope: objects.Workflow}, false); err == nil {
		t.Fatal("a job read the workflow scope without declaring it")
	}

	// A new draft starts with the version's assets; changing them leaves the
	// version and the run unchanged until the next publication.
	draft = createDraft(t, s)
	draftAssets = "/api/v1/definitions/drafts/" + draft.ID + "/assets/objects"
	if keys := listedKeys(t, definitionRequest(t, s, http.MethodGet, draftAssets, nil, http.StatusOK)); len(keys) != 1 || keys[0] != "skills/SKILL.md" {
		t.Fatalf("new draft assets = %v", keys)
	}
	rawRequest(t, s, http.MethodPut, draftAssets+"/"+objectKey("skills/SKILL.md")+"?force=true", "application/octet-stream", []byte("# Skill v2"), http.StatusOK)
	if got := rawRequest(t, s, http.MethodGet, versionAssets+"/"+objectKey("skills/SKILL.md"), "", nil, http.StatusOK); string(got) != "# Skill v1" {
		t.Fatalf("version asset after a draft edit = %q", got)
	}

	// Restoring the version brings its assets back into the draft.
	var restored api.DefinitionsDraft
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodPost, "/api/v1/definitions/drafts/"+draft.ID+":restore", map[string]any{"version": version, "etag": draft.ETag}, http.StatusOK), &restored); err != nil {
		t.Fatal(err)
	}
	if got := rawRequest(t, s, http.MethodGet, draftAssets+"/"+objectKey("skills/SKILL.md"), "", nil, http.StatusOK); string(got) != "# Skill v1" || restored.Revision != draft.Revision+1 {
		t.Fatalf("restored draft asset = %q at revision %d", got, restored.Revision)
	}

	// The export is a definitions folder that imports back to the same content.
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
	rawRequest(t, s, http.MethodDelete, draftAssets+"/"+objectKey("skills/SKILL.md")+"?force=true", "", nil, http.StatusNoContent)
	delete(restored.Definitions.Workflows, "build")
	restored.Definitions.Variables = nil
	restored = saveDraft(t, s, restored)
	var imported api.DraftImport
	if err := json.Unmarshal(rawRequest(t, s, http.MethodPost, "/api/v1/definitions/drafts/"+draft.ID+":import?etag="+restored.ETag, "application/zip", exported, http.StatusOK), &imported); err != nil {
		t.Fatal(err)
	}
	if len(imported.Workflows.Created) != 1 || len(imported.Variables.Created) != 2 || len(imported.Assets) != 1 {
		t.Fatalf("import of the export = %+v", imported)
	}
	var after api.DefinitionsDraft
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/drafts/"+draft.ID, nil, http.StatusOK), &after); err != nil {
		t.Fatal(err)
	}
	if got := after.Definitions.Workflows["build"]; got.Description != spec.Description || len(got.Steps) != 1 {
		t.Fatalf("imported workflow = %+v", got)
	}
	if got := after.Definitions.Variables; got["channel"] != "#builds" || got["notes"] != "first line\nsecond line" {
		t.Fatalf("imported variables = %v", got)
	}
	if got := rawRequest(t, s, http.MethodGet, draftAssets+"/"+objectKey("skills/SKILL.md"), "", nil, http.StatusOK); string(got) != "# Skill v1" {
		t.Fatalf("imported draft asset = %q", got)
	}

	// The assets alone, under a prefix, import back without touching the
	// definitions.
	rawRequest(t, s, http.MethodPut, draftAssets+"/"+objectKey("notes.md")+"?allowMissing=true", "application/octet-stream", []byte("notes"), http.StatusOK)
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
	rawRequest(t, s, http.MethodDelete, draftAssets+"/"+objectKey("skills/SKILL.md")+"?force=true", "", nil, http.StatusNoContent)
	imported = api.DraftImport{}
	if err := json.Unmarshal(rawRequest(t, s, http.MethodPost, "/api/v1/definitions/drafts/"+draft.ID+":import?etag="+after.ETag, "application/zip", assetsOnly, http.StatusOK), &imported); err != nil {
		t.Fatal(err)
	}
	if len(imported.Assets) != 1 {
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
	rawRequest(t, s, http.MethodPut, assetPath+"/"+objectKey("scripts/build.sh")+"?allowMissing=true&mode=489", "application/octet-stream", []byte("#!/bin/sh\nexit 0\n"), http.StatusOK) // 0751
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
