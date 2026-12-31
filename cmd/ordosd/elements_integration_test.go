//go:build integration

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/elements"
	"code.kilantis.com/ordos/internal/hooks"
	"code.kilantis.com/ordos/internal/objects"
	repositoryhooks "code.kilantis.com/ordos/internal/repository/hooks"
	"code.kilantis.com/ordos/internal/workflow"
)

// elementCallers authenticates the operator fixture and people holding
// narrower grants: a viewer, and a viewer who may also approve entries.
type elementCallers struct{}

func (elementCallers) Identify(_ context.Context, token, origin string) (access.Caller, error) {
	switch token {
	case "test-operator":
		return access.Caller{ID: "operator", Roles: access.Everywhere(access.RoleOperator), Proof: access.ByServiceToken, Origin: origin}, nil
	case "test-viewer":
		return access.Caller{ID: "viewer", Roles: access.Everywhere(access.RoleViewer), Proof: access.ByServiceToken, Origin: origin}, nil
	case "test-approver":
		granted := append(access.RoleViewer.Permissions(), access.ElementsEntriesApprove)
		return access.Caller{ID: "lea", Grants: []access.Grant{{Permissions: granted}}, Proof: access.ByServiceToken, Origin: origin}, nil
	}
	return access.Caller{}, api.Refuse(api.Forbidden, "invalid fixture credential")
}

func elementServer(t *testing.T) *server {
	t.Helper()
	return definitionServer(t, func(o *api.Options) { o.Authenticator = elementCallers{} })
}

// call sends body as JSON with a bearer token and checks the status.
func call(t *testing.T, s *server, token, method, path string, body any, status int) []byte {
	t.Helper()
	var content []byte
	if body != nil {
		var err error
		if content, err = json.Marshal(body); err != nil {
			t.Fatal(err)
		}
	}
	request := httptest.NewRequest(method, path, bytes.NewReader(content))
	request.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response := httptest.NewRecorder()
	s.api.ServeHTTP(response, request)
	if response.Code != status {
		t.Fatalf("%s %s = %d, want %d: %s", method, path, response.Code, status, response.Body.String())
	}
	return response.Body.Bytes()
}

func decode[T any](t *testing.T, data []byte) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatalf("decode %s: %v", data, err)
	}
	return value
}

func workJob(grants objects.Access) definitions.Job {
	return definitions.Job{Image: "alpine", Commands: []definitions.Command{{Run: new("true")}}, Access: grants}
}

// addWorkflow adds a one-step workflow whose job declares grants.
func addWorkflow(t *testing.T, s *server, id string, grants objects.Access, reopens *bool) {
	t.Helper()
	spec := workflow.Spec[definitions.Job]{Reopens: reopens, Steps: []workflow.Step[definitions.Job]{{Name: "work", Jobs: []workflow.Job[definitions.Job]{{Name: "code", Spec: workJob(grants)}}}}}
	if err := s.engine.AddWorkflow(t.Context(), id, spec); err != nil {
		t.Fatal(err)
	}
}

// elementJob starts a run of workflowID for intent/element with a running
// attempt, and returns a token for that attempt.
func elementJob(t *testing.T, s *server, workflowID, element string) (execution, token string) {
	t.Helper()
	run, err := s.engine.CreateRun(t.Context(), workflow.RunRequest{WorkflowID: workflowID, Element: workflow.Element{Type: "intent", ID: element}})
	if err != nil {
		t.Fatal(err)
	}
	definition, err := s.engine.GetWorkflow(t.Context(), workflowID)
	if err != nil {
		t.Fatal(err)
	}
	execution = "attempt-" + run.ID
	attempt := workflow.JobRun[definitions.Job]{ID: execution, Spec: workflow.JobRunSpec[definitions.Job]{RunID: run.ID, WorkflowID: workflowID, StepName: "work", StepEntry: 1, JobName: "code", Attempt: 1, Element: run.Spec.Element, Job: definition.Spec.Steps[0].Jobs[0].Spec},
		Status: workflow.JobRunStatus{State: workflow.JobRunRunning, StateSince: time.Now().UTC()}}
	if err := s.workflows.CreateJobRuns(t.Context(), []workflow.JobRun[definitions.Job]{attempt}); err != nil {
		t.Fatal(err)
	}
	signer, err := access.NewSigner(access.HS256, []byte("test-signing-key"))
	if err != nil {
		t.Fatal(err)
	}
	if token, err = signer.Issue(access.Job{Execution: execution, Run: run.ID, Element: run.Spec.Element.String(), Step: "work", Name: "code"}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	return execution, token
}

// The first run opens an element; a job, a person through the API and a
// later run close and reopen it, unless the run's workflow declares
// reopens: false, and each change keeps its author and note.
func TestElements_StatusFollowsRunsJobsAndPeople(t *testing.T) {
	s := elementServer(t)
	addWorkflow(t, s, "merge", objects.Access{Write: objects.WriteAccess{Element: true}}, nil)
	addWorkflow(t, s, "learn-from-merge", objects.Access{}, new(false))
	execution, token := elementJob(t, s, "merge", "acme-13")
	const element = "/api/v1/elements/intent/acme-13"
	detail := decode[api.ElementDetail](t, call(t, s, "test-operator", http.MethodGet, element, nil, http.StatusOK))
	if detail.Status != "open" || detail.StatusBy.Kind != "run" || detail.StatusBy.Workflow != "merge" || detail.Runs != 1 {
		t.Fatalf("after the first run: %+v", detail)
	}

	call(t, s, token, http.MethodPost, "/api/v1/jobRuns/"+execution+"/element:close", map[string]string{"note": "Merged into main"}, http.StatusOK)
	detail = decode[api.ElementDetail](t, call(t, s, "test-operator", http.MethodGet, element, nil, http.StatusOK))
	if detail.Status != "closed" || detail.StatusBy.Kind != "run" || detail.StatusBy.Job != "code" || detail.StatusNote != "Merged into main" || detail.ClosedAt.IsZero() {
		t.Fatalf("after the job closed it: %+v", detail)
	}
	if _, err := s.engine.CreateRun(t.Context(), workflow.RunRequest{WorkflowID: "learn-from-merge", Element: workflow.Element{Type: "intent", ID: "acme-13"}}); err != nil {
		t.Fatal(err)
	}
	if detail = decode[api.ElementDetail](t, call(t, s, "test-operator", http.MethodGet, element, nil, http.StatusOK)); detail.Status != "closed" || detail.Runs != 2 {
		t.Fatalf("a workflow declaring reopens false reopened it: %+v", detail)
	}

	call(t, s, "test-viewer", http.MethodPost, element+":open", map[string]string{}, http.StatusForbidden)
	detail = decode[api.ElementDetail](t, call(t, s, "test-operator", http.MethodPost, element+":open", map[string]string{"note": "Regression found"}, http.StatusOK))
	if detail.Status != "open" || detail.StatusBy.Kind != "person" || detail.StatusBy.ID != "operator" || detail.StatusNote != "Regression found" || !detail.ClosedAt.IsZero() {
		t.Fatalf("after a person reopened it: %+v", detail)
	}
	call(t, s, "test-operator", http.MethodPost, element+":close", nil, http.StatusOK)
	if _, err := s.engine.CreateRun(t.Context(), workflow.RunRequest{WorkflowID: "merge", Element: workflow.Element{Type: "intent", ID: "acme-13"}}); err != nil {
		t.Fatal(err)
	}
	if detail = decode[api.ElementDetail](t, call(t, s, "test-operator", http.MethodGet, element, nil, http.StatusOK)); detail.Status != "open" || detail.StatusBy.Kind != "run" {
		t.Fatalf("a run did not reopen it: %+v", detail)
	}

	history := decode[struct{ Items []elements.StatusChange }](t, call(t, s, "test-viewer", http.MethodGet, element+"/statuses", nil, http.StatusOK))
	kinds := []string{}
	for _, change := range history.Items {
		kinds = append(kinds, string(change.Status)+" by "+change.Author.Kind)
	}
	if want := []string{"open by run", "closed by person", "open by person", "closed by run", "open by run"}; !slices.Equal(kinds, want) {
		t.Fatalf("history = %v, want %v", kinds, want)
	}

	open := decode[struct{ Items []map[string]any }](t, call(t, s, "test-viewer", http.MethodGet, "/api/v1/elements?status=open", nil, http.StatusOK))
	closed := decode[struct{ Items []map[string]any }](t, call(t, s, "test-viewer", http.MethodGet, "/api/v1/elements?status=closed", nil, http.StatusOK))
	if len(open.Items) != 1 || open.Items[0]["id"] != "acme-13" || len(closed.Items) != 0 {
		t.Fatalf("open = %v, closed = %v", open.Items, closed.Items)
	}
	call(t, s, "test-operator", http.MethodGet, "/api/v1/elements/intent/missing", nil, http.StatusNotFound)
}

// A job creates an entry, a later job of another workflow changes only its
// state, and the history shows both with their runs. Jobs without the grant
// and people without the permission cannot write entries; a viewer who may
// approve decides entries awaiting a person only.
func TestEntries_JobsAndPeopleFollowTheirGrants(t *testing.T) {
	s := elementServer(t)
	writer := objects.Access{Write: objects.WriteAccess{Entries: true, Element: true}}
	addWorkflow(t, s, "development", writer, nil)
	addWorkflow(t, s, "delivery-tracking", objects.Access{Write: objects.WriteAccess{Entries: true}}, nil)
	addWorkflow(t, s, "intent-comments", objects.Access{Read: objects.ReadAccess{Entries: true}}, nil)
	addWorkflow(t, s, "refinement", objects.Access{}, nil)
	developer, developerToken := elementJob(t, s, "development", "acme-21")
	tracker, trackerToken := elementJob(t, s, "delivery-tracking", "acme-21")
	reader, readerToken := elementJob(t, s, "intent-comments", "acme-21")
	stranger, strangerToken := elementJob(t, s, "refinement", "acme-21")
	jobs := func(execution string) string { return "/api/v1/jobRuns/" + execution }
	const element = "/api/v1/elements/intent/acme-21"

	mr := map[string]any{"title": "acme-client !12", "section": "merge-requests", "state": "open", "who": "ordos", "link": "https://gitlab.example/mr/12", "detail": "awaiting approval"}
	call(t, s, developerToken, http.MethodPut, jobs(developer)+"/entries/mr-acme-client", mr, http.StatusOK)
	call(t, s, developerToken, http.MethodPut, jobs(developer)+"/entries/business-acceptance", map[string]any{"title": "Business acceptance", "state": "open", "who": "person", "detail": "to do"}, http.StatusOK)
	call(t, s, developerToken, http.MethodPut, jobs(developer)+"/entries/Bad_Key", map[string]any{"title": "x"}, http.StatusBadRequest)
	call(t, s, developerToken, http.MethodPut, jobs(developer)+"/entries/untitled", map[string]any{"state": "open"}, http.StatusBadRequest)
	call(t, s, developerToken, http.MethodPatch, jobs(developer)+"/element", map[string]any{"link": "javascript:alert(1)"}, http.StatusBadRequest)
	call(t, s, developerToken, http.MethodPatch, jobs(developer)+"/element", map[string]any{"title": "ACME-21 · Show the catchment areas", "link": "https://tracker.example/browse/ACME-21"}, http.StatusOK)

	changed := decode[api.EntryView](t, call(t, s, trackerToken, http.MethodPut, jobs(tracker)+"/entries/mr-acme-client", map[string]any{"state": "done", "detail": nil}, http.StatusOK))
	if changed.State != "done" || changed.Detail != "" || changed.Title != "acme-client !12" || changed.Link != "https://gitlab.example/mr/12" || changed.UpdatedBy.Workflow != "delivery-tracking" {
		t.Fatalf("partial update = %+v", changed)
	}
	listed := decode[api.EntryList](t, call(t, s, readerToken, http.MethodGet, jobs(reader)+"/entries", nil, http.StatusOK))
	if len(listed.Entries) != 2 || listed.Entries[0].Key != "mr-acme-client" {
		t.Fatalf("job listing = %+v", listed)
	}
	call(t, s, readerToken, http.MethodPut, jobs(reader)+"/entries/mr-acme-client", map[string]any{"state": "open"}, http.StatusForbidden)
	call(t, s, strangerToken, http.MethodGet, jobs(stranger)+"/entries", nil, http.StatusForbidden)
	call(t, s, strangerToken, http.MethodPut, jobs(stranger)+"/entries/mr-acme-client", map[string]any{"state": "open"}, http.StatusForbidden)
	call(t, s, strangerToken, http.MethodPost, jobs(stranger)+"/element:close", nil, http.StatusForbidden)
	call(t, s, trackerToken, http.MethodPatch, jobs(tracker)+"/element", map[string]any{"title": "other"}, http.StatusForbidden)

	history := decode[struct{ Items []elements.EntryChange }](t, call(t, s, "test-viewer", http.MethodGet, element+"/entries/mr-acme-client/history", nil, http.StatusOK))
	if len(history.Items) != 2 || history.Items[1].Action != "created" || history.Items[1].Author.Workflow != "development" ||
		history.Items[0].Action != "updated" || history.Items[0].Author.Workflow != "delivery-tracking" || len(history.Items[0].Changes) != 2 {
		t.Fatalf("history = %+v", history.Items)
	}

	// People: a viewer reads, an approver decides without editing.
	call(t, s, "test-viewer", http.MethodGet, element+"/entries", nil, http.StatusOK)
	call(t, s, "test-viewer", http.MethodPut, element+"/entries/note", map[string]any{"title": "note"}, http.StatusForbidden)
	call(t, s, "test-approver", http.MethodPut, element+"/entries/business-acceptance", map[string]any{"state": "done"}, http.StatusForbidden)
	call(t, s, "test-approver", http.MethodDelete, element+"/entries/business-acceptance", nil, http.StatusForbidden)
	call(t, s, "test-approver", http.MethodPost, element+"/entries/mr-acme-client:approve", map[string]string{"expectedVersion": changed.Version}, http.StatusConflict)
	call(t, s, "test-approver", http.MethodPost, element+"/entries/business-acceptance:approve", map[string]string{"expectedVersion": "stale"}, http.StatusConflict)
	refused := decode[api.EntryView](t, call(t, s, "test-approver", http.MethodPost, element+"/entries/business-acceptance:refuse", map[string]string{"expectedVersion": listed.Entries[1].Version, "comment": "Dates use the US format"}, http.StatusOK))
	if refused.State != "failed" || refused.Detail != "Dates use the US format" || refused.UpdatedBy.ID != "lea" {
		t.Fatalf("refused = %+v", refused)
	}
	call(t, s, "test-approver", http.MethodPost, element+"/entries/business-acceptance:approve", map[string]string{"expectedVersion": refused.Version}, http.StatusConflict)
	reopened := decode[api.EntryView](t, call(t, s, developerToken, http.MethodPut, jobs(developer)+"/entries/business-acceptance", map[string]any{"state": "open", "detail": "fix delivered"}, http.StatusOK))
	if reopened.Version == "" {
		t.Fatal("missing entry version")
	}
	call(t, s, "test-approver", http.MethodPost, element+"/entries/business-acceptance:refuse", map[string]string{"expectedVersion": refused.Version}, http.StatusConflict)
	approved := decode[api.EntryView](t, call(t, s, "test-approver", http.MethodPost, element+"/entries/business-acceptance:approve", map[string]string{"expectedVersion": reopened.Version}, http.StatusOK))
	if approved.State != "done" || approved.Detail != "" {
		t.Fatalf("approved = %+v, want the detail cleared without a comment", approved)
	}

	detail := decode[api.ElementDetail](t, call(t, s, "test-viewer", http.MethodGet, element, nil, http.StatusOK))
	if detail.Title != "ACME-21 · Show the catchment areas" || detail.Link != "https://tracker.example/browse/ACME-21" || detail.AwaitingPerson != 0 || detail.Runs != 4 || len(detail.Active) != 4 {
		t.Fatalf("detail = %+v", detail)
	}
	call(t, s, "test-operator", http.MethodPut, element+"/entries/question", map[string]any{"title": "Keep the old INSEE code?", "state": "open", "who": "person"}, http.StatusOK)
	rows := decode[struct{ Items []map[string]any }](t, call(t, s, "test-viewer", http.MethodGet, "/api/v1/elements?search=catchment", nil, http.StatusOK))
	if len(rows.Items) != 1 || rows.Items[0]["awaitingPerson"] != float64(1) || rows.Items[0]["title"] != detail.Title {
		t.Fatalf("rows = %v", rows.Items)
	}
	call(t, s, developerToken, http.MethodDelete, jobs(developer)+"/entries/question", nil, http.StatusNoContent)
	history = decode[struct{ Items []elements.EntryChange }](t, call(t, s, "test-viewer", http.MethodGet, element+"/entries/question/history", nil, http.StatusOK))
	if len(history.Items) != 2 || history.Items[0].Action != "deleted" || history.Items[1].Author.Kind != "person" {
		t.Fatalf("history after deletion = %+v", history.Items)
	}
	runs := decode[struct{ Runs []map[string]any }](t, call(t, s, "test-viewer", http.MethodGet, element+"/runs", nil, http.StatusOK))
	if len(runs.Runs) != 4 || runs.Runs[0]["group"] == "" || runs.Runs[0]["origin"].(map[string]any)["kind"] != "request" {
		t.Fatalf("runs = %v", runs.Runs)
	}
	call(t, s, "test-viewer", http.MethodGet, element+"/statistics", nil, http.StatusOK)
}

// A run a webhook started before run inputs named their trigger takes its
// endpoint and trigger from the call that admitted it.
func TestElementRuns_NameTheTriggerOfEarlierHookRuns(t *testing.T) {
	s := elementServer(t)
	if _, err := publishTestEndpoint(t, s, "intent", definitions.EndpointDeclaration{Path: "/api/v1/hooks/board", Proof: definitions.ProofDeclaration{Type: hooks.ProofNone},
		Triggers: map[string]hooks.Trigger{"code": {When: "true", Identifier: `"intent/acme-5"`}}}); err != nil {
		t.Fatal(err)
	}
	addWorkflow(t, s, "dependencies", objects.Access{}, nil)
	input := workflow.Event{Name: "code", Source: workflow.EventSource{Kind: "hook", ID: "call-1", Path: "/api/v1/hooks/board/intent"}}
	run, err := s.engine.CreateRun(t.Context(), workflow.RunRequest{WorkflowID: "dependencies", Element: workflow.Element{Type: "intent", ID: "acme-5"}, Events: []workflow.Event{input}})
	if err != nil {
		t.Fatal(err)
	}
	received := hooks.Received{ID: "call-1", Endpoint: "/api/v1/hooks/board", Path: "/api/v1/hooks/board/intent", At: time.Now(), Headers: map[string]string{}, Body: []byte(`{}`),
		Triggered: []hooks.Triggered{{Trigger: "code", Workflow: "dependencies", Matched: true, Run: run.ID}}}
	if err := repositoryhooks.NewStore(s.database).KeepReceived(t.Context(), received); err != nil {
		t.Fatal(err)
	}
	runs := decode[struct {
		Runs []struct{ Origin map[string]any }
	}](t, call(t, s, "test-viewer", http.MethodGet, "/api/v1/elements/intent/acme-5/runs", nil, http.StatusOK))
	if origin := runs.Runs[0].Origin; origin["kind"] != "hook" || origin["endpoint"] != "intent" || origin["trigger"] != "code" {
		t.Fatalf("origin = %v", origin)
	}
}

func TestStandardAPIAttributesEntryToCallingJob(t *testing.T) {
	s, draft := rolesServer(t, []access.Assignment{{Role: access.RoleUser}}, nil)
	publishAs(t, s, "operator", draft, http.StatusOK)
	run := startRun(t, s, "nightly", "one")
	job := startAttempt(t, s, run, "work", 1, "import", objects.Access{})
	const path = "/api/v1/elements/ticket/one/entries/note"
	entry := decode[api.EntryView](t, call(t, s, job.token, http.MethodPut, path, map[string]string{"title": "Imported"}, http.StatusOK))
	if want := elements.RunAuthor(run.ID, "nightly", "import"); entry.UpdatedBy != want {
		t.Fatalf("author=%+v, want %+v", entry.UpdatedBy, want)
	}
}
