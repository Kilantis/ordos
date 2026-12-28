//go:build integration

package main

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

func TestWorkflowDefaults_PublishAndSnapshot(t *testing.T) {
	s := definitionServer(t)
	draft := createDraft(t, s)
	draft.Definitions.Workflows["review"] = api.WorkflowSpec{
		WorkflowDefaults: api.WorkflowDefaults{Image: "busybox:1", Env: map[string]api.WorkflowValue{"URL": {Literal: "first"}}, Files: map[string]api.WorkflowFile{"~/.gitconfig": {WorkflowValue: api.WorkflowValue{Literal: "original"}}}},
		Prompts:          map[string]string{"review": "Original instructions"},
		Steps:            []api.WorkflowStep{{Name: "review", Jobs: []string{"inspect"}, WorkflowDefaults: api.WorkflowDefaults{Access: objects.Access{Read: objects.ReadAccess{Knowledge: []string{}}}}}},
		Jobs:             map[string]api.WorkflowJob{"inspect": {Commands: []definitions.Command{{Agent: new("cat"), Input: "stdin", Prompt: definitions.Prompt{{Name: "review"}}}}}},
	}
	draft = saveDraft(t, s, draft)
	if draft.Definitions.Workflows["review"].Jobs["inspect"].Image != "" {
		t.Fatal("save expanded the declaration")
	}
	draftAction(t, s, draft, "publish", http.StatusOK)
	run, err := s.engine.CreateRun(t.Context(), workflow.RunRequest{WorkflowID: "review", Element: workflow.Element{Type: "intent", ID: "42"}})
	if err != nil {
		t.Fatal(err)
	}
	next := createDraft(t, s)
	updated := next.Definitions.Workflows["review"]
	updated.Image = "busybox:2"
	updated.Env["URL"] = api.WorkflowValue{Literal: "second"}
	updated.Files["~/.gitconfig"] = api.WorkflowFile{WorkflowValue: api.WorkflowValue{Literal: "changed"}}
	updated.Prompts["review"] = "New instructions"
	next.Definitions.Workflows["review"] = updated
	next = saveDraft(t, s, next)
	draftAction(t, s, next, "publish", http.StatusOK)
	frozen, err := s.engine.GetRunWorkflow(t.Context(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	job := frozen.Spec.Steps[0].Jobs[0].Spec
	if job.Image != "busybox:1" || job.Env["URL"] != "first" || job.Files["~/.gitconfig"] != "original" || !reflect.DeepEqual(job.Commands[0].Prompt, definitions.Text("Original instructions")) || job.Access.Read.Knowledge == nil || len(job.Access.Read.Knowledge) != 0 {
		t.Fatalf("snapshot changed: %+v", job)
	}
	var view api.WorkflowDefinition
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/runs/"+run.ID+"/workflow", nil, http.StatusOK), &view); err != nil {
		t.Fatal(err)
	}
	if view.Definition.Image != "busybox:1" || !reflect.DeepEqual(view.Definition.Jobs["inspect"].Commands[0].Prompt, definitions.Prompt{{Name: "review"}}) || view.Definition.Prompts["review"] != "Original instructions" {
		t.Fatalf("historical declaration changed: %+v", view)
	}
	next = createDraft(t, s)
	delete(next.Definitions.Workflows["review"].Prompts, "review")
	next = saveDraft(t, s, next)
	draftAction(t, s, next, "publish", http.StatusBadRequest)
}
