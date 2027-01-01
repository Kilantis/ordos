//go:build integration

package main

import (
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

func TestAgentsAreToldAboutTheirJob(t *testing.T) {
	s := definitionServer(t)
	s.settings.ProjectID = "acme"
	plan, review := declared("plan", true), declared("review", false)
	plan.Spec.Access = objects.Access{Write: objects.WriteAccess{Output: true, Element: true}}
	review.Description = "Reviews the change."
	review.Spec.Commands = []definitions.Command{{Run: new("true")}, {Agent: new("agent"), Input: "stdin", Prompt: definitions.Text("Review it.")}}
	silent := review
	silent.Name, silent.Spec.Access = "silent", objects.Access{Read: objects.ReadAccess{Input: new(false)}}
	addSteps(t, s, "review",
		workflow.Step[definitions.Job]{Name: "prepare", Jobs: []workflow.Job[definitions.Job]{plan}},
		workflow.Step[definitions.Job]{Name: "check", Jobs: []workflow.Job[definitions.Job]{review, silent}})
	run := startRun(t, s, "review", "one", workflow.Event{Name: "opened", Content: "an issue"}, workflow.Event{Name: "handover", Source: workflow.EventSource{WorkflowID: "triage"}})
	attachExecutions(t, s, run.ID)
	first := startJob(t, s, run, "prepare", 1, "plan", plan.Spec)
	first.want(http.StatusOK, "PATCH", "/element", `{"title":"private title"}`)
	first.output(1, "risks", `["private findings"]`)
	if manifest := decode[protocol.Job](t, first.want(http.StatusOK, "GET", "/manifest", "")); manifest.Brief != "" {
		t.Errorf("a job without agent has the brief %q", manifest.Brief)
	}
	first.end(workflow.JobRunSucceeded)

	job := startJob(t, s, run, "check", 2, "review", review.Spec)
	job.want(http.StatusForbidden, "GET", "/brief", "", "Authorization: Bearer "+first.token)
	job.want(http.StatusForbidden, "GET", "/brief?workflow=true", "", "Authorization: Bearer test-operator")
	type brief struct{ Text string }
	told := decode[brief](t, job.want(http.StatusOK, "GET", "/brief", "")).Text
	if strings.Contains(told, "private title") || strings.Contains(told, "an issue") || strings.Contains(told, "private findings") {
		t.Fatal("element title or input content in the brief")
	}
	for _, want := range []string{
		"project `acme`", "\n- Job `review`: Reviews the change.\n", "\n- Element `ticket/one`\n",
		"\n- `opened`, an event\n- `handover`, an event from workflow triage\n- `risks`, an output of job plan in step prepare\n",
	} {
		if !strings.Contains(told, want) {
			t.Errorf("the brief lacks %q:\n%s", want, told)
		}
	}
	manifest := decode[protocol.Job](t, job.want(http.StatusOK, "GET", "/manifest", ""))
	if want := told + "\n# Your instructions\n\n"; manifest.Brief != want || manifest.Prompts[0].Body != "Review it." {
		t.Errorf("manifest: brief %q, prompts %v", manifest.Brief, manifest.Prompts)
	}
	if got := decode[brief](t, job.want(http.StatusOK, "GET", "/brief?workflow=true", "")).Text; !strings.Contains(got, "\n   - `review`: Reviews the change. (your job)\n") {
		t.Errorf("workflow: %s", got)
	}
	job.end(workflow.JobRunSucceeded)
	job.want(http.StatusForbidden, "GET", "/brief", "")

	blind := startJob(t, s, run, "check", 2, "silent", silent.Spec)
	if got := decode[brief](t, blind.want(http.StatusOK, "GET", "/brief", "")).Text; strings.Contains(got, "risks") {
		t.Errorf("a job that does not read its inputs is told about them:\n%s", got)
	}
}

func TestBriefUsesCurrentPermissions(t *testing.T) {
	s, draft := rolesServer(t, viewers, docs)
	publishAs(t, s, "operator", draft, http.StatusOK)
	run := startRun(t, s, "nightly", "one")
	attachExecutions(t, s, run.ID)
	job := startAttempt(t, s, run, "work", 1, "import", objects.Access{})
	read := func() string {
		return decode[struct{ Text string }](t, job.want(http.StatusOK, "GET", "/brief", "")).Text
	}
	if !strings.Contains(read(), "`viewer`") {
		t.Fatal("missing workflow role")
	}
	if err := s.identities.EditBindingSet(t.Context(), access.BindingScope{Principal: "wf:nightly"}, access.BindingEdit{Remove: []access.Binding{{Principal: "wf:nightly", Roles: viewers}}},
		access.Caller{ID: "operator", Roles: access.Everywhere(access.RoleOperator)}); err != nil {
		t.Fatal(err)
	}
	got := read()
	if strings.Contains(got, "`viewer`") || strings.Contains(got, "runs.get") || !strings.Contains(got, "`docs/`") || !strings.Contains(got, "knowledge.update") {
		t.Errorf("wrong permissions after revocation: %s", got)
	}
}

func TestAttemptShowsTheAccessGrantedToItsAgent(t *testing.T) {
	port := &executionsPort{}
	s := definitionServer(t, func(o *api.Options) { o.Executions = port })
	port.server = s
	if err := s.vault.PutSecret(t.Context(), "tracker", "test-token", true); err != nil {
		t.Fatal(err)
	}
	if err := s.vault.PutParameter(t.Context(), "server", "example.com", "operator", true); err != nil {
		t.Fatal(err)
	}
	review := declared("review", true)
	review.Spec.Access.Write.Entries = true
	review.Spec.Access.Read.Knowledge = []string{}
	review.Spec.Access.Read.Variables = []string{"region"}
	review.Spec.Secrets = map[string]string{"TOKEN": "tracker"}
	review.Spec.ParameterFiles = []definitions.ParameterFile{{Path: "settings", Parameter: "server"}}
	review.Spec.Commands = []definitions.Command{{Agent: new("review"), Input: "stdin", Prompt: definitions.Prompt{{Variable: "instructions"}}}}
	review.Spec = definitions.ResolvePrompts(review.Spec, map[string]string{"style": "Check the style."}, map[string]definitions.Variable{"instructions": definitions.Plain("style")})
	addSteps(t, s, "review", workflow.Step[definitions.Job]{Name: "check", Jobs: []workflow.Job[definitions.Job]{review}})
	run := startRun(t, s, "review", "one")
	attachExecutions(t, s, run.ID)
	job := startJob(t, s, run, "check", 1, "review", review.Spec)
	attempt := decode[api.Execution](t, call(t, s, "test-operator", "GET", "/api/v1/runs/"+run.ID+"/jobs/"+job.attempt.ID, nil, http.StatusOK))
	captured := decode[corpus.JobContext](t, job.want(http.StatusOK, "GET", "/context", ""))
	if !reflect.DeepEqual(captured.Access, attempt.Access) {
		t.Errorf("job context access = %+v, attempt access = %+v", captured.Access, attempt.Access)
	}
	read := attempt.Access.Read
	if !read.Entries || !attempt.Access.Write.Entries || read.Knowledge == nil || len(read.Knowledge) != 0 ||
		!slices.Equal(read.Variables, []string{"instructions", "region"}) || !slices.Equal(read.Secrets, []string{"tracker"}) || !slices.Equal(read.Parameters, []string{"server"}) {
		t.Errorf("attempt access: %+v", attempt.Access)
	}
}
