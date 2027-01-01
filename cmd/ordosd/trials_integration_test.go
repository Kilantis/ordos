//go:build integration

package main

import (
	"context"
	"encoding/base64"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

// trialCallers authenticates people by role, and by the permissions a token
// lists.
type trialCallers struct{ roleCallers }

func (c trialCallers) Identify(ctx context.Context, token, origin string) (access.Caller, error) {
	if !strings.Contains(token, ".") {
		return c.roleCallers.Identify(ctx, token, origin)
	}
	caller := access.Caller{ID: "limited", Proof: access.ByServiceToken, Origin: origin}
	for _, one := range strings.Split(token, ",") {
		permission, prefix, _ := strings.Cut(one, "@")
		caller.Grants = append(caller.Grants, access.Grant{Permissions: []access.Permission{access.Permission(permission)}, Condition: access.Condition{Prefix: prefix}})
	}
	return caller, nil
}

const (
	trialsPath = "/api/v1/trials"
	jsonBody   = "Content-Type: application/json"
)

// trialServer publishes the workflow team/build and returns a draft that
// changes nothing. Its step plan runs setup, then write and check, then sum;
// its step ship runs send.
func trialServer(t *testing.T) (*server, api.DefinitionsDraft) {
	t.Helper()
	s := definitionServer(t, func(o *api.Options) { o.Authenticator = trialCallers{} })
	job := func(grants objects.Access) api.WorkflowJob {
		return api.WorkflowJob{Image: "alpine", Commands: []definitions.Command{{Run: new("one")}, {Run: new("two")}}, Access: grants}
	}
	every := objects.Access{
		Read:  objects.ReadAccess{Knowledge: []string{"*"}, Cache: true},
		Write: objects.WriteAccess{Memory: true, Files: true, Knowledge: []string{"*"}, Cache: true, Output: true},
	}
	draft := editTrialDraft(t, s, func(d *api.Definitions) {
		d.Workflows["team/build"] = api.WorkflowSpec{
			Steps: []api.WorkflowStep{{Name: "plan", Before: "setup", Jobs: []string{"write", "check"}, After: "sum"}, {Name: "ship", Jobs: []string{"send"}}},
			Jobs:  map[string]api.WorkflowJob{"setup": job(every), "write": job(every), "check": job(every), "sum": job(every), "send": job(every)},
		}
	})
	call(t, s, "operator", http.MethodPost, "/api/v1/definitions/drafts/"+draft.ID+":publish?etag="+draft.ETag, nil, http.StatusOK)
	return s, editTrialDraft(t, s, func(*api.Definitions) {})
}

func editTrialDraft(t *testing.T, s *server, change func(*api.Definitions)) api.DefinitionsDraft {
	t.Helper()
	draft := decode[api.DefinitionsDraft](t, call(t, s, "operator", http.MethodPost, "/api/v1/definitions/drafts", nil, http.StatusCreated))
	change(&draft.Definitions)
	for id, spec := range draft.Definitions.Workflows {
		draft.Definitions.Workflows[id] = withDescriptions(spec)
	}
	return decode[api.DefinitionsDraft](t, call(t, s, "operator", http.MethodPut, "/api/v1/definitions/drafts/"+draft.ID, api.DraftContents{Definitions: draft.Definitions, ETag: draft.ETag}, http.StatusOK))
}

func ticket(id string) api.Element { return api.Element{Type: "ticket", ID: id} }

// try starts a trial of team/build as an operator.
func try(t *testing.T, s *server, draft api.DefinitionsDraft, change func(*api.NewTrial)) api.Run {
	t.Helper()
	request := api.NewTrial{Draft: draft.ID, Workflow: "team/build", Element: ticket("one")}
	if change != nil {
		change(&request)
	}
	return decode[api.Run](t, call(t, s, "operator", http.MethodPost, trialsPath, request, http.StatusCreated))
}

// trialJob runs a job of a trial's captured workflow.
func trialJob(t *testing.T, s *server, trial api.Run, step string, entry int, name string) contextJob {
	t.Helper()
	run, err := s.engine.GetRun(t.Context(), trial.ID)
	if err != nil {
		t.Fatal(err)
	}
	definition, err := s.engine.GetRunWorkflow(t.Context(), trial.ID)
	if err != nil {
		t.Fatal(err)
	}
	for found, job := range definition.Spec.StepJobs() {
		if found == name {
			return startJob(t, s, run, step, entry, name, job.Spec)
		}
	}
	t.Fatalf("the trial does not run %s", name)
	return contextJob{}
}

func endRun(t *testing.T, s *server, id string) {
	t.Helper()
	if err := s.workflows.EndRun(t.Context(), id, workflow.RunSucceeded, workflow.Result{}, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func runIDs(t *testing.T, content []byte) []string {
	t.Helper()
	ids := []string{}
	for _, run := range decode[struct{ Runs []struct{ ID string } }](t, content).Runs {
		ids = append(ids, run.ID)
	}
	return ids
}

func TestTrialIsListedApart(t *testing.T) {
	s, draft := trialServer(t)
	published := startRun(t, s, "team/build", "one")
	trial := try(t, s, draft, func(r *api.NewTrial) { r.Events = []api.RunEvent{{Name: "created", Content: "a comment"}} })
	if trial.Element != ticket("one") || trial.Trial == nil || trial.Trial.Element != (api.Element{Type: "trial", ID: trial.ID}) ||
		trial.Trial.Draft != draft.ID || trial.Trial.LaunchedBy != "operator" || trial.Trial.OwnRoles || len(trial.Events) != 1 {
		t.Fatalf("trial = %+v of %+v", trial.Trial, trial)
	}
	for path, want := range map[string][]string{
		"/api/v1/runs":                            {published.ID},
		"/api/v1/runs?workflow=team/build":        {published.ID},
		"/api/v1/elements/ticket/one/runs":        {published.ID},
		trialsPath:                                {trial.ID},
		trialsPath + "?draft=" + draft.ID:         {trial.ID},
		trialsPath + "?draft=another":             {},
		trialsPath + "?workflow=team/build":       {trial.ID},
		trialsPath + "?element=ticket&id=one":     {trial.ID},
		trialsPath + "?element=ticket&id=another": {},
	} {
		if got := runIDs(t, call(t, s, "operator", http.MethodGet, path, nil, http.StatusOK)); !slices.Equal(got, want) {
			t.Errorf("GET %s lists %v, want %v", path, got, want)
		}
	}
	counts := decode[struct{ Runs int }](t, call(t, s, "operator", http.MethodGet, "/api/v1/elements/ticket/one", nil, http.StatusOK))
	if counts.Runs != 1 {
		t.Errorf("the element counts %d runs", counts.Runs)
	}
	// The trial's own element ends with it.
	own := "/api/v1/elements/trial/" + trial.ID
	if got := decode[api.ElementDetail](t, call(t, s, "operator", http.MethodGet, own, nil, http.StatusOK)); got.Status != "open" {
		t.Errorf("the trial's element is %s", got.Status)
	}
	endRun(t, s, trial.ID)
	if got := decode[api.ElementDetail](t, call(t, s, "operator", http.MethodGet, own, nil, http.StatusOK)); got.Status != "closed" {
		t.Errorf("the element of an ended trial is %s", got.Status)
	}
	call(t, s, "operator", http.MethodPost, "/api/v1/runs", map[string]any{"workflow": "team/build", "element": map[string]string{"type": "trial", "id": trial.ID}}, http.StatusBadRequest)
}

func TestTrialAndRunPermissionsAreSeparate(t *testing.T) {
	s, draft := trialServer(t)
	published, trial := startRun(t, s, "team/build", "one").ID, try(t, s, draft, nil).ID
	launch := func(workflow string) api.NewTrial {
		return api.NewTrial{Draft: draft.ID, Workflow: workflow, Element: ticket("one")}
	}
	for _, tc := range []struct {
		token, method, path string
		body                any
		status              int
	}{
		{"runs.get", "GET", "/api/v1/runs/" + published, nil, http.StatusOK},
		{"runs.get", "GET", "/api/v1/runs/" + trial, nil, http.StatusForbidden},
		{"runs.get", "GET", "/api/v1/runs/" + trial + "/input", nil, http.StatusForbidden},
		{"trials.get", "GET", "/api/v1/runs/" + trial, nil, http.StatusOK},
		{"trials.get", "GET", "/api/v1/runs/" + trial + "/input", nil, http.StatusOK},
		{"trials.get", "GET", "/api/v1/runs/" + published, nil, http.StatusForbidden},
		{"trials.get", "GET", "/api/v1/runs/absent", nil, http.StatusForbidden},
		{"runs.list", "GET", trialsPath, nil, http.StatusForbidden},
		{"trials.list", "GET", trialsPath, nil, http.StatusOK},
		{"trials.list", "GET", "/api/v1/runs", nil, http.StatusForbidden},
		{"runs.activity.delete", "DELETE", "/api/v1/runs/" + trial + "/activity", nil, http.StatusForbidden},
		{"trials.activity.delete", "DELETE", "/api/v1/runs/" + trial + "/activity", nil, http.StatusNoContent},
		{"trials.get", "GET", "/api/v1/runs/" + trial + "/activity", nil, http.StatusOK},
		{"runs.stop", "POST", "/api/v1/runs/" + trial + ":stop", nil, http.StatusForbidden},
		{"trials.stop", "POST", "/api/v1/runs/" + published + ":stop", nil, http.StatusForbidden},
		{"trials.stop", "POST", "/api/v1/runs/" + trial + ":stop", nil, http.StatusOK},
		{"runs.create", "POST", trialsPath, launch("team/build"), http.StatusForbidden},
		{"trials.create", "POST", trialsPath, launch("team/build"), http.StatusCreated},
		{"trials.create@workflows/team/", "POST", trialsPath, launch("team/build"), http.StatusCreated},
		{"trials.create@workflows/other/", "POST", trialsPath, launch("team/build"), http.StatusForbidden},
		{"viewer", "POST", trialsPath, launch("team/build"), http.StatusForbidden},
		{"viewer", "GET", "/api/v1/runs/" + trial, nil, http.StatusOK},
	} {
		t.Run(tc.token+" "+tc.path, func(t *testing.T) { call(t, s, tc.token, tc.method, tc.path, tc.body, tc.status) })
	}
}

func TestTrialKeepsItsWorkApart(t *testing.T) {
	s, draft := trialServer(t)
	document := `{"summary":"Notes","source":{"name":"docs","id":"1"},"content":"original"}`
	element := "/api/v1/contexts/ticket/one"
	memory, files, knowledge := "/memory/"+key64("notes"), "/files/"+key64("plan.md"), "/knowledge/"+key64("guide")
	memories := "/memories/" + key64("notes")
	rawRequestAs(t, s, "operator", "PUT", element+memories, "application/json", []byte(`{"summary":"Notes","content":"original"}`), http.StatusCreated, newFile)
	rawRequestAs(t, s, "operator", "PUT", "/api/v1"+knowledge, "application/json", []byte(document), http.StatusCreated, newFile)
	rawRequestAs(t, s, "operator", "PUT", element+files, "application/octet-stream", []byte("original"), http.StatusCreated, newFile)

	empty := try(t, s, draft, nil)
	attachExecutions(t, s, empty.ID)
	bare := trialJob(t, s, empty, "ship", 1, "send")
	bare.want(http.StatusNotFound, "GET", memory, "")
	bare.want(http.StatusNotFound, "GET", files, "")

	trial := try(t, s, draft, func(r *api.NewTrial) { r.CopyContext = true })
	attachExecutions(t, s, trial.ID)
	job := trialJob(t, s, trial, "ship", 1, "send")
	if told := decode[struct{ Element string }](t, job.want(http.StatusOK, "GET", "/context", "")); told.Element != "ticket/one" {
		t.Errorf("the job is told it works on %s", told.Element)
	}
	if got := job.want(http.StatusOK, "GET", memory, ""); !strings.Contains(string(got), "original") {
		t.Errorf("copied memory: %s", got)
	}
	if got := job.want(http.StatusOK, "GET", files, ""); string(got) != "original" {
		t.Errorf("copied file: %s", got)
	}
	job.want(http.StatusOK, "PUT", memory, `{"summary":"Notes","content":"changed"}`, anyVersion, jsonBody)
	job.want(http.StatusOK, "PUT", files, "changed", anyVersion)
	if got := job.want(http.StatusOK, "PUT", knowledge, strings.ReplaceAll(document, "original", "changed"), anyVersion, jsonBody); !strings.Contains(string(got), `"unretained"`) {
		t.Errorf("a trial wrote knowledge: %s", got)
	}
	read := func(path string) string {
		t.Helper()
		return string(rawRequestAs(t, s, "operator", "GET", path, "", nil, http.StatusOK))
	}
	for _, path := range []string{element + memories, element + files, "/api/v1" + knowledge} {
		if got := read(path); !strings.Contains(got, "original") {
			t.Errorf("a trial changed %s: %s", path, got)
		}
	}
	own := "/api/v1/contexts/trial/" + trial.ID
	for _, path := range []string{own + memories, own + files} {
		if got := read(path); !strings.Contains(got, "changed") {
			t.Errorf("%s holds %s", path, got)
		}
	}

	job.want(http.StatusNoContent, "PUT", "/cache/archive?allowMissing=true", "draft")
	job.want(http.StatusNotFound, "GET", "/cache/archive", "")
	if err := s.cache.Put(t.Context(), "archive", strings.NewReader("published"), 9, true); err != nil {
		t.Fatal(err)
	}
	job.want(http.StatusNoContent, "PUT", "/cache/archive", "changed")
	if got := job.want(http.StatusOK, "GET", "/cache/archive", ""); string(got) != "published" {
		t.Fatalf("trial changed shared cache: %q", got)
	}
	bare.want(http.StatusNotFound, "GET", memory, "")
	bare.want(http.StatusNotFound, "GET", files, "")
	call(t, s, "operator", "POST", trialsPath, api.NewTrial{Draft: draft.ID, Workflow: "team/build", Replay: &api.TrialReplay{Run: trial.ID}}, http.StatusBadRequest)
}

func TestTrialRunsWhatItIsAskedTo(t *testing.T) {
	s, draft := trialServer(t)
	for name, tc := range map[string]struct {
		change func(*api.NewTrial)
		jobs   []string
	}{
		"workflow": {func(*api.NewTrial) {}, []string{"write", "check", "setup", "sum", "send"}},
		"step":     {func(r *api.NewTrial) { r.Step = "plan" }, []string{"write", "check", "setup", "sum"}},
		"job":      {func(r *api.NewTrial) { r.Job = "sum" }, []string{"sum"}},
	} {
		t.Run(name, func(t *testing.T) {
			trial := try(t, s, draft, func(r *api.NewTrial) {
				tc.change(r)
				r.Mocks = []api.CommandMock{{Job: "sum", Command: 2, Run: "echo mocked"}}
			})
			definition, err := s.engine.GetRunWorkflow(t.Context(), trial.ID)
			if err != nil {
				t.Fatal(err)
			}
			jobs := []string{}
			for name, job := range definition.Spec.StepJobs() {
				jobs = append(jobs, name)
				want := "two"
				if name == "sum" {
					want = "echo mocked"
				}
				if *job.Spec.Commands[0].Run != "one" || *job.Spec.Commands[1].Run != want || *definition.Spec.Jobs[name].Spec.Commands[1].Run != want {
					t.Errorf("%s runs %+v", name, job.Spec.Commands)
				}
			}
			if !slices.Equal(jobs, tc.jobs) {
				t.Errorf("the trial runs %v, want %v", jobs, tc.jobs)
			}
		})
	}
	if published, err := s.engine.GetWorkflow(t.Context(), "team/build"); err != nil || *published.Spec.Jobs["sum"].Spec.Commands[1].Run != "two" {
		t.Errorf("the published workflow: %+v, %v", published.Spec.Jobs["sum"], err)
	}
}

func TestTrialRefusals(t *testing.T) {
	s, draft := trialServer(t)
	past := startRun(t, s, "team/build", "one")
	for name, tc := range map[string]struct {
		change func(*api.NewTrial)
		status int
		reason string
	}{
		"unknown draft":       {func(r *api.NewTrial) { r.Draft = "absent" }, http.StatusNotFound, ""},
		"unknown workflow":    {func(r *api.NewTrial) { r.Workflow = "absent" }, http.StatusNotFound, "absent"},
		"changed draft":       {func(r *api.NewTrial) { r.ETag = "99" }, http.StatusConflict, ""},
		"unknown step":        {func(r *api.NewTrial) { r.Step = "absent" }, http.StatusBadRequest, "step"},
		"unknown job":         {func(r *api.NewTrial) { r.Job = "absent" }, http.StatusBadRequest, "job"},
		"job of another step": {func(r *api.NewTrial) { r.Step, r.Job = "ship", "write" }, http.StatusBadRequest, "job"},
		"no element":          {func(r *api.NewTrial) { r.Element = api.Element{} }, http.StatusBadRequest, "element"},
		"reserved element":    {func(r *api.NewTrial) { r.Element.Type = "trial" }, http.StatusBadRequest, "trial"},
		"mock of another job": {func(r *api.NewTrial) { r.Job, r.Mocks = "sum", []api.CommandMock{{Job: "send", Command: 1, Run: "x"}} }, http.StatusBadRequest, "mocks[0].job"},
		"mock of no command":  {func(r *api.NewTrial) { r.Mocks = []api.CommandMock{{Job: "send", Command: 3, Run: "x"}} }, http.StatusBadRequest, "mocks[0].command"},
		"replay with events": {func(r *api.NewTrial) {
			r.Replay, r.Events = &api.TrialReplay{Run: past.ID}, []api.RunEvent{{Name: "x"}}
		}, http.StatusBadRequest, "events"},
		"replay of no run":     {func(r *api.NewTrial) { r.Replay = &api.TrialReplay{Run: "absent"} }, http.StatusBadRequest, "replay.run"},
		"replay of no visit":   {func(r *api.NewTrial) { r.Step, r.Replay = "ship", &api.TrialReplay{Run: past.ID} }, http.StatusBadRequest, "replay.stepEntry"},
		"visit for a workflow": {func(r *api.NewTrial) { r.Replay = &api.TrialReplay{Run: past.ID, StepEntry: 1} }, http.StatusBadRequest, "replay.stepEntry"},
	} {
		t.Run(name, func(t *testing.T) {
			request := api.NewTrial{Draft: draft.ID, Workflow: "team/build", Element: ticket("one")}
			tc.change(&request)
			if got := call(t, s, "operator", http.MethodPost, trialsPath, request, tc.status); !strings.Contains(string(got), tc.reason) {
				t.Errorf("refusal %s does not name %q", got, tc.reason)
			}
		})
	}
	job := startAttempt(t, s, past, "ship", 1, "send", objects.Access{})
	call(t, s, job.token, http.MethodPost, trialsPath, api.NewTrial{Draft: draft.ID, Workflow: "team/build", Element: ticket("one")}, http.StatusForbidden)

	broken := editTrialDraft(t, s, func(d *api.Definitions) {
		spec := d.Workflows["team/build"]
		spec.Jobs = maps.Clone(spec.Jobs)
		send := spec.Jobs["send"]
		send.Files = map[string]api.WorkflowFile{"~/guide/": {Resource: new("absent/")}}
		spec.Jobs["send"] = send
		d.Workflows["team/build"] = spec
	})
	request := api.NewTrial{Draft: broken.ID, Workflow: "team/build", Element: ticket("one")}
	call(t, s, "operator", http.MethodPost, trialsPath, request, http.StatusBadRequest)
	// What the trial leaves out may be unfinished.
	request.Step = "plan"
	call(t, s, "operator", http.MethodPost, trialsPath, request, http.StatusCreated)
}

func TestTrialReceivesTheInputsOfAPastRun(t *testing.T) {
	s, draft := trialServer(t)
	past := startRun(t, s, "team/build", "one", workflow.Event{Name: "created", Content: "a comment"})
	asPast := api.Run{ID: past.ID}
	for at, one := range []struct {
		step  string
		entry int
		jobs  []string
	}{{"plan", 1, []string{"setup", "write"}}, {"ship", 2, []string{"send"}}, {"plan", 3, []string{"setup"}}} {
		if err := s.workflows.AppendHistory(t.Context(), past.ID, workflow.HistoryEntry{At: time.Now(), Kind: workflow.HistoryStepEntered, Step: one.step, StepEntry: one.entry}); err != nil {
			t.Fatal(err)
		}
		for i, name := range one.jobs {
			job := trialJob(t, s, asPast, one.step, one.entry, name)
			job.output(10*(at+1)+i, name+string(rune('0'+one.entry)), "", "note.md")
			job.end(workflow.JobRunSucceeded)
		}
	}
	comment := `created external "a comment"`
	output := func(name, job string) string { return name + " output " + job + " note.md" }
	for name, tc := range map[string]struct {
		change       func(*api.NewTrial)
		step, job    string
		want         []string
		entry        int
		readableFile string
	}{
		"workflow":     {func(*api.NewTrial) {}, "plan", "setup", []string{comment}, 0, ""},
		"last visit":   {func(r *api.NewTrial) { r.Step = "plan" }, "plan", "setup", []string{comment, output("setup1", "setup"), output("write1", "write"), output("send2", "send")}, 3, outputID(20)},
		"chosen visit": {func(r *api.NewTrial) { r.Step, r.Replay.StepEntry = "plan", 1 }, "plan", "setup", []string{comment}, 1, ""},
		"job": {func(r *api.NewTrial) { r.Job, r.Replay.StepEntry = "sum", 1 }, "plan", "sum",
			[]string{comment, output("setup1", "setup"), output("write1", "write")}, 1, outputID(11)},
		"parallel job": {func(r *api.NewTrial) { r.Job, r.Replay.StepEntry = "check", 1 }, "plan", "check", []string{comment, output("setup1", "setup")}, 1, outputID(10)},
		"visit of another step": {func(r *api.NewTrial) { r.Step, r.Replay.StepEntry = "ship", 3 }, "ship", "send",
			[]string{comment, output("setup1", "setup"), output("write1", "write"), output("send2", "send")}, 3, outputID(20)},
	} {
		t.Run(name, func(t *testing.T) {
			trial := try(t, s, draft, func(r *api.NewTrial) {
				r.Element, r.Replay = api.Element{}, &api.TrialReplay{Run: past.ID}
				tc.change(r)
			})
			if trial.Element != ticket("one") || trial.Trial.Replay == nil || *trial.Trial.Replay != (api.TrialReplay{Run: past.ID, StepEntry: tc.entry}) {
				t.Errorf("trial of %+v replays %+v", trial.Element, trial.Trial.Replay)
			}
			job := trialJob(t, s, trial, tc.step, 1, tc.job)
			expectLines(t, "inputs", described(t, job.want(http.StatusOK, "GET", "/input", "")), tc.want)
			expectLines(t, "inputs visible to the operator", described(t, call(t, s, "operator", "GET", "/api/v1/runs/"+trial.ID+"/input", nil, http.StatusOK)), tc.want)
			if tc.readableFile != "" {
				job.want(http.StatusOK, "GET", "/input/"+tc.readableFile+"/files/"+key64("note.md"), "")
			}
		})
	}
}

func TestTrialJobsHoldTheRolesOfTheirDraft(t *testing.T) {
	s, draft := trialServer(t)
	me := func(job contextJob) api.Principal {
		t.Helper()
		return decode[api.Principal](t, call(t, s, job.token, http.MethodGet, "/api/v1/auth/me", nil, http.StatusOK))
	}
	give := func(roles []access.Assignment) api.DefinitionsDraft {
		return editTrialDraft(t, s, func(d *api.Definitions) {
			spec := d.Workflows["team/build"]
			spec.Roles = roles
			d.Workflows["team/build"] = spec
		})
	}
	privileged := give(viewers)
	refused := call(t, s, "user", http.MethodPost, trialsPath, api.NewTrial{Draft: privileged.ID, Workflow: "team/build", Element: ticket("one")}, http.StatusForbidden)
	if !strings.Contains(string(refused), string(access.IAMBindingsUpdate)) {
		t.Errorf("refusal %s", refused)
	}
	if got := runIDs(t, call(t, s, "operator", http.MethodGet, trialsPath, nil, http.StatusOK)); len(got) != 0 {
		t.Errorf("a refused trial left %v", got)
	}
	call(t, s, "user", http.MethodPost, trialsPath, api.NewTrial{Draft: draft.ID, Workflow: "team/build", Element: ticket("one")}, http.StatusCreated)

	shared := try(t, s, draft, nil)
	sharedJob := trialJob(t, s, shared, "ship", 1, "send")
	trial := try(t, s, privileged, func(r *api.NewTrial) { r.Step = "ship" })
	job := trialJob(t, s, trial, "ship", 1, "send")
	principal := access.TrialPrincipal(trial.ID, "send")
	if got := me(job); !trial.Trial.OwnRoles || got.ID != principal || !slices.Equal(got.Roles, viewers) {
		t.Errorf("the trial's job is %+v", got)
	}
	endRun(t, s, trial.ID)
	if got := rolesOf(t, s, principal); len(got) != 0 {
		t.Errorf("an ended trial keeps %v", got)
	}

	// The roles the published jobs hold need no identity of their own.
	call(t, s, "operator", http.MethodPost, "/api/v1/definitions/drafts/"+privileged.ID+":publish?etag="+privileged.ETag, nil, http.StatusOK)
	// Later publication cannot give a running trial additional roles.
	call(t, s, sharedJob.token, http.MethodGet, "/api/v1/auth/me", nil, http.StatusForbidden)
	trial = try(t, s, give(viewers), nil)
	if got := me(trialJob(t, s, trial, "ship", 1, "send")); trial.Trial.OwnRoles || got.ID != "wf:team/build:send" {
		t.Errorf("the trial's job is %+v", got)
	}
	// A draft without roles assigns none.
	fewer := decode[api.Run](t, call(t, s, "user", http.MethodPost, trialsPath, api.NewTrial{Draft: draft.ID, Workflow: "team/build", Element: ticket("one")}, http.StatusCreated))
	call(t, s, trialJob(t, s, fewer, "ship", 1, "send").token, http.MethodGet, "/api/v1/auth/me", nil, http.StatusForbidden)
}

func TestTrialKeepsTheResourcesOfItsDraft(t *testing.T) {
	s, _ := trialServer(t)
	draft := editTrialDraft(t, s, func(d *api.Definitions) {
		spec := d.Workflows["team/build"]
		spec.Jobs = maps.Clone(spec.Jobs)
		send := spec.Jobs["send"]
		send.Files = map[string]api.WorkflowFile{"~/guide/": {Resource: new("guide/")}}
		spec.Jobs["send"] = send
		d.Workflows["team/build"] = spec
	})
	resource := "/api/v1/definitions/drafts/" + draft.ID + "/assets/objects/" + key64("guide/plan.md")
	rawRequestAs(t, s, "operator", "PUT", resource, "application/octet-stream", []byte("original"), http.StatusCreated, newFile)
	trial := try(t, s, draft, nil)
	attachExecutions(t, s, trial.ID)
	rawRequestAs(t, s, "operator", "PUT", resource, "application/octet-stream", []byte("changed"), http.StatusOK, anyVersion)
	job := trialJob(t, s, trial, "ship", 1, "send")
	if manifest := decode[protocol.Job](t, job.want(http.StatusOK, "GET", "/manifest", "")); !maps.Equal(manifest.ResourceFiles, map[string]string{"~/guide/": "guide/"}) {
		t.Errorf("resources = %v", manifest.ResourceFiles)
	}
	archive := archiveContents(t, strings.NewReader(string(job.want(http.StatusOK, "GET", "/manifest/resources", ""))))
	if want := map[string]string{"guide/plan.md": "original"}; !maps.Equal(archive, want) {
		t.Errorf("archive = %v, want %v", archive, want)
	}
}

func TestTrialReceivesTheDeclaredEntriesOfItsDraft(t *testing.T) {
	s, _ := trialServer(t)
	draft := editTrialDraft(t, s, func(d *api.Definitions) {
		d.Elements = map[string]definitions.ElementDeclaration{"ticket": {
			Sections: []definitions.SectionDeclaration{{Key: "review", Title: "Review"}},
			Counters: []definitions.CounterDeclaration{{Key: "findings", Title: "Findings", Mode: "sum"}},
			Entries:  []definitions.EntryDeclaration{{Key: "acceptance", Title: "Acceptance", Section: "review", State: "open", Who: "person"}},
		}}
	})
	trial := try(t, s, draft, nil)
	sections := decode[api.EntryList](t, call(t, s, "operator", "GET", "/api/v1/elements/trial/"+trial.ID+"/entries", nil, http.StatusOK)).Sections
	if len(sections) != 1 || sections[0].Key != "review" {
		t.Fatalf("draft sections: %+v", sections)
	}
	keys := func(element string) []string {
		t.Helper()
		found := []string{}
		for _, entry := range decode[api.EntryList](t, call(t, s, "operator", http.MethodGet, "/api/v1/elements/"+element+"/entries", nil, http.StatusOK)).Entries {
			found = append(found, entry.Key)
		}
		return found
	}
	if got := keys("trial/" + trial.ID); !slices.Equal(got, []string{"acceptance"}) {
		t.Errorf("the trial's element has the entries %v", got)
	}
	job := trialJob(t, s, trial, "ship", 1, "send")
	report := protocol.UsageReport{Usage: protocol.Usage{Counts: map[string]float64{"findings": 1, "typos": 1}}}
	warnings, err := s.counterWarnings(t.Context(), job.attempt.Spec, report)
	if err != nil || len(warnings) != 1 || !strings.Contains(warnings[0], "element type ticket declares no counter typos") {
		t.Errorf("the draft's counters: %v, %v", warnings, err)
	}
	call(t, s, "operator", http.MethodGet, "/api/v1/elements/ticket/one", nil, http.StatusNotFound)
}

func TestTrialTemporaryRolesRequireTheLaunchersRights(t *testing.T) {
	s, _ := trialServer(t)
	published := editTrialDraft(t, s, func(d *api.Definitions) {
		spec := d.Workflows["team/build"]
		spec.Roles = access.Everywhere(access.RoleViewer, access.RoleUser)
		d.Workflows["team/build"] = spec
	})
	publishAs(t, s, "operator", published, http.StatusOK)
	draft := editTrialDraft(t, s, func(d *api.Definitions) {
		spec := d.Workflows["team/build"]
		spec.Roles = viewers
		d.Workflows["team/build"] = spec
	})
	// Even a subset creates a new binding that can outlive a publication.
	request := api.NewTrial{Draft: draft.ID, Workflow: "team/build", Job: "send", Element: ticket("one")}
	for _, token := range []string{"user", "trials.create,iam.bindings.update"} {
		call(t, s, token, "POST", trialsPath, request, http.StatusForbidden)
	}
	first := try(t, s, draft, nil)
	second := try(t, s, draft, nil)
	endRun(t, s, first.ID)
	principal := access.TrialPrincipal(second.ID, "send")
	if got := rolesOf(t, s, principal); !slices.Equal(got, viewers) {
		t.Fatalf("another trial lost its roles: %v", got)
	}
	endRun(t, s, second.ID)
	if got := rolesOf(t, s, principal); len(got) != 0 {
		t.Errorf("an ended trial kept %v", got)
	}
	if got := rolesOf(t, s, "wf:team/build"); len(got) != 2 {
		t.Errorf("a trial changed the published roles: %v", got)
	}
}

func TestTrialWorkloadIdentityNamesItsOwnElement(t *testing.T) {
	s, draft := trialServer(t)
	trial := try(t, s, draft, nil)
	job := trialJob(t, s, trial, "ship", 1, "send")
	if err := s.vault.EnsureWorkloadKey(t.Context()); err != nil {
		t.Fatal(err)
	}
	port := workloadPort{Vault: s.vault, server: s, issuer: "https://project.example"}
	token, _, err := port.IssueIdentityToken(t.Context(), access.Job{Execution: job.attempt.ID, Element: "ticket/one"}, "service", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.Split(token, ".")[1])
	if err != nil {
		t.Fatal(err)
	}
	claims := decode[struct{ Run, Element, Workflow string }](t, payload)
	if claims.Element != "trial/"+trial.ID || claims.Run != trial.ID || claims.Workflow != "team/build" {
		t.Fatalf("workload identity: %+v", claims)
	}
}
