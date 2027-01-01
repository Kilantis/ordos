//go:build integration

package main

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/objects"
	objectstore "code.kilantis.com/ordos/internal/objects/store"
)

func createNamedDraft(t *testing.T, s *server, creation api.DraftCreation) api.DefinitionsDraft {
	t.Helper()
	var draft api.DefinitionsDraft
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodPost, "/api/v1/definitions/drafts", creation, http.StatusCreated), &draft); err != nil {
		t.Fatal(err)
	}
	return draft
}

func putDraftAsset(t *testing.T, s *server, draft api.DefinitionsDraft, key, content string) {
	t.Helper()
	address := objects.Address{Namespace: draftAssetsNamespace(draft.ID), Key: key}
	if _, err := s.objects.Put(t.Context(), address, objects.Object{Kind: objects.File, Mode: 0o644}, strings.NewReader(content), int64(len(content)), objectstore.PutOptions{}); err != nil {
		t.Fatal(err)
	}
}

func versionAsset(t *testing.T, s *server, version int64, key string) string {
	t.Helper()
	return string(rawRequest(t, s, http.MethodGet, "/api/v1/definitions/versions/"+strconv.FormatInt(version, 10)+"/assets/objects/"+key64(key), "", nil, http.StatusOK))
}

func currentVersion(t *testing.T, s *server) int64 {
	t.Helper()
	history := readJSON[api.DefinitionsVersionPage](t, s, "/api/v1/definitions/versions?limit=1")
	return history.Items[0].Version
}

// Two drafts start from the same version. The first is published; the
// second is refused until it is updated, which merges both and lists the
// asset both changed as a conflict to settle. A draft from an old version
// can also be published as it is.
func TestDefinitionsDrafts_RunInParallelAndUpdate(t *testing.T) {
	s := definitionServer(t)
	build := api.WorkflowSpec{
		Steps: []api.WorkflowStep{{Name: "compile", Jobs: []string{"compile"}}},
		Jobs:  map[string]api.WorkflowJob{"compile": {Image: "alpine", Commands: []definitions.Command{{Run: new("true")}}}},
	}
	first := createDraft(t, s)
	first.Definitions.Workflows["build"] = build
	first = saveDraft(t, s, first)
	putDraftAsset(t, s, first, "shared.md", "v1")
	draftAction(t, s, first, "publish", http.StatusOK)
	one := currentVersion(t, s)

	alpha := createNamedDraft(t, s, api.DraftCreation{Name: "alpha"})
	beta := createNamedDraft(t, s, api.DraftCreation{Name: "beta", From: one})
	if alpha.BaseVersion != one || beta.BaseVersion != one || alpha.Name != "alpha" {
		t.Fatalf("created drafts = %+v and %+v", alpha.DefinitionsDraftSummary, beta.DefinitionsDraftSummary)
	}
	definitionRequest(t, s, http.MethodPost, "/api/v1/definitions/drafts", api.DraftCreation{Name: " padded"}, http.StatusBadRequest)
	definitionRequest(t, s, http.MethodPost, "/api/v1/definitions/drafts", api.DraftCreation{From: 99}, http.StatusNotFound)

	edited := build
	edited.Description = "Builds the project."
	alpha.Definitions.Workflows["build"] = edited
	alpha = saveDraft(t, s, alpha)
	putDraftAsset(t, s, alpha, "shared.md", "alpha")
	putDraftAsset(t, s, alpha, "notes.md", "notes")

	prioritized := build
	prioritized.Priority = 5
	beta.Definitions.Workflows["build"] = prioritized
	beta.Definitions.Workflows["deploy"] = build
	beta = saveDraft(t, s, beta)
	putDraftAsset(t, s, beta, "shared.md", "beta")

	list := readJSON[api.DefinitionsDraftList](t, s, "/api/v1/definitions/drafts")
	if len(list.Items) != 2 || list.Items[0].ID != beta.ID || list.Items[0].Changes == nil || *list.Items[0].Changes != 2 {
		t.Fatalf("drafts = %+v", list.Items)
	}

	draftAction(t, s, alpha, "publish", http.StatusOK)
	two := currentVersion(t, s)
	body := definitionRequest(t, s, http.MethodPost, "/api/v1/definitions/drafts/"+beta.ID+":publish?etag="+beta.ETag, api.DraftPublication{}, http.StatusConflict)
	var behind api.Failure
	if err := json.Unmarshal(body, &behind); err != nil || behind.Args["baseVersion"] != strconv.FormatInt(one, 10) || behind.Args["currentVersion"] != strconv.FormatInt(two, 10) {
		t.Fatalf("behind publication = %s", body)
	}

	update := "/api/v1/definitions/drafts/" + beta.ID + ":rebase"
	body = definitionRequest(t, s, http.MethodPost, update, api.DraftRebase{ETag: beta.ETag}, http.StatusConflict)
	var refused api.Failure
	if err := json.Unmarshal(body, &refused); err != nil || len(refused.Details) != 1 || refused.Details[0].Type != api.OfMergeConflicts {
		t.Fatalf("update with conflicts = %s", body)
	}
	conflicts := refused.Details[0].Conflicts
	if len(conflicts) != 1 || api.PathKey(conflicts[0].Path) != `["assets","shared.md"]` {
		t.Fatalf("conflicts = %+v", conflicts)
	}
	if again := readJSON[api.DefinitionsDraft](t, s, "/api/v1/definitions/drafts/"+beta.ID); again.Revision != beta.Revision || again.BaseVersion != one {
		t.Fatalf("a refused update changed the draft: %+v", again.DefinitionsDraftSummary)
	}
	pathBeta := "/api/v1/definitions/drafts/" + beta.ID
	reviewed := readJSON[api.DefinitionsDraft](t, s, pathBeta)
	resolution := api.DraftRebase{
		ETag: reviewed.ETag, AssetsETag: reviewed.AssetsETag,
		Resolutions: []api.MergeResolution{{Path: conflicts[0].Path, Take: "theirs"}},
	}
	putDraftAsset(t, s, beta, "shared.md", "later edit")
	definitionRequest(t, s, http.MethodPost, update, resolution, http.StatusConflict)

	resolution.AssetsETag = readJSON[api.DefinitionsDraft](t, s, pathBeta).AssetsETag
	var updated api.DefinitionsDraft
	body = definitionRequest(t, s, http.MethodPost, update, resolution, http.StatusOK)
	if err := json.Unmarshal(body, &updated); err != nil {
		t.Fatal(err)
	}
	merged := updated.Definitions.Workflows["build"]
	if updated.BaseVersion != two || merged.Description != "Builds the project." || merged.Priority != 5 || len(updated.Definitions.Workflows) != 2 {
		t.Fatalf("updated draft = %+v %+v", updated.DefinitionsDraftSummary, updated.Definitions.Workflows)
	}
	draftAction(t, s, updated, "publish", http.StatusOK)
	three := currentVersion(t, s)
	if got := versionAsset(t, s, three, "shared.md"); got != "alpha" {
		t.Fatalf("shared.md in version %d = %q, want the version's", three, got)
	}
	if got := versionAsset(t, s, three, "notes.md"); got != "notes" {
		t.Fatalf("notes.md in version %d = %q, want the file the update took", three, got)
	}

	// A draft from the first version, published as it is, brings it back.
	back := createNamedDraft(t, s, api.DraftCreation{Name: "back", From: one})
	path := "/api/v1/definitions/drafts/" + back.ID
	publish := path + ":publish?etag=" + back.ETag
	definitionRequest(t, s, http.MethodPost, publish, api.DraftPublication{AssetsETag: back.AssetsETag}, http.StatusConflict)
	seen := readJSON[api.DefinitionsDraft](t, s, path)
	putDraftAsset(t, s, back, "late.md", "saved after review")
	definitionRequest(t, s, http.MethodPost, publish, api.DraftPublication{AsIs: true, AssetsETag: seen.AssetsETag}, http.StatusConflict)
	if currentVersion(t, s) != three || readJSON[api.DefinitionsDraft](t, s, path).AssetsETag == seen.AssetsETag {
		t.Fatal("refused publication changed the current version or lost the late asset")
	}
	definitionRequest(t, s, http.MethodPost, publish, api.DraftPublication{AsIs: true, AssetsETag: readJSON[api.DefinitionsDraft](t, s, path).AssetsETag}, http.StatusOK)
	four := currentVersion(t, s)
	version := readJSON[api.DefinitionsVersion](t, s, "/api/v1/definitions/versions/"+strconv.FormatInt(four, 10))
	if restored := version.Workflows["build"]; restored.Description != "Workflow of a test." || restored.Priority != 0 || len(version.Workflows) != 1 {
		t.Fatalf("version %d = %+v", four, version.Workflows)
	}
	if got := versionAsset(t, s, four, "shared.md"); got != "v1" {
		t.Fatalf("shared.md in version %d = %q, want version %d's", four, got, one)
	}
}

// An empty draft has no definitions, no assets and no starting version, so
// publishing it needs a choice once a version exists.
func TestDefinitionsDrafts_StartEmpty(t *testing.T) {
	s := definitionServer(t)
	first := createDraft(t, s)
	first.Definitions.Workflows["build"] = api.WorkflowSpec{
		Steps: []api.WorkflowStep{{Name: "compile", Jobs: []string{"compile"}}},
		Jobs:  map[string]api.WorkflowJob{"compile": {Image: "alpine", Commands: []definitions.Command{{Run: new("true")}}}},
	}
	first = saveDraft(t, s, first)
	putDraftAsset(t, s, first, "shared.md", "v1")
	draftAction(t, s, first, "publish", http.StatusOK)

	empty := createNamedDraft(t, s, api.DraftCreation{Name: "blank", Empty: true})
	if empty.BaseVersion != 0 || len(empty.Definitions.Workflows) != 0 || len(empty.Definitions.Triggers) != 0 {
		t.Fatalf("empty draft = %+v %+v", empty.DefinitionsDraftSummary, empty.Definitions)
	}
	assets := readJSON[objects.Page](t, s, "/api/v1/definitions/drafts/"+empty.ID+"/assets/objects?orderBy=size")
	if len(assets.Items) != 0 {
		t.Fatalf("empty draft assets = %+v", assets.Items)
	}
	definitionRequest(t, s, http.MethodPost, "/api/v1/definitions/drafts", api.DraftCreation{Empty: true, From: 1}, http.StatusBadRequest)
	definitionRequest(t, s, http.MethodPost, "/api/v1/definitions/drafts/"+empty.ID+":publish?etag="+empty.ETag, api.DraftPublication{}, http.StatusConflict)
}

func TestDefinitionsDrafts_UpdatePreservesAssetMode(t *testing.T) {
	s := definitionServer(t)
	first := createDraft(t, s)
	putDraftAsset(t, s, first, "build.sh", "#!/bin/sh\n")
	draftAction(t, s, first, "publish", http.StatusOK)
	mine, theirs := createDraft(t, s), createDraft(t, s)
	rawRequest(t, s, http.MethodPut, "/api/v1/definitions/drafts/"+theirs.ID+"/assets/objects/"+key64("build.sh")+"?mode=493", "application/octet-stream", []byte("#!/bin/sh\n"), http.StatusOK, anyVersion)
	draftAction(t, s, theirs, "publish", http.StatusOK)
	var updated api.DefinitionsDraft
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodPost, "/api/v1/definitions/drafts/"+mine.ID+":rebase", api.DraftRebase{ETag: mine.ETag}, http.StatusOK), &updated); err != nil {
		t.Fatal(err)
	}
	current := readJSON[api.DefinitionsDraft](t, s, "/api/v1/definitions/drafts/"+mine.ID)
	if updated.AssetsETag == "" || updated.AssetsETag != current.AssetsETag || updated.AssetsETag == mine.AssetsETag {
		t.Fatal("rebase did not return the updated asset snapshot")
	}
	assets := readJSON[objects.Page](t, s, "/api/v1/definitions/drafts/"+mine.ID+"/assets/objects?orderBy=size")
	if len(assets.Items) != 1 || assets.Items[0].Mode != 0o755 {
		t.Fatalf("updated assets = %+v, want executable build.sh", assets.Items)
	}
}

func TestDefinitionsDrafts_UpdateRejectsExpandedDefinitionsAboveLimit(t *testing.T) {
	s := definitionServer(t)
	first := createDraft(t, s)
	first.Definitions.Prompts = map[string]string{"instructions": "Review."}
	first = saveDraft(t, s, first)
	draftAction(t, s, first, "publish", http.StatusOK)

	mine, theirs := createDraft(t, s), createDraft(t, s)
	mine.Definitions.Prompts["instructions"] = strings.Repeat("x", 65536)
	mine = saveDraft(t, s, mine)
	steps := make([]api.WorkflowStep, 300)
	for i := range steps {
		steps[i] = api.WorkflowStep{Name: "step-" + strconv.Itoa(i), Jobs: []string{"review"}}
	}
	theirs.Definitions.Workflows["review"] = api.WorkflowSpec{
		Steps: steps,
		Jobs: map[string]api.WorkflowJob{"review": {Image: "agent", Commands: []definitions.Command{
			{Agent: new("agent"), Input: "stdin", Prompt: definitions.Prompt{{Name: "instructions"}}},
		}}},
	}
	theirs = saveDraft(t, s, theirs)
	draftAction(t, s, theirs, "publish", http.StatusOK)

	// Both edits fit separately; merging the larger prompt into every step does not.
	body := definitionRequest(t, s, http.MethodPost, "/api/v1/definitions/drafts/"+mine.ID+":rebase", api.DraftRebase{ETag: mine.ETag}, http.StatusBadRequest)
	if !strings.Contains(string(body), "16 MiB") {
		t.Fatalf("update refusal = %s, want the expanded size limit", body)
	}
	after := readJSON[api.DefinitionsDraft](t, s, "/api/v1/definitions/drafts/"+mine.ID)
	if after.Revision != mine.Revision || after.BaseVersion != mine.BaseVersion || len(after.Definitions.Workflows) != 0 {
		t.Fatalf("refused update changed the draft: %+v", after.DefinitionsDraftSummary)
	}
}

func TestDraftVersionsAreOptional(t *testing.T) {
	s := definitionServer(t)
	published, deleted := createDraft(t, s), createDraft(t, s)
	drafts := "/api/v1/definitions/drafts/"
	definitionRequest(t, s, http.MethodPost, drafts+published.ID+":publish?etag="+published.ETag, api.DraftPublication{AsIs: true}, http.StatusOK)
	definitionRequest(t, s, http.MethodDelete, drafts+deleted.ID+"?etag=99", nil, http.StatusConflict)
	definitionRequest(t, s, http.MethodDelete, drafts+deleted.ID, nil, http.StatusNoContent)
}

func TestDiscardDraftChecksReviewedAssets(t *testing.T) {
	s := definitionServer(t)
	draft := createDraft(t, s)
	path := "/api/v1/definitions/drafts/" + draft.ID
	putDraftAsset(t, s, draft, "notes.md", "later edit")
	discard := path + "?etag=" + draft.ETag + "&assetsETag="
	definitionRequest(t, s, http.MethodDelete, discard+draft.AssetsETag, nil, http.StatusConflict)
	current := readJSON[api.DefinitionsDraft](t, s, path)
	definitionRequest(t, s, http.MethodDelete, discard+current.AssetsETag, nil, http.StatusNoContent)
}
