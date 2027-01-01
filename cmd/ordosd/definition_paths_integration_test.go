//go:build integration

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/workflow"
)

// teamEditor reads every definition and changes those under workflows/team/.
type teamEditor struct{ testOperatorAuthenticator }

func (e teamEditor) Identify(ctx context.Context, token, origin string) (access.Caller, error) {
	if token != "team" {
		return e.testOperatorAuthenticator.Identify(ctx, token, origin)
	}
	return access.Caller{ID: "team", Proof: access.ByServiceToken, Origin: origin, Grants: []access.Grant{
		{Permissions: []access.Permission{access.DefinitionsDraftsGet, access.DefinitionsDraftsList, access.DefinitionsGet}},
		{Permissions: []access.Permission{access.DefinitionsDraftsCreate, access.DefinitionsDraftsUpdate, access.DefinitionsDraftsDelete, access.DefinitionsDraftsPublish}, Condition: access.Condition{Prefix: "workflows/team/"}},
	}}, nil
}

// sharedDefinitions publishes team/build and privileged/dreaming. They share
// the model variable and skills/ resources. Each also has a region variable
// and a separate resource directory.
func sharedDefinitions(t *testing.T) *server {
	t.Helper()
	s := definitionServer(t, func(o *api.Options) { o.Authenticator = teamEditor{} })
	using := func(variable, resources string) api.WorkflowSpec {
		return api.WorkflowSpec{
			Steps: []api.WorkflowStep{{Name: "work", Jobs: []string{"work"}}},
			Jobs: map[string]api.WorkflowJob{"work": {
				Image: "alpine", Commands: []definitions.Command{{Run: new("true")}},
				Env:   map[string]api.WorkflowValue{"MODEL": {Variable: new("model")}, "OWN": {Variable: new(variable)}},
				Files: map[string]api.WorkflowFile{"~/skills/": {Resource: new("skills/")}, "~/own/": {Resource: new(resources)}},
			}},
		}
	}
	draft := createDraft(t, s)
	draft.Definitions.Variables = map[string]definitions.Variable{"model": definitions.Plain("large"), "team-region": definitions.Plain("eu"), "privileged-region": definitions.Plain("eu"), "unused": definitions.Plain("x")}
	draft.Definitions.Workflows["team/build"] = using("team-region", "team/")
	draft.Definitions.Workflows["privileged/dreaming"] = using("privileged-region", "privileged/")
	draft = saveDraft(t, s, draft)
	for _, key := range []string{"skills/review/SKILL.md", "team/guide.md", "privileged/guide.md", "unused.md"} {
		putDraftAsset(t, s, draft, key, key)
	}
	draftAction(t, s, draft, "publish", http.StatusOK)
	return s
}

// team sends a request with the rights of the team.
func team(t *testing.T, s *server, method, path string, body any, status int) []byte {
	t.Helper()
	return call(t, s, "team", method, "/api/v1/definitions/drafts"+path, body, status)
}

func teamDraft(t *testing.T, s *server) api.DefinitionsDraft {
	t.Helper()
	return decode[api.DefinitionsDraft](t, team(t, s, http.MethodPost, "", nil, http.StatusCreated))
}

func TestDefinitionPaths_EditsStayInsideTheCondition(t *testing.T) {
	s := sharedDefinitions(t)
	draft := teamDraft(t, s)
	protected, err := s.engine.GetWorkflow(t.Context(), "privileged/dreaming")
	if err != nil {
		t.Fatal(err)
	}
	save := func(status int, change func(*api.Definitions)) string {
		t.Helper()
		edited := draft.Definitions
		edited.Variables, edited.Workflows = maps.Clone(edited.Variables), maps.Clone(edited.Workflows)
		change(&edited)
		answer := team(t, s, http.MethodPut, "/"+draft.ID, api.DraftContents{Definitions: edited, ETag: draft.ETag}, status)
		if status == http.StatusOK {
			draft = decode[api.DefinitionsDraft](t, answer)
		}
		return string(answer)
	}
	rename := func(id string) func(*api.Definitions) {
		return func(d *api.Definitions) {
			spec := d.Workflows[id]
			spec.Name = "Renamed"
			d.Workflows[id] = spec
		}
	}
	save(http.StatusOK, func(*api.Definitions) {})
	save(http.StatusOK, rename("team/build"))
	if answer := save(http.StatusForbidden, rename("privileged/dreaming")); !strings.Contains(answer, "the change affects workflows/privileged/dreaming/: permission definitions.drafts.update is limited to prefix workflows/team/") {
		t.Errorf("refusal = %s", answer)
	}
	save(http.StatusOK, func(d *api.Definitions) { d.Variables["team-region"] = definitions.Plain("us") })
	save(http.StatusForbidden, func(d *api.Definitions) { d.Variables["model"] = definitions.Plain("small") })
	if answer := save(http.StatusForbidden, func(d *api.Definitions) { d.Variables["unused"] = definitions.Plain("y") }); !strings.Contains(answer, "variables/unused") {
		t.Errorf("refusal = %s", answer)
	}
	save(http.StatusForbidden, func(d *api.Definitions) {
		d.Context = definitions.Text("Hello.")
		d.Elements = map[string]definitions.ElementDeclaration{"issue": {}}
	})
	team(t, s, http.MethodPatch, "/"+draft.ID, map[string]any{"etag": draft.ETag, "definitions": map[string]any{"workflows": map[string]any{"privileged/dreaming": nil}}}, http.StatusForbidden)
	team(t, s, http.MethodPost, "/"+draft.ID+":publish?etag="+draft.ETag, nil, http.StatusOK)
	current, err := s.engine.GetWorkflow(t.Context(), "privileged/dreaming")
	if err != nil || current.Revision != protected.Revision {
		t.Fatalf("unrelated publication changed protected workflow revision %d to %d: %v", protected.Revision, current.Revision, err)
	}
}

func TestDefinitionPaths_ResourcesFollowTheirWorkflows(t *testing.T) {
	s := sharedDefinitions(t)
	draft := teamDraft(t, s)
	write := func(method, key string, status int) {
		t.Helper()
		request := httptest.NewRequest(method, "/api/v1/definitions/drafts/"+draft.ID+"/assets/objects/"+key64(key), strings.NewReader("changed"))
		request.Header.Set("Authorization", "Bearer team")
		request.Header.Set("Content-Type", "application/octet-stream")
		if status == http.StatusCreated {
			request.Header.Set("If-None-Match", "*")
		} else {
			request.Header.Set("If-Match", "*")
		}
		answer := httptest.NewRecorder()
		s.api.ServeHTTP(answer, request)
		if answer.Code != status {
			t.Errorf("%s %s = %d, want %d: %s", method, key, answer.Code, status, answer.Body)
		}
	}
	write(http.MethodPut, "team/guide.md", http.StatusOK)
	write(http.MethodPut, "team/new.md", http.StatusCreated)
	write(http.MethodDelete, "team/new.md", http.StatusNoContent)
	for _, key := range []string{"skills/review/SKILL.md", "privileged/guide.md", "unused.md"} {
		write(http.MethodPut, key, http.StatusForbidden)
		write(http.MethodDelete, key, http.StatusForbidden)
	}
	team(t, s, http.MethodPost, "/"+draft.ID+"/assets/objects/"+key64("team/guide.md")+":rename", map[string]string{"key": "privileged/taken.md"}, http.StatusForbidden)
	team(t, s, http.MethodPost, "/"+draft.ID+":publish?etag="+draft.ETag, nil, http.StatusOK)
}

func TestDefinitionPaths_PublicationComparesWithTheCurrentVersion(t *testing.T) {
	s := sharedDefinitions(t)
	mine, stale := teamDraft(t, s), teamDraft(t, s)

	// Someone else also changed the draft.
	mine.Definitions.Variables["privileged-region"] = definitions.Plain("us")
	mine = saveDraft(t, s, mine)
	putDraftAsset(t, s, mine, "unused.md", "changed")
	check := decode[api.DraftCheck](t, team(t, s, http.MethodPost, "/"+mine.ID+":validate", nil, http.StatusOK))
	if want := []api.AffectedPath{{Path: "resources/unused.md", Refused: true}, {Path: "workflows/privileged/dreaming/", Refused: true}}; !slices.Equal(check.Affected, want) {
		t.Errorf("affected = %+v, want %+v", check.Affected, want)
	}
	team(t, s, http.MethodPost, "/"+mine.ID+":publish?etag="+mine.ETag, nil, http.StatusForbidden)
	team(t, s, http.MethodDelete, "/"+mine.ID, nil, http.StatusForbidden)
	draftAction(t, s, mine, "publish", http.StatusOK)

	// The team can rebase onto the published version. Publishing the stale
	// draft or restoring the previous version would undo a protected change.
	team(t, s, http.MethodPost, "/"+stale.ID+":publish?etag="+stale.ETag, api.DraftPublication{AsIs: true}, http.StatusForbidden)
	rebased := decode[api.DefinitionsDraft](t, team(t, s, http.MethodPost, "/"+stale.ID+":rebase", map[string]any{"etag": stale.ETag}, http.StatusOK))
	if rebased.Definitions.Variables["privileged-region"].Value != "us" {
		t.Errorf("variables after the rebase = %v", rebased.Definitions.Variables)
	}
	first := currentVersion(t, s) - 1
	team(t, s, http.MethodPost, "/"+stale.ID+":restore", map[string]any{"version": first, "etag": rebased.ETag}, http.StatusForbidden)
	team(t, s, http.MethodDelete, "/"+stale.ID, nil, http.StatusNoContent)
}

func TestJobResources_PlacesTheFilesOfItsVersion(t *testing.T) {
	s := sharedDefinitions(t)
	run, err := s.engine.CreateRun(t.Context(), workflow.RunRequest{WorkflowID: "team/build", Element: workflow.Element{Type: "issue", ID: "one"}})
	if err != nil {
		t.Fatal(err)
	}
	attachExecutions(t, s, run.ID)
	published, err := s.engine.GetWorkflow(t.Context(), "team/build")
	if err != nil {
		t.Fatal(err)
	}
	job := startJob(t, s, run, "work", 1, "work", published.Spec.Steps[0].Jobs[0].Spec)
	manifest := decode[protocol.Job](t, job.want(http.StatusOK, http.MethodGet, "/manifest", ""))
	if want := map[string]string{"~/skills/": "skills/", "~/own/": "team/"}; !maps.Equal(manifest.ResourceFiles, want) {
		t.Errorf("resource files = %v, want %v", manifest.ResourceFiles, want)
	}

	// A later version does not change what the run receives.
	draft := createDraft(t, s)
	putDraftAsset(t, s, draft, "team/guide.md", "changed")
	draftAction(t, s, draft, "publish", http.StatusOK)
	archive := bytes.NewReader(job.want(http.StatusOK, http.MethodGet, "/manifest/resources", ""))
	if got, want := archiveContents(t, archive), map[string]string{"skills/review/SKILL.md": "skills/review/SKILL.md", "team/guide.md": "team/guide.md"}; !maps.Equal(got, want) {
		t.Errorf("archive = %v, want %v", got, want)
	}
	job.end(workflow.JobRunSucceeded)
	job.want(http.StatusForbidden, http.MethodGet, "/manifest/resources", "")
}

func archiveContents(t *testing.T, content io.Reader) map[string]string {
	t.Helper()
	compressed, err := gzip.NewReader(content)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	archive := tar.NewReader(compressed)
	for {
		member, err := archive.Next()
		if errors.Is(err, io.EOF) {
			return files
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(archive)
		if err != nil {
			t.Fatal(err)
		}
		files[member.Name] = string(data)
	}
}

func TestJobResources_PublicationNeedsThem(t *testing.T) {
	s := sharedDefinitions(t)
	draft := createDraft(t, s)
	spec := draft.Definitions.Workflows["team/build"]
	job := spec.Jobs["work"]
	job.Files = map[string]api.WorkflowFile{"~/a": {Resource: new("absent.md")}, "~/b/": {Resource: new("absent/")}, "~/c/": {Resource: new("unused.md")}, "~/all/": {Resource: new("/")}}
	spec.Jobs["work"] = job
	draft.Definitions.Workflows["team/build"] = spec
	draft = saveDraft(t, s, draft)
	refusal := string(definitionRequest(t, s, http.MethodPost, "/api/v1/definitions/drafts/"+draft.ID+":validate", nil, http.StatusBadRequest))
	for _, fault := range []string{"files.~/a: want a resource", "files.~/b/: want a resource", "files.~/c/: want a file path"} {
		if !strings.Contains(refusal, fault) {
			t.Errorf("refusal lacks %q: %s", fault, refusal)
		}
	}
	if strings.Contains(refusal, "~/all/") {
		t.Errorf("a slash alone is refused: %s", refusal)
	}
}

// Change the declarations after the upload starts but before its bytes commit.
type draftUpload struct {
	beforeRead func()
	io.Reader
}

func (u *draftUpload) Read(buf []byte) (int, error) {
	if u.beforeRead != nil {
		u.beforeRead()
		u.beforeRead = nil
	}
	return u.Reader.Read(buf)
}

func TestDefinitionPaths_UploadRequiresTheAuthorizedRevision(t *testing.T) {
	s := sharedDefinitions(t)
	draft := teamDraft(t, s)
	path := "/api/v1/definitions/drafts/" + draft.ID + "/assets/objects/" + key64("team/guide.md")
	body := &draftUpload{Reader: strings.NewReader("changed"), beforeRead: func() {
		job := draft.Definitions.Workflows["privileged/dreaming"].Jobs["work"]
		job.Files["~/team/"] = api.WorkflowFile{Resource: new("team/")}
		saveDraft(t, s, draft)
	}}
	req := httptest.NewRequest(http.MethodPut, path, body)
	req.Header.Set("Authorization", "Bearer team")
	req.Header.Set("If-Match", "*")
	req.Header.Set("Content-Type", "application/octet-stream")
	reply := httptest.NewRecorder()
	s.api.ServeHTTP(reply, req)
	if reply.Code != http.StatusConflict || body.beforeRead != nil {
		t.Fatalf("upload = %d: %s", reply.Code, reply.Body)
	}
	if got := definitionRequest(t, s, http.MethodGet, path, nil, http.StatusOK); string(got) != "team/guide.md" {
		t.Fatalf("content changed to %q", got)
	}
}

func TestJobResources_LinkCannotSupplyAFile(t *testing.T) {
	s := sharedDefinitions(t)
	draft := teamDraft(t, s)
	path := "/api/v1/definitions/drafts/" + draft.ID + "/assets/objects/" + key64("team/guide.md") + "?kind=symlink"
	req := httptest.NewRequest(http.MethodPut, path, strings.NewReader("other.md"))
	req.Header.Set("Authorization", "Bearer team")
	req.Header.Set("If-Match", "*")
	req.Header.Set("Content-Type", "application/octet-stream")
	reply := httptest.NewRecorder()
	s.api.ServeHTTP(reply, req)
	if reply.Code != http.StatusOK {
		t.Fatalf("set link = %d: %s", reply.Code, reply.Body)
	}
	draftAction(t, s, draft, "validate", http.StatusBadRequest)
	draftAction(t, s, draft, "publish", http.StatusBadRequest)
}

func TestDefinitionPaths_ImportChecksTheWholeChangeBeforeUploading(t *testing.T) {
	s := sharedDefinitions(t)
	draft := teamDraft(t, s)
	files := map[string]string{
		"new.yaml":      "type: workflow\nid: team/new\nworkflow:\n  files:\n    ./guide: {resource: new.md}\n",
		"assets/new.md": "new",
	}
	importFolder(t, s, "team", draft, draft.ETag, zipFolder(t, files), http.StatusOK)
	draft = teamDraft(t, s)
	files["other.yaml"] = "type: workflow\nid: privileged/other\nworkflow: {}\n"
	importFolder(t, s, "team", draft, draft.ETag, zipFolder(t, files), http.StatusForbidden)
	definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/drafts/"+draft.ID+"/assets/objects/"+key64("new.md"), nil, http.StatusNotFound)
}

func TestDraftDescriptions_OnlyRequiredForCheckAndPublication(t *testing.T) {
	s := sharedDefinitions(t)
	draft := teamDraft(t, s)
	spec := draft.Definitions.Workflows["team/build"]
	spec.Description = " "
	spec.Steps[0].Description = ""
	job := spec.Jobs["work"]
	job.Description = ""
	spec.Jobs["work"] = job
	draft.Definitions.Workflows["team/build"] = spec
	saved := decode[api.DefinitionsDraft](t, team(t, s, http.MethodPut, "/"+draft.ID, api.DraftContents{ETag: draft.ETag, Definitions: draft.Definitions}, http.StatusOK))
	for _, action := range []string{"validate", "publish?etag=" + saved.ETag} {
		answer := team(t, s, http.MethodPost, "/"+draft.ID+":"+action, nil, http.StatusBadRequest)
		for _, field := range []string{"description", "steps.work.description", "jobs.work.description"} {
			if !strings.Contains(string(answer), "workflows.team/build."+field) {
				t.Errorf("%s missing %s: %s", action, field, answer)
			}
		}
	}
}

func TestDefinitionPaths_ExperimentWeightsRequireEveryAffectedWorkflow(t *testing.T) {
	s := sharedDefinitions(t)
	draft := createDraft(t, s)
	draft.Definitions.Experiments = map[string]definitions.Experiment{"models": {"a": 1, "b": 0}}
	draft.Definitions.Variables["model"] = definitions.Variable{Experiment: "models", Arms: map[string]string{"a": "large", "b": "small"}}
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusOK)
	edited := teamDraft(t, s)
	edited.Definitions.Experiments["models"]["b"] = 1
	answer := team(t, s, http.MethodPut, "/"+edited.ID, api.DraftContents{Definitions: edited.Definitions, ETag: edited.ETag}, http.StatusForbidden)
	if !strings.Contains(string(answer), "workflows/privileged/dreaming/") {
		t.Fatalf("shared experiment: %s", answer)
	}
}
