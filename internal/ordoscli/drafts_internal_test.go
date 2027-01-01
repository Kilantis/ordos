//go:build integration

package ordoscli

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions/folder"
)

const draftResponse = `{"id":"draft-1","etag":"1","revision":1,"definitions":{"workflows":{"existing":{"steps":[]}},"triggers":{"incoming":{"path":"/api/v1/hooks/incoming"}}}}`

func writeDraftFile(t *testing.T, directory, name, body string) string {
	t.Helper()
	path := filepath.Join(directory, name)
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDefinitionsCommands_NoImplicitPublication(t *testing.T) {
	file := writeDraftFile(t, t.TempDir(), "draft.json", draftResponse)
	for _, test := range []struct {
		name, method, suffix, body string
		args                       []string
		status                     int
	}{
		{"create", http.MethodPost, "", `{}`, nil, http.StatusCreated},
		{"read", http.MethodGet, "/draft-1", "", []string{"draft-1"}, http.StatusOK},
		{"read", http.MethodGet, "/draft-1", "", nil, http.StatusOK},
		{"save", http.MethodPut, "/draft-1", "", []string{"draft-1", "--file", file}, http.StatusOK},
		{"check", http.MethodPost, "/draft-1:validate", "", []string{"draft-1"}, http.StatusOK},
		{"publish", http.MethodPost, "/draft-1:publish", "{}", []string{"draft-1"}, http.StatusOK},
		{"delete", http.MethodDelete, "/draft-1?etag=1", "", []string{"draft-1", "--etag", "1"}, http.StatusNoContent},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := draftResponse
			switch {
			case test.status == http.StatusNoContent:
				response = ""
			case test.name == "publish":
				response = publishedVersion
			case test.name == "check":
				response = `{"roleChanges":[{"principal":"wf:nightly:import","add":[{"role":"user","condition":{"prefix":"docs/"}}],"remove":[{"role":"viewer"}],"refused":"iam.bindings.update is missing"}]}`
			}
			answers := []answer{{status: test.status, body: response}}
			offset := 0
			switch {
			case test.name == "publish":
				// Publication reads the draft before submitting its ETag.
				answers = append([]answer{{status: http.StatusOK, body: draftResponse}}, answers...)
				offset = 1
				test.suffix += "?etag=1"
			case test.name == "read" && len(test.args) == 0:
				// Without a name, read finds the only draft.
				answers = append([]answer{{status: http.StatusOK, body: `{"items":[{"id":"draft-1","baseVersion":0,"revision":1,"etag":"1"}]}`}}, answers...)
				offset = 1
			}
			transport, output, err := callOrdos(t, answers, append([]string{"definitions", test.name}, test.args...)...)
			if err != nil {
				t.Fatal(err)
			}
			if len(transport.requests) != 1+offset {
				t.Fatalf("requests = %d, want %d", len(transport.requests), 1+offset)
			}
			request := transport.requests[offset]
			if request.Method != test.method || request.URL.String() != "https://project.example/api/v1/definitions/drafts"+test.suffix {
				t.Fatalf("request = %s %s", request.Method, request.URL)
			}
			if test.name == "save" {
				var saved map[string]json.RawMessage
				if err := json.Unmarshal([]byte(transport.bodies[0]), &saved); err != nil {
					t.Fatal(err)
				}
				if len(saved) != 2 || saved["definitions"] == nil || saved["etag"] == nil {
					t.Fatalf("save did not isolate editable fields: %s", transport.bodies[0])
				}
			} else if transport.bodies[offset] != test.body {
				t.Fatalf("request body = %q, want %q", transport.bodies[offset], test.body)
			}
			if test.name == "check" && (!strings.Contains(output, "wf:nightly:import: +user (prefix docs/), -viewer") || !strings.Contains(output, "iam.bindings.update is missing")) {
				t.Fatalf("role changes missing from %q", output)
			}
			if test.status == http.StatusNoContent && output != "" {
				t.Fatalf("204 output = %q, want empty", output)
			}
		})
	}
}

func TestDefinitionCommands_EditOnlyDraft(t *testing.T) {
	for _, command := range []string{"workflow", "trigger"} {
		field := "workflow"
		if command == "trigger" {
			field = "definition"
		}
		file := writeDraftFile(t, t.TempDir(), "definition.yaml", "type: "+command+"\nid: existing\n"+field+":\n  priority: 4\n")
		collection := "workflows"
		if command == "trigger" {
			collection = "triggers"
		}
		for _, operation := range []string{"create", "update", "delete"} {
			t.Run(command+"/"+operation, func(t *testing.T) {
				initial := `{"id":"draft-1","definitions":{"workflows":{},"triggers":{}}}`
				if operation != "create" {
					initial = `{"id":"draft-1","definitions":{"` + collection + `":{"existing":{"old":true}}}}`
				}
				args := []string{command, operation, "--draft", "draft-1"}
				if operation != "create" {
					args = append(args, "existing")
				}
				if operation != "delete" {
					args = append(args, "--file", file)
				}
				transport, _, err := callOrdos(t, []answer{{status: 200, body: initial}, {status: 200, body: draftResponse}}, args...)
				if err != nil {
					t.Fatal(err)
				}
				if len(transport.requests) != 2 || transport.requests[0].Method != http.MethodGet || transport.requests[1].Method != http.MethodPut || transport.requests[1].URL.Path != "/api/v1/definitions/drafts/draft-1" {
					t.Fatalf("mutation escaped draft: %+v", transport.requests)
				}
				var saved definitionsDraft
				if err := json.Unmarshal([]byte(transport.bodies[1]), &saved); err != nil {
					t.Fatal(err)
				}
				definitions, err := draftCollection(saved, collection)
				if err != nil {
					t.Fatal(err)
				}
				if operation == "delete" {
					if len(definitions) != 0 {
						t.Fatal("definition was not deleted")
					}
				} else if string(definitions["existing"]) != `{"priority":4}` {
					t.Fatalf("saved definition = %s", definitions["existing"])
				}
			})
		}
	}
}

func TestDraftMutation_MissingDraftDoesNotRetryOrPublish(t *testing.T) {
	file := writeDraftFile(t, t.TempDir(), "definition.json", `{"type":"workflow","id":"new","workflow":{}}`)
	transport, _, err := callOrdos(t, []answer{{status: 200, body: draftResponse}, {status: 404, body: `{"errorCode":"NOT_FOUND","message":"draft does not exist"}`}},
		"workflow", "create", "--draft", "draft-1", "--file", file)
	if err == nil || len(transport.requests) != 2 {
		t.Fatalf("missing draft: error=%v, requests=%d", err, len(transport.requests))
	}
}

func TestDefinitionsSave_BulkBudgetAndEditablePayload(t *testing.T) {
	for _, body := range []string{
		`{"definitions":{"workflows":{},"triggers":{}}}`,
		`{"definitions":{"workflows":{"large":{"description":"` + strings.Repeat("x", 9*folder.MaxFileBytes) + `"}},"triggers":{}}}`,
	} {
		file := writeDraftFile(t, t.TempDir(), "draft.json", body)
		transport, _, err := callOrdos(t, []answer{{status: 200, body: draftResponse}}, "definitions", "save", "draft-1", "--file", file)
		if err != nil || len(transport.requests) != 1 {
			t.Fatalf("save editable bulk payload: %v", err)
		}
	}
	// The serialized body, including JSON framing, must fit the bulk API limit.
	draft := definitionsDraft{ID: "draft-1", Definitions: map[string]json.RawMessage{
		"workflows": json.RawMessage(`{"large":{"description":"` + strings.Repeat("x", maxDefinitionsDraftBytes) + `"}}`),
	}}
	if err := putDefinitionsDraft(context.Background(), &client{}, io.Discard, draft); err == nil || !strings.Contains(err.Error(), "draft exceeds") {
		t.Fatalf("oversized draft was not rejected before HTTP: %v", err)
	}
}

func TestDefinitionCommands_CheckExplicitType(t *testing.T) {
	for _, command := range []string{"workflow", "trigger"} {
		for _, kind := range []string{"workflow", "trigger", "unknown"} {
			field := "workflow"
			if kind == "trigger" {
				field = "definition"
			}
			file := writeDraftFile(t, t.TempDir(), "definition.json", `{"type":"`+kind+`","id":"new","`+field+`":{}}`)
			matches := command == "workflow" && kind == "workflow" || command == "trigger" && kind == "trigger"
			var responses []answer
			if matches {
				responses = []answer{{status: 200, body: draftResponse}, {status: 200, body: draftResponse}}
			}
			transport, _, err := callOrdos(t, responses, command, "create", "--draft", "draft-1", "--file", file)
			if matches {
				if err != nil || len(transport.requests) != 2 {
					t.Fatalf("matching %s type %s: %v", command, kind, err)
				}
			} else if err == nil || len(transport.requests) != 0 {
				t.Fatalf("accepted %s type %s", command, kind)
			}
		}
	}
}

func TestDefinitionsRead_PublishedUsesSeparateRoute(t *testing.T) {
	transport, _, err := callOrdos(t, []answer{{status: 200, body: `{"workflows":{},"triggers":{}}`}}, "definitions", "read", "--published")
	if err != nil {
		t.Fatal(err)
	}
	if len(transport.requests) != 1 || transport.requests[0].URL.Path != "/api/v1/definitions" {
		t.Fatalf("published read requests=%v", transport.requests)
	}
	transport, _, err = callOrdos(t, nil, "definitions", "read", "draft-1", "--published")
	if err == nil || len(transport.requests) != 0 {
		t.Fatal("published read accepted draft ID")
	}
}

func TestWorkflowFileUnknownFieldDoesNotSave(t *testing.T) {
	file := writeDraftFile(t, t.TempDir(), "workflow.json", `{"type":"workflow","id":"new","workflow":{},"stpes":[]}`)
	transport, _, err := callOrdos(t, nil, "workflow", "create", "--draft", "draft-1", "--file", file)
	if err == nil || !strings.Contains(err.Error(), `unknown field "stpes"`) || len(transport.requests) != 0 {
		t.Fatalf("unknown field was not rejected before HTTP: %v, %v", err, transport.requests)
	}
}

func TestDefinitionFile_DeclaresOneObject(t *testing.T) {
	for _, document := range []string{
		"id: new\nworkflow: {}\n",
		"type: workflow\nworkflow: {}\n",
		"type: workflow\nid: new\nworkflow: {}\n---\ntype: workflow\nid: other\nworkflow: {}\n",
		"type: workflow\nid: new\nworkflow: {}\n---\ntype: secrets\nsecrets: [token]\n",
		"type: workflow\nid: new\nworkflow: [",
	} {
		file := writeDraftFile(t, t.TempDir(), "workflow.yaml", document)
		transport, _, err := callOrdos(t, nil, "workflow", "create", "--draft", "draft-1", "--file", file)
		if err == nil || len(transport.requests) != 0 {
			t.Errorf("accepted %q: %v after %d requests", document, err, len(transport.requests))
		}
	}
	file := writeDraftFile(t, t.TempDir(), "workflow.yaml", "type: workflow\nid: other\nworkflow: {}\n")
	if transport, _, err := callOrdos(t, nil, "workflow", "update", "existing", "--draft", "draft-1", "--file", file); err == nil || len(transport.requests) != 0 {
		t.Errorf("replaced a workflow with another: %v", err)
	}
}

func TestSyncDefinitions_SavesTheDraftOnce(t *testing.T) {
	folder := writeFolder(t,
		"imported.yaml", "type: workflow\nid: imported\nworkflow:\n  priority: 3\nsteps: []\n---\ntype: trigger\nid: second\ndefinition: {path: /api/v1/hooks/second}\n",
		"assets/notes.txt", "new notes\n",
		"ignored.txt", "not a definition",
	)
	for _, test := range []struct {
		prune               []string
		workflows, triggers []string
	}{
		{nil, []string{"existing", "imported"}, []string{"incoming", "second"}},
		{[]string{"--prune"}, []string{"imported"}, []string{"second"}},
		{[]string{"--prune=workflows/"}, []string{"imported"}, []string{"incoming", "second"}},
		{[]string{"--prune", "--ignore", "workflows/existing"}, []string{"existing", "imported"}, []string{"second"}},
	} {
		transport, output, err := callOrdos(t, ok(draftResponse, noAssets, savedDraft, `{}`), append([]string{"definitions", "sync", "draft-1", folder}, test.prune...)...)
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{
			"GET /api/v1/definitions/drafts/draft-1",
			"GET /api/v1/definitions/drafts/draft-1/assets/objects?pageSize=1000",
			"PUT /api/v1/definitions/drafts/draft-1",
			"PUT /api/v1/definitions/drafts/draft-1/assets/objects/" + key64("notes.txt") + "?mode=420",
		}; !slices.Equal(calls(transport), want) {
			t.Fatalf("%v: requests = %q, want %q", test.prune, calls(transport), want)
		}
		var saved api.DraftContents
		if err := json.Unmarshal([]byte(transport.bodies[2]), &saved); err != nil {
			t.Fatal(err)
		}
		if got := slices.Sorted(maps.Keys(saved.Definitions.Workflows)); saved.ETag != "1" || !slices.Equal(got, test.workflows) {
			t.Errorf("%v: workflows = %v, want %v", test.prune, got, test.workflows)
		}
		if got := slices.Sorted(maps.Keys(saved.Definitions.Triggers)); !slices.Equal(got, test.triggers) {
			t.Errorf("%v: triggers = %v, want %v", test.prune, got, test.triggers)
		}
		shows(t, output, "draft draft-1 revision 3 saved, not published")
	}
}

func TestSyncDefinitions_ProblemsOfTheFolderContactNoServer(t *testing.T) {
	linked := t.TempDir()
	if err := os.Symlink(writeDraftFile(t, t.TempDir(), "source.json", `{"type":"workflow","id":"outside","workflow":{}}`), filepath.Join(linked, "linked.json")); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	writeDraftFile(t, outside, "private.txt", "must not upload")
	escaping := writeFolder(t, "workflow.json", `{"type":"workflow","id":"new","workflow":{},"prompts":{"context":{"file":"linked/private.txt"}}}`)
	if err := os.Symlink(outside, filepath.Join(escaping, "linked")); err != nil {
		t.Fatal(err)
	}
	inside := writeFolder(t, "prompts/context.txt", "local prompt")
	if content, err := (projectFolder{root: inside}).prompt("prompts/context.txt"); err != nil || string(content) != "local prompt" {
		t.Fatalf("local nested prompt rejected: content=%q err=%v", content, err)
	}
	if content, err := (projectFolder{root: escaping}).prompt("linked/private.txt"); err == nil {
		t.Fatalf("read a prompt outside the folder: %q", content)
	}
	for name, folder := range map[string]string{
		"a link":             linked,
		"a linked directory": escaping,
		"invalid YAML":       writeFolder(t, "a.json", `{"type":"workflow","id":"good","workflow":{}}`, "b.yaml", "type: workflow\nid: broken\nworkflow: ["),
		"a repeated field":   writeFolder(t, "a.json", `{"type":"workflow","id":"good","workflow":{"image":"golang"}}`, "b.yaml", "type: workflow\nid: good\nworkflow: {image: alpine}"),
		"no ID":              writeFolder(t, "a.yaml", "type: workflow\nworkflow: {}"),
		"no type":            writeFolder(t, "a.yaml", "id: entry\ndefinition: {}"),
		"an unknown type":    writeFolder(t, "a.yaml", "type: unknown\nid: entry\ndefinition: {}"),
		"an unknown field":   writeFolder(t, "a.yaml", "type: workflow\nid: typo\nworkflow: {}\nstpes: []"),
	} {
		transport, _, err := callOrdos(t, nil, "definitions", "sync", "draft-1", folder)
		if err == nil || len(transport.requests) != 0 {
			t.Errorf("%s: error=%v, requests=%d", name, err, len(transport.requests))
		}
	}
	if transport, _, err := callOrdos(t, nil, "definitions", "sync", "draft-1"); err == nil || len(transport.requests) != 0 {
		t.Error("sync accepted a missing folder")
	}
}

func TestDeleteDraftRespectsAnExplicitVersion(t *testing.T) {
	if transport, _, err := callOrdos(t, nil, "definitions", "delete", "draft-1", "--etag", ""); err == nil || len(transport.requests) != 0 {
		t.Error("accepted an empty version")
	}
	if transport, _, err := callOrdos(t, []answer{{status: 204}}, "definitions", "delete", "draft-1"); err != nil || !slices.Equal(calls(transport), []string{"DELETE /api/v1/definitions/drafts/draft-1"}) {
		t.Fatalf("delete without a version = %v, error = %v", calls(transport), err)
	}
	transport, _, err := callOrdos(t, []answer{{status: 409, body: `{"errorCode":"CONFLICT","message":"draft changed"}`}}, "definitions", "delete", "draft-1", "--etag", "3")
	if err == nil || !slices.Equal(calls(transport), []string{"DELETE /api/v1/definitions/drafts/draft-1?etag=3"}) {
		t.Fatalf("delete requests = %v, error = %v", calls(transport), err)
	}
}
