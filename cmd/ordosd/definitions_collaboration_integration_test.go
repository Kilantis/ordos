//go:build integration

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/hooks"
)

// namedOperator authenticates the fixture credential as the operator the test
// currently names.
type namedOperator struct{ identity *string }

func (o namedOperator) Identify(ctx context.Context, token, origin string) (access.Caller, error) {
	caller, err := testOperatorAuthenticator{}.Identify(ctx, token, origin)
	caller.ID = *o.identity
	return caller, err
}

func TestDefinitionsAPI_DraftRevisionsRecordWhoSavedThem(t *testing.T) {
	identity := "alice"
	s := definitionServer(t, func(options *api.Options) { options.Authenticator = namedOperator{&identity} })
	created := createDraft(t, s)
	if created.Author != "alice" || created.SavedAt.IsZero() {
		t.Fatalf("created draft = %+v, want revision 1 by alice with its time", created)
	}
	identity = "bob"
	edited := created
	edited.Definitions.Workflows["build"] = api.WorkflowSpec{Steps: []api.WorkflowStep{{Name: "compile"}}}
	edited = saveDraft(t, s, edited)
	current := readJSON[api.DefinitionsDraft](t, s, "/api/v1/definitions/drafts/"+created.ID)
	if current.Revision != 2 || current.Author != "bob" || !current.SavedAt.Equal(edited.SavedAt) || current.SavedAt.Before(created.SavedAt) {
		t.Fatalf("current draft = %+v, want bob's revision 2 as saved %+v", current, edited)
	}

	// Alice still edits revision 1: her save and publication are refused with bob's revision.
	identity = "alice"
	stale := created
	stale.Definitions.Workflows["release"] = api.WorkflowSpec{Steps: []api.WorkflowStep{{Name: "ship"}}}
	want := map[string]string{"revision": "2", "author": "bob", "savedAt": edited.SavedAt.UTC().Format(time.RFC3339Nano)}
	for _, refused := range [][]byte{
		definitionRequest(t, s, http.MethodPut, "/api/v1/definitions/drafts/"+created.ID, api.DraftContents{Definitions: stale.Definitions, ETag: stale.ETag}, http.StatusConflict),
		definitionRequest(t, s, http.MethodPost, "/api/v1/definitions/drafts/"+created.ID+":publish?etag="+created.ETag, nil, http.StatusConflict),
	} {
		var failure api.Failure
		if err := json.Unmarshal(refused, &failure); err != nil || failure.ErrorCode != api.Conflict || !reflect.DeepEqual(map[string]string(failure.Args), want) {
			t.Fatalf("stale edit refused with %s, want args %v", refused, want)
		}
	}
	// The revision alice started from stays readable to merge her edit.
	base := readJSON[api.DefinitionsDraft](t, s, "/api/v1/definitions/drafts/"+created.ID+"/revisions/1")
	if base.Author != "alice" || !base.SavedAt.Equal(created.SavedAt) || len(base.Definitions.Workflows) != 0 {
		t.Fatalf("revision 1 = %+v, want alice's empty draft", base)
	}
	merged := current
	merged.Definitions.Workflows["release"] = stale.Definitions.Workflows["release"]
	if merged = saveDraft(t, s, merged); merged.Revision != 3 || merged.Author != "alice" {
		t.Fatalf("merged save = %+v, want alice's revision 3", merged)
	}
}

func TestDefinitionsAPI_PublishedDefinitionsShowTheirLastChange(t *testing.T) {
	identity := "alice"
	s := definitionServer(t, func(options *api.Options) { options.Authenticator = namedOperator{&identity} })
	trigger := func(id, when string) definitions.EndpointDeclaration {
		return definitions.EndpointDeclaration{Path: "/api/v1/hooks/" + id, Proof: definitions.ProofDeclaration{Type: hooks.ProofNone}, Triggers: map[string]hooks.Trigger{"push": {When: when, Identifier: `"repo/one"`}}}
	}
	draft := createDraft(t, s)
	draft.Definitions.Workflows["steady"] = api.WorkflowSpec{Steps: []api.WorkflowStep{{Name: "compile"}}}
	draft.Definitions.Workflows["edited"] = api.WorkflowSpec{Steps: []api.WorkflowStep{{Name: "compile"}}}
	draft.Definitions.Triggers["steady"] = trigger("steady", "true")
	draft.Definitions.Triggers["edited"] = trigger("edited", "true")
	draftAction(t, s, saveDraft(t, s, draft), "publish", http.StatusOK)

	identity = "bob"
	draft = createDraft(t, s)
	draft.Definitions.Workflows["edited"] = api.WorkflowSpec{Priority: 2, Steps: []api.WorkflowStep{{Name: "compile"}}}
	draft.Definitions.Triggers["edited"] = trigger("edited", "false")
	draftAction(t, s, saveDraft(t, s, draft), "publish", http.StatusOK)

	want := map[string]string{"steady": "1 alice", "edited": "2 bob"}
	lastChange := func(change *api.DefinitionsVersionSummary) string {
		if change == nil || change.PublishedAt.IsZero() {
			return "none"
		}
		return fmt.Sprintf("%d %s", change.Version, change.Author)
	}
	workflows := readJSON[struct{ Items []api.WorkflowDefinition }](t, s, "/api/v1/definitions/workflows")
	triggers := readJSON[struct{ Items []api.HookEndpoint }](t, s, "/api/v1/definitions/triggers")
	listed := map[string]string{}
	for _, item := range workflows.Items {
		listed["workflow "+item.ID] = lastChange(item.LastChange)
	}
	for _, item := range triggers.Items {
		listed["trigger "+item.ID] = lastChange(item.LastChange)
	}
	for id, change := range want {
		for _, kind := range []string{"workflow", "trigger"} {
			if listed[kind+" "+id] != change {
				t.Errorf("listed %s %s last changed in %q, want %q", kind, id, listed[kind+" "+id], change)
			}
		}
		if read := readJSON[api.WorkflowDefinition](t, s, "/api/v1/definitions/workflows/"+id); lastChange(read.LastChange) != change {
			t.Errorf("read workflow %s last changed in %q, want %q", id, lastChange(read.LastChange), change)
		}
		if read := readJSON[api.HookEndpoint](t, s, "/api/v1/definitions/triggers/"+id); lastChange(read.LastChange) != change {
			t.Errorf("read trigger %s last changed in %q, want %q", id, lastChange(read.LastChange), change)
		}
	}
}
