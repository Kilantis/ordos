//go:build integration

package main

import (
	"encoding/json"
	"net/http"
	"testing"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/hooks"
	"code.kilantis.com/ordos/internal/objects"
	objectstore "code.kilantis.com/ordos/internal/objects/store"
	repositoryhooks "code.kilantis.com/ordos/internal/repository/hooks"
	"code.kilantis.com/ordos/internal/workflow"
)

func TestHookAdmission_RetryAfterInputFailureAndImmutableAggregatedInputs(t *testing.T) {
	s := definitionServer(t)
	_, err := publishTestEndpoint(t, s, "source", definitions.EndpointDeclaration{Path: "/api/v1/hooks/source", Proof: definitions.ProofDeclaration{Type: hooks.ProofNone}, Triggers: map[string]hooks.Trigger{"push": {When: "true", Identifier: `"repo/one"`, Event: "push"}}})
	if err != nil {
		t.Fatal(err)
	}
	publishTestWorkflow(t, s, "build", api.WorkflowSpec{
		Aggregate: true, Steps: []api.WorkflowStep{{Name: "compile"}},
		Triggers: []api.TriggerSubscription{{Endpoint: "source", Trigger: "push"}},
	})
	workingObjects := s.objects
	closed, err := blobstore.OnDisk(blobstore.Disk{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	s.objects = objectstore.New(s.database, closed.Files(), s.activity)
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	definitionRequest(t, s, http.MethodPost, "/api/v1/hooks/source", map[string]int{"version": 1}, http.StatusInternalServerError)
	page, err := s.engine.ListRuns(t.Context(), workflow.RunQuery{Limit: 10})
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("failed input published a run: %+v, %v", page, err)
	}
	s.objects = workingObjects
	definitionRequest(t, s, http.MethodPost, "/api/v1/hooks/source", map[string]int{"version": 1}, http.StatusAccepted)
	definitionRequest(t, s, http.MethodPost, "/api/v1/hooks/source", map[string]int{"version": 1}, http.StatusAccepted)
	definitionRequest(t, s, http.MethodPost, "/api/v1/hooks/source", map[string]int{"version": 2}, http.StatusAccepted)
	page, err = s.engine.ListRuns(t.Context(), workflow.RunQuery{Limit: 10})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("want one aggregate: %+v, %v", page, err)
	}
	run := page.Items[0]
	if len(run.Spec.Events) != 2 {
		t.Fatalf("events = %+v, want two distinct deliveries", run.Spec.Events)
	}
	for _, event := range run.Spec.Events {
		if event.Source.Kind != "hook" || event.Source.Path != "/api/v1/hooks/source" || event.Source.ID == "" || event.At.IsZero() {
			t.Fatalf("missing provenance: %+v", event)
		}
	}
	for index, event := range run.Spec.Events {
		if got := inputPayloadVersion(t, s, event); got != index+1 {
			t.Fatalf("input %d version = %d", index, got)
		}
	}
}

func TestHookAdmission_SelectedKeyDeduplicatesAfterBodyExpressionChanges(t *testing.T) {
	s := definitionServer(t)
	declaration := definitions.EndpointDeclaration{
		Path: "/api/v1/hooks/source", Proof: definitions.ProofDeclaration{Type: hooks.ProofNone},
		Triggers: map[string]hooks.Trigger{"push": {When: "true", Identifier: `"repo/one"`, Event: "push", Body: "body.payload", DedupKey: "body.delivery"}},
	}
	endpoint, err := publishTestEndpoint(t, s, "source", declaration)
	if err != nil {
		t.Fatal(err)
	}
	publishTestWorkflow(t, s, "build", api.WorkflowSpec{
		Aggregate: true, Steps: []api.WorkflowStep{{Name: "compile"}},
		Triggers: []api.TriggerSubscription{{Endpoint: "source", Trigger: "push"}},
	})
	definitionRequest(t, s, http.MethodPost, "/api/v1/hooks/source", map[string]any{
		"delivery": "first", "payload": map[string]int{"version": 1},
	}, http.StatusAccepted)

	// Recreate the receiver against the same SQL store and change the body
	// projection. Neither payload bytes nor expression text identifies a delivery.
	s.receiver = hooks.New(&runsPort{engine: s.engine, server: s}, repositoryhooks.NewStore(s.database))
	trigger := declaration.Triggers["push"]
	trigger.Body = "body.alternative"
	declaration.Triggers["push"] = trigger
	if _, err := publishTestEndpoint(t, s, endpoint.ID, declaration); err != nil {
		t.Fatal(err)
	}
	definitionRequest(t, s, http.MethodPost, "/api/v1/hooks/source", map[string]any{
		"delivery": "first", "alternative": map[string]int{"version": 2},
	}, http.StatusAccepted)
	definitionRequest(t, s, http.MethodPost, "/api/v1/hooks/source", map[string]any{
		"delivery": "second", "alternative": map[string]int{"version": 3},
	}, http.StatusAccepted)

	page, err := s.engine.ListRuns(t.Context(), workflow.RunQuery{Limit: 10})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("want one aggregated run: %+v, %v", page, err)
	}
	run := page.Items[0]
	if len(run.Spec.Events) != 2 {
		t.Fatalf("want first delivery and distinct second delivery, got %+v", run.Spec.Events)
	}
	if first, second := inputPayloadVersion(t, s, run.Spec.Events[0]), inputPayloadVersion(t, s, run.Spec.Events[1]); first != 1 || second != 3 {
		t.Fatalf("deduplication replaced the first input or lost the distinct delivery: %d, %d", first, second)
	}
}

func inputPayloadVersion(t *testing.T, s *server, event workflow.Event) int {
	t.Helper()
	body, _, err := s.objects.Open(t.Context(), objects.Address{Namespace: event.Key, Key: "payload"}, "", objects.Range{Length: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	var payload struct {
		Version int `json:"version"`
	}
	if err := json.NewDecoder(body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	return payload.Version
}

func publishTestEndpoint(t *testing.T, s *server, id string, declaration definitions.EndpointDeclaration) (definitions.HookEndpoint, error) {
	t.Helper()
	draft := createDraft(t, s)
	draft.Definitions.Triggers[id] = declaration
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusOK)
	return s.definitionsStore.GetTrigger(t.Context(), id)
}

// publishTestWorkflow publishes a workflow declaration through the shared
// draft/publish flow, so any trigger subscription it declares links to
// a hook endpoint published in an earlier or later call.
func publishTestWorkflow(t *testing.T, s *server, id string, spec api.WorkflowSpec) {
	t.Helper()
	draft := createDraft(t, s)
	draft.Definitions.Workflows[id] = spec
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusOK)
}

func TestOnlyAdmittedPayloadsAreCatalogued(t *testing.T) {
	s := definitionServer(t)
	addSteps(t, s, "build", workflow.Step[definitions.Job]{Name: "work", Jobs: []workflow.Job[definitions.Job]{declared("code", true)}})
	port := runsPort{engine: s.engine, server: s}
	for _, tc := range []struct {
		key, body, workflow string
		accepted, kept      bool
	}{
		{"first", "original", "build", true, true}, {"first", "changed", "build", true, false}, {"invalid", "orphan", "missing", false, false}, {"second", "original", "build", true, true},
	} {
		_, err := port.CreateRun(t.Context(), hooks.RunRequest{Workflow: tc.workflow, Event: "push", Element: hooks.Element{Type: "ticket", ID: "one"}}, hooks.Delivery{Key: tc.key, Body: []byte(tc.body)})
		if (err == nil) != tc.accepted {
			t.Fatalf("%s: %v", tc.key, err)
		}
		files, err := s.listFiles(t.Context(), payloadNamespace([]byte(tc.body)), "")
		if err != nil || (len(files) == 1) != tc.kept {
			t.Errorf("%s: files=%v, error=%v", tc.body, files, err)
		}
	}
}
