//go:build integration

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/workflow"
)

// aliceOperator authenticates the fixture credential as the operator alice.
type aliceOperator struct{}

func (aliceOperator) Identify(ctx context.Context, token, origin string) (access.Caller, error) {
	caller, err := testOperatorAuthenticator{}.Identify(ctx, token, origin)
	caller.ID = "alice"
	return caller, err
}

func readJSON[T any](t *testing.T, s *server, path string) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, path, nil, http.StatusOK), &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func runVersion(t *testing.T, s *server, element string) (string, int64) {
	t.Helper()
	run, err := s.engine.CreateRun(t.Context(), workflow.RunRequest{WorkflowID: "build", Element: workflow.Element{Type: "repo", ID: element}})
	if err != nil {
		t.Fatal(err)
	}
	return run.ID, readJSON[api.Run](t, s, "/api/v1/runs/"+run.ID).DefinitionsVersion
}

func TestDefinitionsVersionsAPI_PublicationsRecordVersionsAndRunsKeepTheirs(t *testing.T) {
	s := definitionServer(t, func(options *api.Options) { options.Authenticator = aliceOperator{} })
	if page := readJSON[api.DefinitionsVersionPage](t, s, "/api/v1/definitions/versions"); len(page.Items) != 0 {
		t.Fatalf("versions before any publication = %+v", page)
	}

	draft := createDraft(t, s)
	draft.Definitions.Workflows["build"] = api.WorkflowSpec{Steps: []api.WorkflowStep{{Name: "compile"}}}
	draft = saveDraft(t, s, draft)
	answer := definitionRequest(t, s, http.MethodPost, "/api/v1/definitions/drafts/"+draft.ID+":publish?etag="+draft.ETag,
		api.DraftPublication{Metadata: map[string]string{"ticket": "FAC-12"}}, http.StatusOK)
	var recorded api.DefinitionsVersionSummary
	if err := json.Unmarshal(answer, &recorded); err != nil {
		t.Fatal(err)
	}
	firstPublished := readJSON[api.Definitions](t, s, "/api/v1/definitions")
	firstRun, version := runVersion(t, s, "one")
	if version != 1 {
		t.Fatalf("run created after the first publication has definitions version %d, want 1", version)
	}

	draft = createDraft(t, s)
	draft.Definitions.Workflows["build"] = api.WorkflowSpec{Priority: 3, Steps: []api.WorkflowStep{{Name: "compile"}}}
	draft = saveDraft(t, s, draft)
	refused := definitionRequest(t, s, http.MethodPost, "/api/v1/definitions/drafts/"+draft.ID+":publish?etag="+draft.ETag,
		api.DraftPublication{Metadata: map[string]string{"Ticket": "FAC-13"}}, http.StatusBadRequest)
	var failure api.Failure
	if err := json.Unmarshal(refused, &failure); err != nil || len(failure.Details) != 1 || len(failure.Details[0].Violations) != 1 || failure.Details[0].Violations[0].Field != "metadata" {
		t.Fatalf("invalid metadata refusal = %s", refused)
	}
	definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/drafts/"+draft.ID, nil, http.StatusOK)
	draftAction(t, s, draft, "publish", http.StatusOK)
	if _, version := runVersion(t, s, "two"); version != 2 {
		t.Fatalf("run created after the second publication has definitions version %d, want 2", version)
	}
	if run := readJSON[api.Run](t, s, "/api/v1/runs/"+firstRun); run.DefinitionsVersion != 1 {
		t.Fatalf("earlier run now reports definitions version %d, want 1", run.DefinitionsVersion)
	}

	page := readJSON[api.DefinitionsVersionPage](t, s, "/api/v1/definitions/versions")
	if len(page.Items) != 2 || page.Items[0].Version != 2 || page.Items[1].Version != 1 || page.Next != "" {
		t.Fatalf("versions = %+v, want 2 then 1", page)
	}
	if latest := page.Items[0]; latest.Author != "alice" || len(latest.Metadata) != 0 || latest.PublishedAt.IsZero() {
		t.Fatalf("version 2 = %+v", latest)
	}
	first := readJSON[api.DefinitionsVersion](t, s, "/api/v1/definitions/versions/1")
	if first.Author != "alice" || !reflect.DeepEqual(first.Metadata, map[string]string{"ticket": "FAC-12"}) || !reflect.DeepEqual(first.Definitions, firstPublished) {
		t.Fatalf("version 1 = %+v, want alice's publication of %+v", first, firstPublished)
	}
	if recorded.Version != 1 || recorded.Author != first.Author || !reflect.DeepEqual(recorded.Metadata, first.Metadata) || !recorded.PublishedAt.Equal(first.PublishedAt) {
		t.Fatalf("publication answered %+v, want version 1 as recorded: %+v", recorded, first.DefinitionsVersionSummary)
	}
	if second := readJSON[api.DefinitionsVersion](t, s, "/api/v1/definitions/versions/2"); !reflect.DeepEqual(second.Definitions, readJSON[api.Definitions](t, s, "/api/v1/definitions")) {
		t.Fatalf("version 2 = %+v, want the current published definitions", second.Definitions)
	}
	definitionRequest(t, s, http.MethodGet, "/api/v1/definitions/versions/3", nil, http.StatusNotFound)

	// Restoring saves a version's definitions as the draft's content.
	draft = createDraft(t, s)
	draft.Definitions = first.Definitions
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusOK)
	if third := readJSON[api.DefinitionsVersion](t, s, "/api/v1/definitions/versions/3"); !reflect.DeepEqual(third.Definitions, firstPublished) {
		t.Fatalf("version 3 = %+v, want the restored definitions of version 1 %+v", third.Definitions, firstPublished)
	}
}
