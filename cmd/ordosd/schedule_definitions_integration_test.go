//go:build integration

package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/hooks"
	"code.kilantis.com/ordos/internal/objects"
)

func TestScheduleDefinitionsPublishAndValidate(t *testing.T) {
	s := definitionServer(t)
	draft := createDraft(t, s)
	draft.Definitions.Workflows = map[string]api.WorkflowSpec{
		"refresh-index": elementWorkflow(objects.Access{}, api.TriggerSubscription{Endpoint: "maintenance", Trigger: "daily", Step: "work"}),
	}
	daily := hooks.Trigger{Cron: "0 7 * * *", Timezone: "Europe/Paris", Element: "maintenance/daily"}
	draft.Definitions.Triggers = map[string]definitions.EndpointDeclaration{
		"maintenance": {Source: definitions.ScheduleSource, Triggers: map[string]hooks.Trigger{"daily": daily}},
	}
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusOK)
	const path = "/api/v1/definitions/triggers/maintenance"
	checkPublished := func(t *testing.T) {
		t.Helper()
		var result api.HookEndpoint
		if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, path, nil, http.StatusOK), &result); err != nil {
			t.Fatal(err)
		}
		if result.Definition.Source != definitions.ScheduleSource || result.Definition.Triggers["daily"] != daily {
			t.Fatalf("published definition = %+v, want schedule with daily trigger %+v", result.Definition, daily)
		}
	}
	checkPublished(t)

	draft = createDraft(t, s)
	maintenance := draft.Definitions.Triggers["maintenance"]
	maintenance.Triggers["daily"] = hooks.Trigger{
		Cron: "0 25 * * *", Timezone: "Local", Element: "maintenance/a/b",
	}
	workflow := draft.Definitions.Workflows["refresh-index"]
	workflow.Triggers[0].Trigger = "missing"
	draft.Definitions.Workflows["refresh-index"] = workflow
	draft = saveDraft(t, s, draft)
	rejected := definitionRequest(t, s, http.MethodPost, "/api/v1/definitions/drafts/"+draft.ID+":publish?etag="+draft.ETag, nil, http.StatusBadRequest)
	for _, field := range []string{
		"triggers.maintenance.triggers.daily.cron",
		"triggers.maintenance.triggers.daily.timezone",
		"triggers.maintenance.triggers.daily.element",
		"workflows.refresh-index.triggers[0].trigger",
	} {
		if !bytes.Contains(rejected, []byte(field)) {
			t.Errorf("missing fault for %s in %s", field, rejected)
		}
	}
	checkPublished(t)
}
