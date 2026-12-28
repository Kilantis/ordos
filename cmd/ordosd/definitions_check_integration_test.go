//go:build integration

package main

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
)

func TestValidateDefinitionsWithoutADraft(t *testing.T) {
	s := definitionServer(t)
	putTestSecrets(t, s, map[string]string{"stored-key": "value"})
	const path = "/api/v1/definitions:validate"
	complete := api.DefinitionsCandidate{
		Definitions: api.Definitions{Workflows: map[string]api.WorkflowSpec{"build": withDescriptions(api.WorkflowSpec{
			Steps: []api.WorkflowStep{{Name: "work", Jobs: []string{"check"}}},
			Jobs: map[string]api.WorkflowJob{"check": {
				Image: "alpine", Commands: []definitions.Command{{Run: new("true")}},
				Env:   map[string]api.WorkflowValue{"KEY": {Secret: new("new-key")}, "STORED": {Secret: new("stored-key")}, "REGION": {Parameter: new("region")}},
				Files: map[string]api.WorkflowFile{"/work/tool": {Resource: new("tools/check.sh")}},
			}},
		})}},
		Resources: []string{"tools/check.sh"}, ChangedResources: []string{"tools/check.sh"},
		Secrets: []string{"new-key", "unrelated"}, Parameters: []string{"region"},
	}
	for missing, remove := range map[string]func(*api.DefinitionsCandidate){
		"new-key":        func(c *api.DefinitionsCandidate) { c.Secrets = nil },
		"region":         func(c *api.DefinitionsCandidate) { c.Parameters = nil },
		"tools/check.sh": func(c *api.DefinitionsCandidate) { c.Resources = nil },
	} {
		candidate := complete
		remove(&candidate)
		if refused := string(definitionRequest(t, s, http.MethodPost, path, candidate, http.StatusBadRequest)); !strings.Contains(refused, missing) {
			t.Errorf("the refusal does not name %s: %s", missing, refused)
		}
	}
	check := decode[api.DraftCheck](t, definitionRequest(t, s, http.MethodPost, path, complete, http.StatusOK))
	if !slices.Equal(check.Secrets, []string{"new-key", "stored-key"}) || !slices.Equal(check.Parameters, []string{"region"}) {
		t.Errorf("credentials used = %v, %v", check.Secrets, check.Parameters)
	}
	if want := []api.AffectedPath{{Path: "workflows/build/"}}; !slices.Equal(check.Affected, want) {
		t.Errorf("affected = %v, want %v", check.Affected, want)
	}
	// The check leaves nothing behind.
	definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/workflows/build", nil, http.StatusNotFound)
	if drafts := decode[api.DefinitionsDraftList](t, definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/drafts", nil, http.StatusOK)); len(drafts.Items) != 0 {
		t.Errorf("drafts = %+v", drafts.Items)
	}
}

func TestValidateDefinitionsRefusesMisspelledFields(t *testing.T) {
	s := definitionServer(t)
	definitionRequest(t, s, http.MethodPost, "/api/v1/definitions:validate", map[string]any{"definitions": map[string]any{"workflwos": map[string]any{}}}, http.StatusUnprocessableEntity)
}

func TestDiscardDraftOnlyAtExpectedRevision(t *testing.T) {
	s := definitionServer(t)
	draft := createDraft(t, s)
	path := "/api/v1/definitions/drafts/" + draft.ID + "?etag="
	next := saveDraft(t, s, draft)
	definitionRequest(t, s, http.MethodDelete, path+draft.ETag, nil, http.StatusConflict)
	definitionRequest(t, s, http.MethodDelete, path+next.ETag, nil, http.StatusNoContent)
}
