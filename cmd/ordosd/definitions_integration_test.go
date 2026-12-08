//go:build integration

package main

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/hooks"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

func TestDefinitionsAPI_RejectsStaleEdits(t *testing.T) {
	s := definitionServer(t)
	if drafts := readJSON[api.DefinitionsDraftList](t, s, "/api/v1/definitions/drafts"); len(drafts.Items) != 0 {
		t.Fatalf("drafts before any creation: %+v", drafts)
	}
	draft := createDraft(t, s)
	var secondReader api.DefinitionsDraft
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/drafts/"+draft.ID, nil, http.StatusOK), &secondReader); err != nil {
		t.Fatal(err)
	}
	if secondReader.ID != draft.ID {
		t.Fatalf("read another draft: %+v", secondReader)
	}
	draft.Definitions.Workflows["build"] = api.WorkflowSpec{Steps: []api.WorkflowStep{{Name: "compile"}}}
	draft = saveDraft(t, s, draft)
	secondReader.Definitions.Workflows["release"] = api.WorkflowSpec{Steps: []api.WorkflowStep{{Name: "ship"}}}
	definitionRequest(t, s, http.MethodPut, "/api/v1/definitions/drafts/"+draft.ID,
		api.DraftContents{Definitions: secondReader.Definitions, ETag: secondReader.ETag}, http.StatusConflict)
	definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/drafts/"+draft.ID+"/revisions/1", nil, http.StatusOK)
	draftAction(t, s, secondReader, "publish", http.StatusConflict)

	draftAction(t, s, draft, "validate", http.StatusNoContent)
	draftAction(t, s, draft, "publish", http.StatusOK)
	definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/workflows/build", nil, http.StatusOK)
	definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/workflows/release", nil, http.StatusNotFound)
	next := createDraft(t, s)
	if next.ID == draft.ID {
		t.Fatal("a new draft reused the previous identity")
	}
	definitionRequest(t, s, http.MethodPut, "/api/v1/definitions/drafts/"+draft.ID,
		api.DraftContents{Definitions: draft.Definitions, ETag: draft.ETag}, http.StatusNotFound)
	definitionRequest(t, s, http.MethodDelete, "/api/v1/definitions/drafts/"+next.ID, nil, http.StatusNoContent)
	if drafts := readJSON[api.DefinitionsDraftList](t, s, "/api/v1/definitions/drafts"); len(drafts.Items) != 0 {
		t.Fatalf("drafts after deletion: %+v", drafts)
	}
}

func TestDefinitionsAPI_PublishesMutualReferencesTogether(t *testing.T) {
	s := definitionServer(t)
	draft := createDraft(t, s)
	draft.Definitions.Workflows["build"] = api.WorkflowSpec{Steps: []api.WorkflowStep{{Name: "compile", Transitions: []api.WorkflowTransition{{On: "ship", Workflow: "release", Continue: true}}}}}
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "validate", http.StatusBadRequest)
	draft.Definitions.Workflows["release"] = api.WorkflowSpec{Steps: []api.WorkflowStep{{Name: "ship", Transitions: []api.WorkflowTransition{{On: "again", Workflow: "build", LoopLimit: 1}}}}}
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "validate", http.StatusNoContent)
	definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/workflows/build", nil, http.StatusNotFound)
	draftAction(t, s, draft, "publish", http.StatusOK)
	for _, id := range []string{"build", "release"} {
		definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/workflows/"+id, nil, http.StatusOK)
	}
	var published api.WorkflowDefinition
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/workflows/build", nil, http.StatusOK), &published); err != nil {
		t.Fatal(err)
	}
	if !published.Definition.Steps[0].Transitions[0].Continue {
		t.Fatal("publication lost continue option")
	}
	definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/drafts/"+draft.ID, nil, http.StatusNotFound)
}

func TestDefinitionsAPI_KeepsIncompleteDraftButRejectsUnknownFields(t *testing.T) {
	s := definitionServer(t)
	draft := createDraft(t, s)
	draft.Definitions.Workflows["build"] = api.WorkflowSpec{}
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "validate", http.StatusBadRequest)
	path := "/api/v1/definitions/drafts/" + draft.ID
	definitionRequest(t, s, http.MethodPut, path, map[string]any{
		"definitions": map[string]any{"workflows": map[string]any{"build": map[string]any{"unknownTimeout": "5m"}}, "triggers": map[string]any{}},
	}, http.StatusUnprocessableEntity)
	// Correct the incomplete definition before publishing.
	draft.Definitions.Workflows["build"] = api.WorkflowSpec{Steps: []api.WorkflowStep{{Name: "compile"}}}
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusOK)
}

func TestDefinitionsAPI_PreservesBeforeAndValidatesItsConfiguration(t *testing.T) {
	s := definitionServer(t)
	draft := createDraft(t, s)
	prepare := api.WorkflowJob{Commands: []definitions.Command{{Run: new("true")}}}
	draft.Definitions.Workflows["build"] = api.WorkflowSpec{Steps: []api.WorkflowStep{{Name: "compile", Before: "prepare"}}, Jobs: map[string]api.WorkflowJob{"prepare": prepare}}
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "validate", http.StatusBadRequest)
	prepare.Image = "alpine"
	draft.Definitions.Workflows["build"] = api.WorkflowSpec{Steps: []api.WorkflowStep{{Name: "compile", Before: "prepare"}}, Jobs: map[string]api.WorkflowJob{"prepare": prepare}}
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusOK)
	var published api.WorkflowDefinition
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/workflows/build", nil, http.StatusOK), &published); err != nil {
		t.Fatal(err)
	}
	got := published.Definition.Jobs["prepare"]
	if published.Definition.Steps[0].Before != "prepare" || got.Image != "alpine" {
		t.Fatalf("prepare changed during publication: %+v", got)
	}
}

func TestDefinitionsAPI_PublishedReadExcludesDraftEdits(t *testing.T) {
	s := definitionServer(t)
	read := func() api.Definitions {
		t.Helper()
		var defs api.Definitions
		if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/definitions", nil, http.StatusOK), &defs); err != nil {
			t.Fatal(err)
		}
		return defs
	}
	if defs := read(); len(defs.Workflows) != 0 || len(defs.Triggers) != 0 || defs.Workflows == nil || defs.Triggers == nil {
		t.Fatalf("initial definitions = %+v", defs)
	}
	draft := createDraft(t, s)
	draft.Definitions.Workflows["build"] = api.WorkflowSpec{
		Steps:    []api.WorkflowStep{{Name: "compile"}},
		Triggers: []api.TriggerSubscription{{Endpoint: "source", Trigger: "push", Step: "compile"}},
	}
	draft.Definitions.Triggers["source"] = definitions.EndpointDeclaration{Path: "/api/v1/hooks/source", Proof: definitions.ProofDeclaration{Type: hooks.ProofNone}, Triggers: map[string]hooks.Trigger{"push": {When: "true", Identifier: `"repo/one"`}}}
	draft = saveDraft(t, s, draft)
	if defs := read(); len(defs.Workflows) != 0 || len(defs.Triggers) != 0 {
		t.Fatalf("unpublished draft leaked: %+v", defs)
	}
	draftAction(t, s, draft, "publish", http.StatusOK)
	defs := read()
	if len(defs.Workflows) != 1 || len(defs.Triggers) != 1 || len(defs.Workflows["build"].Triggers) != 1 || defs.Workflows["build"].Triggers[0].Endpoint != "source" {
		t.Fatalf("published definitions = %+v", defs)
	}
	draft = createDraft(t, s)
	delete(draft.Definitions.Workflows, "build")
	draft.Definitions.Triggers["source"] = definitions.EndpointDeclaration{Path: "/api/v1/hooks/changed"}
	saveDraft(t, s, draft)
	defs = read()
	if len(defs.Workflows) != 1 || defs.Triggers["source"].Path != "/api/v1/hooks/source" {
		t.Fatalf("later draft changed published read: %+v", defs)
	}
}

func TestDefinitionsAPI_PreservesRunLimitsAndChecksSharedGroupLimit(t *testing.T) {
	s := definitionServer(t)
	draft := createDraft(t, s)
	draft.Definitions.Workflows["build"] = api.WorkflowSpec{ConcurrencyGroup: "project", MaxConcurrentRuns: 2, MaxConcurrentGroupRuns: 3, Steps: []api.WorkflowStep{{Name: "compile"}}}
	draft.Definitions.Workflows["release"] = api.WorkflowSpec{ConcurrencyGroup: "project", MaxConcurrentRuns: 1, MaxConcurrentGroupRuns: 4, Steps: []api.WorkflowStep{{Name: "ship"}}}
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "validate", http.StatusBadRequest)
	draftAction(t, s, draft, "publish", http.StatusBadRequest)
	release := draft.Definitions.Workflows["release"]
	release.MaxConcurrentGroupRuns = 3
	draft.Definitions.Workflows["release"] = release
	draft = saveDraft(t, s, draft)
	if draft.Definitions.Workflows["build"].MaxConcurrentRuns != 2 || draft.Definitions.Workflows["build"].MaxConcurrentGroupRuns != 3 {
		t.Fatalf("draft lost run limits: %+v", draft)
	}
	draftAction(t, s, draft, "validate", http.StatusNoContent)
	draftAction(t, s, draft, "publish", http.StatusOK)
	var published api.WorkflowDefinition
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/workflows/build", nil, http.StatusOK), &published); err != nil {
		t.Fatal(err)
	}
	if published.Definition.MaxConcurrentRuns != 2 || published.Definition.MaxConcurrentGroupRuns != 3 {
		t.Fatalf("published run limits = %+v", published.Definition)
	}
	stored, err := s.engine.GetWorkflow(t.Context(), "build")
	if err != nil || stored.Spec.MaxConcurrentRuns != 2 || stored.Spec.MaxConcurrentGroupRuns != 3 {
		t.Fatalf("stored run limits = %+v, %v", stored.Spec, err)
	}
}

func TestDefinitionsAPI_PromptsSurvivePublication(t *testing.T) {
	s := definitionServer(t)
	draft := createDraft(t, s)
	job := api.WorkflowJob{
		Image: "alpine", Commands: []definitions.Command{
			{Run: new("git diff > changes")},
			{Agent: new("agent --prompt {{prompt}}"), Input: "env", Prompt: definitions.Text("Review the supplied patch.\nExplain the risks.")},
			{Agent: new("agent"), Input: "stdin", Prompt: definitions.Text("Summarise what you found.")},
		},
	}
	draft.Definitions.Workflows["review"] = api.WorkflowSpec{Steps: []api.WorkflowStep{{Name: "review", Jobs: []string{"review"}}}, Jobs: map[string]api.WorkflowJob{"review": job}}
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "validate", http.StatusNoContent)
	draftAction(t, s, draft, "publish", http.StatusOK)

	var published api.WorkflowDefinition
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/workflows/review", nil, http.StatusOK), &published); err != nil {
		t.Fatal(err)
	}
	got := published.Definition.Jobs["review"]
	if !reflect.DeepEqual(got.Commands, job.Commands) {
		t.Fatalf("job changed: %+v", got)
	}

	stored, err := s.engine.GetWorkflow(t.Context(), "review")
	if err != nil {
		t.Fatal(err)
	}
	spec := stored.Spec.Steps[0].Jobs[0].Spec
	if !reflect.DeepEqual(spec.Commands, job.Commands) || spec.CommandCount() != 3 {
		t.Fatalf("executable prompts missing: %+v", spec)
	}

	// Incomplete agent instructions can be saved, but not published.
	draft = createDraft(t, s)
	job.Commands[1].Input = ""
	draft.Definitions.Workflows["review"] = api.WorkflowSpec{Steps: []api.WorkflowStep{{Name: "review", Jobs: []string{"review"}}}, Jobs: map[string]api.WorkflowJob{"review": job}}
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusBadRequest)
}

func TestDefinitionsAPI_LocalJobsAreCapturedAndReusable(t *testing.T) {
	s := definitionServer(t)
	draft := createDraft(t, s)
	job := api.WorkflowJob{Image: "alpine", Commands: []definitions.Command{{Run: new("true")}}}
	draft.Definitions.Workflows["build"] = api.WorkflowSpec{
		Steps: []api.WorkflowStep{
			{Name: "first", Jobs: []string{"check"}},
			{Name: "second", Before: "check", After: "finish"},
		},
		Jobs: map[string]api.WorkflowJob{"check": job, "finish": job, "unused": job},
	}
	draft = saveDraft(t, s, draft)
	if len(draft.Definitions.Workflows["build"].Jobs) != 3 {
		t.Fatal("saving discarded unused job declarations")
	}
	draftAction(t, s, draft, "publish", http.StatusOK)
	run, err := s.engine.CreateRun(t.Context(), workflow.RunRequest{WorkflowID: "build", Element: workflow.Element{Type: "repo", ID: "one"}})
	if err != nil {
		t.Fatal(err)
	}
	var captured api.WorkflowDefinition
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/runs/"+run.ID+"/workflow", nil, http.StatusOK), &captured); err != nil {
		t.Fatal(err)
	}
	if len(captured.Definition.Jobs) != 3 || captured.Definition.Jobs["unused"].Image != "alpine" {
		t.Fatalf("snapshot lost local declarations: %+v", captured)
	}
	resolved := workflowSpec(captured.Definition, api.Definitions{})
	if !resolved.Steps[0].Jobs[0].SetsOutput || resolved.Steps[1].Prepare.SetsOutput || !resolved.Steps[1].WrapUpJob.SetsOutput {
		t.Fatalf("output ownership leaked between uses: %+v", resolved.Steps)
	}
}

func TestDefinitionsAPI_RejectsInvalidLocalJobs(t *testing.T) {
	for _, tc := range []struct {
		name string
		step api.WorkflowStep
		jobs map[string]api.WorkflowJob
	}{
		{"missing job", api.WorkflowStep{Name: "work", Jobs: []string{"missing"}}, nil},
		{"missing before", api.WorkflowStep{Name: "work", Before: "missing"}, nil},
		{"missing after", api.WorkflowStep{Name: "work", After: "missing"}, nil},
		{"unused invalid access", api.WorkflowStep{Name: "work"}, map[string]api.WorkflowJob{"unused": {Image: "alpine", Commands: []definitions.Command{{Run: new("true")}}, Access: objects.Access{Read: objects.ReadAccess{Objects: []objects.Scope{"neighbor"}}}}}},
		{"unused invalid command", api.WorkflowStep{Name: "work"}, map[string]api.WorkflowJob{"unused": {Image: "alpine", Commands: []definitions.Command{{Run: new("true"), Agent: new("agent"), Input: "stdin", Prompt: definitions.Text("Review.")}}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := definitionServer(t)
			draft := createDraft(t, s)
			draft.Definitions.Workflows["build"] = api.WorkflowSpec{Steps: []api.WorkflowStep{tc.step}, Jobs: tc.jobs}
			draft = saveDraft(t, s, draft)
			draftAction(t, s, draft, "validate", http.StatusBadRequest)
			draftAction(t, s, draft, "publish", http.StatusBadRequest)
		})
	}
}

func TestDefinitionsAPI_RejectsObsoleteJobAndCommandForms(t *testing.T) {
	for _, spec := range []string{
		`{"secrets":{"env":{"TOKEN":"token"}},"steps":[]}`,
		`{"steps":[{"name":"work","variables":{"files":{"config":"config"}}}]}`,
		`{"steps":[],"jobs":{"code":{"variables":{"env":{"URL":"url"}}}}}`,
		`{"env":{"TOKEN":{"secret":"token","variable":"config"}},"steps":[]}`,
		`{"steps":[{"name":"work","jobs":[{"name":"code","image":"alpine","commands":[{"run":"true"}]}]}]}`,
		`{"steps":[{"name":"work","before":{"name":"prepare","image":"alpine","commands":[{"run":"true"}]}}]}`,
		`{"steps":[{"name":"work","jobs":["code"]}],"jobs":{"code":{"image":"alpine","commands":[{"type":"cmd","command":"true"}]}}}`,
		`{"steps":[],"jobs":{"code":{"access":{"objects":{"read":[]}}}}}`,
		`{"steps":[],"jobs":{"code":{"access":{"read":{"memory":false}}}}}`,
		`{"steps":[],"jobs":{"code":{"secrets":{"TOKEN":"token"}}}}`,
		`{"steps":[],"jobs":{"code":{"secretFiles":[{"secret":"token","path":"token"}]}}}`,
		`{"steps":[],"jobs":{"code":{"secrets":{"files":{"token":{"secret":"token","mode":"0400"}}}}}}`,
	} {
		s := definitionServer(t)
		draft := createDraft(t, s)
		body := json.RawMessage(`{"definitions":{"workflows":{"build":` + spec + `},"triggers":{}}}`)
		definitionRequest(t, s, http.MethodPut, "/api/v1/definitions/drafts/"+draft.ID, body, http.StatusUnprocessableEntity)
	}
}

func TestDefinitionsAPI_PreservesEmptyCommandDrafts(t *testing.T) {
	for _, command := range []definitions.Command{
		{Run: new("")},
		{Agent: new(""), Input: "stdin", Prompt: definitions.Text("Review.")},
		{Run: new(""), Agent: new("agent"), Input: "stdin", Prompt: definitions.Text("Review.")},
	} {
		s := definitionServer(t)
		draft := createDraft(t, s)
		draft.Definitions.Workflows["build"] = api.WorkflowSpec{
			Steps: []api.WorkflowStep{{Name: "work", Jobs: []string{"code"}}},
			Jobs: map[string]api.WorkflowJob{"code": {
				Image: "alpine", Commands: []definitions.Command{command},
			}},
		}
		draft = saveDraft(t, s, draft)
		got := draft.Definitions.Workflows["build"].Jobs["code"].Commands[0]
		if !reflect.DeepEqual(got, command) {
			t.Fatalf("draft changed command presence: got %+v, want %+v", got, command)
		}
		draftAction(t, s, draft, "publish", http.StatusBadRequest)
	}
}

func TestDefinitionsAPIRejectsNestedTransitionDestination(t *testing.T) {
	s := definitionServer(t)
	draft := createDraft(t, s)
	definitionRequest(t, s, http.MethodPut, "/api/v1/definitions/drafts/"+draft.ID,
		map[string]any{"definitions": map[string]any{"workflows": map[string]any{
			"build": map[string]any{"steps": []any{map[string]any{
				"name": "compile", "transitions": []any{map[string]any{
					"on": "again", "to": map[string]any{"step": "compile"},
				}},
			}}},
		}, "triggers": map[string]any{}}}, http.StatusUnprocessableEntity)
}

func TestDefinitionsAPI_RefusesStoredValuesThatWouldLoseASource(t *testing.T) {
	for _, job := range []definitions.Job{
		{Env: map[string]string{"TOKEN": "literal"}, Secrets: map[string]string{"TOKEN": "key"}},
		{SecretFiles: []definitions.SecretFile{{Path: "key", Secret: "key"}}, VariableFiles: []definitions.VariableFile{{Path: "key", Variable: "config"}}},
		{SecretFiles: []definitions.SecretFile{{Path: "key", Secret: "first"}, {Path: "key", Secret: "second"}}},
		{VariableFiles: []definitions.VariableFile{{Path: "config", Variable: "first"}, {Path: "config", Variable: "second"}}},
	} {
		s := definitionServer(t)
		draft, err := s.definitionsStore.CreateDraft(t.Context(), definitions.DraftEdit{})
		if err != nil {
			t.Fatal(err)
		}
		draft.Definitions.Workflows["old"] = workflow.Spec[definitions.Job]{Jobs: map[string]workflow.Job[definitions.Job]{"job": {Name: "job", Spec: job}}}
		if _, err := s.definitionsStore.SaveDraft(t.Context(), draft.ID, draft.Definitions, draft.Revision, definitions.DraftEdit{}); err != nil {
			t.Fatal(err)
		}
		body := definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/drafts/"+draft.ID, nil, http.StatusConflict)
		if !strings.Contains(string(body), "stored destination") || !strings.Contains(string(body), draft.ID) {
			t.Fatalf("missing explanation: %s", body)
		}
		stored, err := s.definitionsStore.GetDraft(t.Context(), draft.ID)
		if err != nil || !reflect.DeepEqual(stored.Definitions, draft.Definitions) {
			t.Fatalf("read changed the draft: %v", err)
		}
	}
}

func TestDefinitionsAPI_PreservesUnfinishedReferencesInDrafts(t *testing.T) {
	s := definitionServer(t)
	draft := createDraft(t, s)
	spec := api.WorkflowSpec{
		WorkflowDefaults: api.WorkflowDefaults{Image: "alpine", Env: map[string]api.WorkflowValue{"TOKEN": {Secret: new("")}}},
		Steps:            []api.WorkflowStep{{Name: "build", Jobs: []string{"build"}, WorkflowDefaults: api.WorkflowDefaults{Env: map[string]api.WorkflowValue{"URL": {Variable: new("")}}}}},
		Jobs:             map[string]api.WorkflowJob{"build": {Commands: []definitions.Command{{Run: new("true")}}, Files: map[string]api.WorkflowFile{"key": {WorkflowValue: api.WorkflowValue{Secret: new("")}}, "config": {WorkflowValue: api.WorkflowValue{Variable: new("")}}, "empty": {WorkflowValue: api.WorkflowValue{Literal: ""}}}}},
	}
	draft.Definitions.Workflows["build"] = spec
	draft = saveDraft(t, s, draft)
	saved := draft.Definitions.Workflows["build"]
	if !reflect.DeepEqual(saved.Env, spec.Env) || !reflect.DeepEqual(saved.Steps[0].Env, spec.Steps[0].Env) || !reflect.DeepEqual(saved.Jobs["build"].Files, spec.Jobs["build"].Files) {
		t.Fatal("saving a draft lost the source of an empty reference")
	}
	draftAction(t, s, draft, "validate", http.StatusBadRequest)
	draftAction(t, s, draft, "publish", http.StatusBadRequest)
}

func TestDefinitionsAPI_PublishesEndTransition(t *testing.T) {
	s := definitionServer(t)
	draft := createDraft(t, s)
	transition := api.WorkflowTransition{On: "skip", End: true}
	draft.Definitions.Workflows["finish"] = api.WorkflowSpec{Steps: []api.WorkflowStep{
		{Name: "check", Transitions: []api.WorkflowTransition{transition}},
		{Name: "later"},
	}}
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "validate", http.StatusNoContent)
	draftAction(t, s, draft, "publish", http.StatusOK)
	var published api.WorkflowDefinition
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/workflows/finish", nil, http.StatusOK), &published); err != nil {
		t.Fatal(err)
	}
	if got := published.Definition.Steps[0].Transitions[0]; got != transition {
		t.Fatalf("end changed on publication: %+v", got)
	}
	draft = createDraft(t, s)
	spec := draft.Definitions.Workflows["finish"]
	spec.Steps[0].Transitions[0].Step = "later"
	draft.Definitions.Workflows["finish"] = spec
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "validate", http.StatusBadRequest)
}
