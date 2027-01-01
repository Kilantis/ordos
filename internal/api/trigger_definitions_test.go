//go:build integration

package api_test

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"net/http"
	"reflect"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/definitions"
	definitionsstore "code.kilantis.com/ordos/internal/definitions/store"
	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

func TestDefinitionsTriggersAPI_ReadsPublishedDefinitions(t *testing.T) {
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	for _, schema := range []func(string) (string, fs.FS, error){workflowstore.Schema, definitionsstore.Schema} {
		name, files, err := schema("ordos_")
		if err != nil {
			t.Fatal(err)
		}
		if err := database.Migrate(t.Context(), name, files); err != nil {
			t.Fatal(err)
		}
	}
	workflows, err := workflowstore.New[definitions.Job](database, "ordos_", workflow.QueuePolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if err := workflows.CreateWorkflow(t.Context(), "build", workflow.Spec[definitions.Job]{}); err != nil {
		t.Fatal(err)
	}
	// Declaration validation is exercised with the server's real compiler in
	// cmd/ordosd. This test isolates HTTP serialization and revision handling.
	endpoints, err := definitionsstore.New(database, "ordos_", func(context.Context, *sql.Tx, definitionsstore.Snapshot) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	endpoints.SetWorkflowPublisher(workflows.ReplaceDefinitionsTx)
	f := &testProject{DefinitionsTriggers: endpoints, authenticated: true, roles: []access.Role{access.RoleUser}}
	server, _ := newTestServer(t, f)
	definition := `"definition":{"path":"/api/v1/hooks/gitlab","proof":{"type":"token","header":"X-Token","secret":"gitlab-token"},"triggers":{"push":{"when":"true","identifier":"'issue/1'"}}}`
	var declared struct {
		Definition definitions.EndpointDeclaration `json:"definition"`
	}
	if err := json.Unmarshal([]byte(`{`+definition+`}`), &declared); err != nil {
		t.Fatal(err)
	}
	draft, err := endpoints.CreateDraft(t.Context(), definitions.DraftEdit{})
	if err != nil {
		t.Fatal(err)
	}
	draft.Definitions.Endpoints["gitlab"] = declared.Definition
	if draft, err = endpoints.SaveDraft(t.Context(), draft.ID, draft.Definitions, draft.Revision, definitions.DraftEdit{}); err != nil {
		t.Fatal(err)
	}
	if _, err := endpoints.PublishDraft(t.Context(), draft.ID, draft.Revision, definitions.Publication{Author: "alice", At: testTime}); err != nil {
		t.Fatal(err)
	}
	status, read := requestJSON(t, server, http.MethodGet, "/api/v1/definitions/triggers/gitlab", "", operatorHeaders())
	if status != http.StatusOK || read["id"] != "gitlab" || read["revision"] != float64(1) {
		t.Fatalf("read: %d, %v", status, read)
	}
	if change, _ := read["lastChange"].(map[string]any); change["version"] != float64(1) || change["author"] != "alice" || change["publishedAt"] != "2026-03-04T10:00:00Z" {
		t.Fatalf("read last change = %v, want alice's version 1", read["lastChange"])
	}
	proof := read["definition"].(map[string]any)["proof"].(map[string]any)
	if proof["secret"] != "gitlab-token" {
		t.Fatalf("secret reference = %v", proof)
	}
	status, listed := requestJSON(t, server, http.MethodGet, "/api/v1/definitions/triggers?limit=1", "", operatorHeaders())
	if next, _ := listed["next"].(string); status != http.StatusOK || len(listed["items"].([]any)) != 1 || next == "" {
		t.Fatalf("list: %d, %v", status, listed)
	}
	if item := listed["items"].([]any)[0].(map[string]any); !reflect.DeepEqual(item["lastChange"], read["lastChange"]) {
		t.Fatalf("listed last change = %v, want %v", item["lastChange"], read["lastChange"])
	}
	for _, test := range []struct {
		method, path, body string
		status             int
	}{
		{http.MethodGet, "/api/v1/definitions/triggers?cursor=" + base64.RawURLEncoding.EncodeToString([]byte(`{"query":"definitions-triggers","position":"not-an-integer"}`)), "", http.StatusBadRequest},
		{http.MethodPost, "/api/v1/definitions/triggers", `{"id":"gitlab",` + definition + `}`, http.StatusMethodNotAllowed},
		{http.MethodPut, "/api/v1/definitions/triggers/gitlab", `{"id":"gitlab","revision":1,` + definition + `}`, http.StatusMethodNotAllowed},
		{http.MethodDelete, "/api/v1/definitions/triggers/gitlab?revision=1", "", http.StatusMethodNotAllowed},
	} {
		status, body := requestJSON(t, server, test.method, test.path, test.body, operatorHeaders())
		if status != test.status {
			t.Errorf("%s %s: %d, %v; want %d", test.method, test.path, status, body, test.status)
		}
	}
	status, body := requestJSON(t, server, http.MethodGet, "/api/v1/definitions/triggers/gitlab", "", operatorHeaders())
	if status != http.StatusOK || body["revision"] != float64(1) {
		t.Fatalf("rejected mutations changed publication: %d, %v", status, body)
	}
}
