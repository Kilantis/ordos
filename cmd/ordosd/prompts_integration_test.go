//go:build integration

package main

import (
	"encoding/json"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
)

func TestPrompts_ProjectPromptsTravelWithTheVersion(t *testing.T) {
	s := definitionServer(t)
	project := map[string]string{"vocabulary.md": "Say knowledge base.\n", "tone": "Be brief."}
	draft := createDraft(t, s)
	draft.Definitions.Prompts = project
	draft.Definitions.Context = definitions.Prompt{{Name: "vocabulary.md"}}
	draft.Definitions.Workflows["build"] = api.WorkflowSpec{
		WorkflowDefaults: api.WorkflowDefaults{Files: map[string]api.WorkflowFile{"~/AGENTS.md": {Prompt: definitions.Prompt{{Name: "tone"}, {Text: "Answer in French."}}}}},
		Prompts:          map[string]string{"tone": "Be thorough."},
		Steps:            []api.WorkflowStep{{Name: "write", Jobs: []string{"write"}}},
		Jobs: map[string]api.WorkflowJob{"write": {Image: "agent", Commands: []definitions.Command{
			{Agent: new("agent"), Input: "stdin", Prompt: definitions.Prompt{{Name: "tone"}, {Text: "Write it."}}},
		}}},
	}
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusOK)

	var published api.Definitions
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/definitions", nil, http.StatusOK), &published); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(published.Prompts, project) || !reflect.DeepEqual(published.Context, definitions.Prompt{{Name: "vocabulary.md"}}) {
		t.Fatalf("published prompts = %v, context = %v", published.Prompts, published.Context)
	}
	if got := published.Workflows["build"].Jobs["write"].Commands[0].Prompt; !reflect.DeepEqual(got, definitions.Prompt{{Name: "tone"}, {Text: "Write it."}}) {
		t.Fatalf("the declaration lost its references: %#v", got)
	}
	definition, err := s.engine.GetWorkflow(t.Context(), "build")
	if err != nil {
		t.Fatal(err)
	}
	job := definition.Spec.Steps[0].Jobs[0].Spec
	if body, _ := job.Commands[0].Prompt.Body(); body != "Say knowledge base.\n\nBe thorough.\n\nWrite it." {
		t.Fatalf("resolved prompt = %q", body)
	}
	if job.Files["~/AGENTS.md"] != "Be thorough.\n\nAnswer in French." {
		t.Fatalf("resolved file = %q", job.Files["~/AGENTS.md"])
	}

	draft = createDraft(t, s)
	if !maps.Equal(draft.Definitions.Prompts, project) || len(draft.Definitions.Context) != 1 {
		t.Fatalf("a new draft starts with prompts %v and context %v", draft.Definitions.Prompts, draft.Definitions.Context)
	}
	draft.Definitions.Prompts = map[string]string{"vocabulary.md": "Say documentation.", "tone": "Be brief."}
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusOK)
	var first api.DefinitionsVersion
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/versions/1", nil, http.StatusOK), &first); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(first.Definitions.Prompts, project) {
		t.Fatalf("version 1 prompts = %v", first.Definitions.Prompts)
	}
	if definition, err = s.engine.GetWorkflow(t.Context(), "build"); err != nil {
		t.Fatal(err)
	}
	if body, _ := definition.Spec.Steps[0].Jobs[0].Spec.Commands[0].Prompt.Body(); !strings.HasPrefix(body, "Say documentation.\n\n") {
		t.Fatalf("version 2 prompt = %q", body)
	}

	draft = createDraft(t, s)
	draft.Definitions.Context = definitions.Prompt{{Name: "absent"}}
	draft = saveDraft(t, s, draft)
	if body := string(definitionRequest(t, s, http.MethodPost, "/api/v1/definitions/drafts/"+draft.ID+":publish?etag="+draft.ETag, nil, http.StatusBadRequest)); !strings.Contains(body, `"field":"context"`) {
		t.Fatalf("unknown context prompt refusal = %s", body)
	}
	var drafts api.DefinitionsDraftList
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/drafts", nil, http.StatusOK), &drafts); err != nil {
		t.Fatal(err)
	}
	for _, listed := range drafts.Items {
		if listed.ID != draft.ID {
			continue
		}
		if listed.Changes == nil || *listed.Changes != 1 {
			t.Fatalf("expected one context change in draft %s: %+v", draft.ID, listed)
		}
		return
	}
	t.Fatalf("draft %s missing from the list", draft.ID)
}
