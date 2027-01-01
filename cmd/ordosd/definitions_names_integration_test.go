//go:build integration

package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/hooks"
	"code.kilantis.com/ordos/internal/workflow"
)

// Names travel with the definitions and the run copies; identifiers are checked
// before publication.
func TestDefinitionsAPI_NamesAndIdentifiers(t *testing.T) {
	s := definitionServer(t)
	draft := createDraft(t, s)
	job := api.WorkflowJob{Image: "alpine", Commands: []definitions.Command{{Run: new("true")}}}
	spec := func(name string) api.WorkflowSpec {
		return api.WorkflowSpec{Name: name, Steps: []api.WorkflowStep{{Name: "read", Jobs: []string{"read"}}}, Jobs: map[string]api.WorkflowJob{"read": job}}
	}
	trigger := func(name, path string) definitions.EndpointDeclaration {
		return definitions.EndpointDeclaration{Name: name, Path: path, Proof: definitions.ProofDeclaration{Type: hooks.ProofNone}, Triggers: map[string]hooks.Trigger{"push": {When: "true", Identifier: `"repo/one"`}}}
	}
	draft.Definitions.Workflows["review"] = spec("Revue des changements")
	draft.Definitions.Workflows["plain"] = spec("")
	draft.Definitions.Workflows["team/review"] = spec("Team review")
	draft.Definitions.Workflows["Build"] = spec("")
	draft.Definitions.Triggers["forge"] = trigger("Forge", "/api/v1/hooks/forge")
	draft.Definitions.Triggers["Old_Style"] = trigger("", "/api/v1/hooks/old")
	draft.Definitions.Workflows["long"] = spec(strings.Repeat("n", definitions.MaxNameLength+1))
	draft = saveDraft(t, s, draft)
	refusal := string(definitionRequest(t, s, http.MethodPost, "/api/v1/definitions/drafts/"+draft.ID+":validate", nil, http.StatusBadRequest))
	for _, field := range []string{"workflows.Build.id", "triggers.Old_Style.id", "workflows.long.name"} {
		if !strings.Contains(refusal, `"`+field+`"`) {
			t.Errorf("check refusal lacks %s: %s", field, refusal)
		}
	}
	draftAction(t, s, draft, "publish", http.StatusBadRequest)

	delete(draft.Definitions.Workflows, "Build")
	delete(draft.Definitions.Workflows, "long")
	delete(draft.Definitions.Triggers, "Old_Style")
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusOK)

	for id, want := range map[string]string{"review": "Revue des changements", "plain": "", "team/review": "Team review"} {
		var published api.WorkflowDefinition
		if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/workflows/"+url.PathEscape(id), nil, http.StatusOK), &published); err != nil {
			t.Fatal(err)
		}
		if published.Definition.Name != want {
			t.Errorf("workflow %s name = %q, want %q", id, published.Definition.Name, want)
		}
	}
	var plain struct {
		Workflow map[string]json.RawMessage `json:"workflow"`
	}
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/workflows/plain", nil, http.StatusOK), &plain); err != nil {
		t.Fatal(err)
	}
	if name, shown := plain.Workflow["name"]; shown {
		t.Errorf("a workflow without a name shows %s", name)
	}
	var forge api.HookEndpoint
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/triggers/forge", nil, http.StatusOK), &forge); err != nil {
		t.Fatal(err)
	}
	if forge.Definition.Name != "Forge" {
		t.Errorf("trigger name = %q, want Forge", forge.Definition.Name)
	}

	// A run keeps the name its workflow had when it was created.
	run, err := s.engine.CreateRun(t.Context(), workflow.RunRequest{WorkflowID: "review", Element: workflow.Element{Type: "repo", ID: "one"}})
	if err != nil {
		t.Fatal(err)
	}
	draft = createDraft(t, s)
	draft.Definitions.Workflows["review"] = spec("Revue")
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusOK)
	var captured api.WorkflowDefinition
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/runs/"+run.ID+"/workflow", nil, http.StatusOK), &captured); err != nil {
		t.Fatal(err)
	}
	if captured.Definition.Name != "Revue des changements" {
		t.Errorf("run copy name = %q, want the name at creation", captured.Definition.Name)
	}
}
