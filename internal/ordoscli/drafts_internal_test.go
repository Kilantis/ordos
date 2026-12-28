//go:build integration

package ordoscli

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
		{"delete", http.MethodDelete, "/draft-1", "", []string{"draft-1"}, http.StatusNoContent},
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
				t.Fatalf("request body = %q, want %q", transport.bodies[0], test.body)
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
		file := writeDraftFile(t, t.TempDir(), "definition.yaml", "id: existing\n"+field+":\n  priority: 4\n")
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

func TestSyncDefinitions_OneSaveReplacesOrMergesBothCollections(t *testing.T) {
	directory := t.TempDir()
	writeDraftFile(t, directory, "one.yaml", "type: workflow\nid: imported\nworkflow:\n  priority: 3\nsteps: []\n")
	writeDraftFile(t, directory, "two.json", `{"type":"trigger","id":"second","definition":{"path":"/api/v1/hooks/second"}}`)
	writeDraftFile(t, directory, "ignored.txt", "not a definition")
	if err := os.Mkdir(filepath.Join(directory, "nested.yaml"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, replace := range []bool{false, true} {
		args := []string{"definitions", "sync", "draft-1", directory}
		if replace {
			args = append(args, "--replace")
		}
		transport, _, err := callOrdos(t, []answer{{status: 200, body: draftResponse}, {status: 200, body: draftResponse}}, args...)
		if err != nil {
			t.Fatal(err)
		}
		if len(transport.requests) != 2 || transport.requests[1].Method != http.MethodPut || transport.requests[1].URL.Path != "/api/v1/definitions/drafts/draft-1" {
			t.Fatalf("sync requests = %+v", transport.requests)
		}
		var saved definitionsDraft
		if err := json.Unmarshal([]byte(transport.bodies[1]), &saved); err != nil {
			t.Fatal(err)
		}
		for _, collection := range []struct{ name, existing, added string }{
			{"workflows", "existing", "imported"},
			{"triggers", "incoming", "second"},
		} {
			definitions, err := draftCollection(saved, collection.name)
			if err != nil {
				t.Fatal(err)
			}
			_, kept := definitions[collection.existing]
			if kept == replace || definitions[collection.added] == nil {
				t.Fatalf("%s replace=%t: saved = %s", collection.name, replace, transport.bodies[1])
			}
		}
	}
}

func TestSyncDefinitions_EmptyDirectoriesClearBothCollections(t *testing.T) {
	transport, _, err := callOrdos(t, []answer{{status: 200, body: draftResponse}, {status: 200, body: draftResponse}},
		"definitions", "sync", "draft-1", t.TempDir(), "--replace")
	if err != nil {
		t.Fatal(err)
	}
	var saved definitionsDraft
	if err := json.Unmarshal([]byte(transport.bodies[1]), &saved); err != nil {
		t.Fatal(err)
	}
	for _, collection := range []string{"workflows", "triggers"} {
		definitions, err := draftCollection(saved, collection)
		if err != nil || len(definitions) != 0 {
			t.Fatalf("replacement retained %s: %s", collection, transport.bodies[1])
		}
	}
}

func TestSyncDefinitions_InvalidFileNeverSavesPartialDraft(t *testing.T) {
	for _, invalid := range []string{"type: workflow\nid: broken\nworkflow: [", "type: workflow\nid: good\nworkflow: {}\nsteps: []", "type: workflow\nworkflow: {}", "type: workflow\nid: broken\nworkflow: null", "type: workflow\nid: typo\nworkflow: {}\nstpes: []"} {
		directory := t.TempDir()
		writeDraftFile(t, directory, "a.json", `{"type":"workflow","id":"good","workflow":{},"steps":[]}`)
		writeDraftFile(t, directory, "b.yaml", invalid)
		transport, _, err := callOrdos(t, []answer{{status: 200, body: draftResponse}}, "definitions", "sync", "draft-1", directory)
		if err == nil || len(transport.requests) != 1 || transport.requests[0].Method != http.MethodGet {
			t.Fatalf("invalid sync saved partial state: error=%v, requests=%+v", err, transport.requests)
		}
	}
}

func TestDraftMutation_MissingDraftDoesNotRetryOrPublish(t *testing.T) {
	file := writeDraftFile(t, t.TempDir(), "definition.json", `{"id":"new","workflow":{}}`)
	transport, _, err := callOrdos(t, []answer{{status: 200, body: draftResponse}, {status: 404, body: `{"errorCode":"NOT_FOUND","message":"draft does not exist"}`}},
		"workflow", "create", "--draft", "draft-1", "--file", file)
	if err == nil || len(transport.requests) != 2 {
		t.Fatalf("missing draft: error=%v, requests=%d", err, len(transport.requests))
	}
}

func TestDefinitionsSave_BulkBudgetAndEditablePayload(t *testing.T) {
	for _, body := range []string{
		`{"definitions":{"workflows":{},"triggers":{}}}`,
		`{"definitions":{"workflows":{"large":{"description":"` + strings.Repeat("x", maxDefinitionBytes) + `"}},"triggers":{}}}`,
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

func TestSyncDefinitions_RejectsSymbolicLinks(t *testing.T) {
	directory := t.TempDir()
	file := writeDraftFile(t, t.TempDir(), "source.json", `{"type":"workflow","id":"outside","workflow":{}}`)
	if err := os.Symlink(file, filepath.Join(directory, "linked.json")); err != nil {
		t.Fatal(err)
	}
	transport, _, err := callOrdos(t, []answer{{status: 200, body: draftResponse}}, "definitions", "sync", "draft-1", directory)
	if err == nil || !strings.Contains(err.Error(), "regular file, not a link or device") || len(transport.requests) != 1 {
		t.Fatalf("linked sync: error=%v, requests=%d", err, len(transport.requests))
	}
}

func TestSyncDefinitions_RequiresDirectory(t *testing.T) {
	transport, _, err := callOrdos(t, nil, "definitions", "sync", "draft-1")
	if err == nil || len(transport.requests) != 0 {
		t.Fatal("sync accepted a missing directory")
	}
}

func TestSyncDefinitions_OneKindOnlyPreservesOtherUnlessReplacing(t *testing.T) {
	for _, replace := range []bool{false, true} {
		directory := t.TempDir()
		writeDraftFile(t, directory, "workflow.json", `{"type":"workflow","id":"existing","workflow":{"priority":4},"steps":[]}`)
		args := []string{"definitions", "sync", "draft-1", directory}
		if replace {
			args = append(args, "--replace")
		}
		transport, _, err := callOrdos(t, []answer{{status: 200, body: draftResponse}, {status: 200, body: draftResponse}}, args...)
		if err != nil {
			t.Fatal(err)
		}
		var saved definitionsDraft
		if err := json.Unmarshal([]byte(transport.bodies[1]), &saved); err != nil {
			t.Fatal(err)
		}
		hooks, err := draftCollection(saved, "triggers")
		if err != nil {
			t.Fatal(err)
		}
		if (len(hooks) == 0) != replace {
			t.Fatalf("replace=%t hooks=%v", replace, hooks)
		}
		workflows, err := draftCollection(saved, "workflows")
		if err != nil || string(workflows["existing"]) != `{"priority":4,"steps":[]}` {
			t.Fatalf("existing workflow not updated: %v %v", workflows, err)
		}
	}
}

func TestSyncDefinitions_RequiresExplicitType(t *testing.T) {
	for _, document := range []string{
		`{"id":"entry","definition":{"steps":[]}}`,
		`{"id":"entry","definition":{"path":"/hook"}}`,
		`{"type":"unknown","id":"entry","definition":{}}`,
	} {
		directory := t.TempDir()
		writeDraftFile(t, directory, "definition.json", document)
		transport, _, err := callOrdos(t, []answer{{status: 200, body: draftResponse}}, "definitions", "sync", "draft-1", directory)
		if err == nil || !strings.Contains(err.Error(), "type must be workflow or trigger") || len(transport.requests) != 1 {
			t.Fatalf("invalid type: requests=%d err=%v", len(transport.requests), err)
		}
	}
}

func TestSyncDefinitions_ExplicitTypeAllowsIncompleteDefinitions(t *testing.T) {
	directory := t.TempDir()
	writeDraftFile(t, directory, "workflow.json", `{"type":"workflow","id":"new","workflow":{}}`)
	writeDraftFile(t, directory, "trigger.yaml", "type: trigger\nid: new\ndefinition: {}\n")
	transport, _, err := callOrdos(t, []answer{{status: 200, body: draftResponse}, {status: 200, body: draftResponse}}, "definitions", "sync", "draft-1", directory)
	if err != nil {
		t.Fatal(err)
	}
	var saved definitionsDraft
	if err := json.Unmarshal([]byte(transport.bodies[1]), &saved); err != nil {
		t.Fatal(err)
	}
	for _, collection := range []string{"workflows", "triggers"} {
		definitions, err := draftCollection(saved, collection)
		if err != nil || string(definitions["new"]) != "{}" {
			t.Fatalf("typed definition missing from %s: %v, %v", collection, definitions, err)
		}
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
	file := writeDraftFile(t, t.TempDir(), "workflow.json", `{"id":"new","workflow":{},"stpes":[]}`)
	transport, _, err := callOrdos(t, nil, "workflow", "create", "--draft", "draft-1", "--file", file)
	if err == nil || !strings.Contains(err.Error(), `unknown field "stpes"`) || len(transport.requests) != 0 {
		t.Fatalf("unknown field was not rejected before HTTP: %v, %v", err, transport.requests)
	}
}

func TestDefinitionPromptCannotEscapeThroughDirectorySymlink(t *testing.T) {
	inside := writeFolder(t, "prompts/context.txt", "local prompt")
	content, err := directoryReader(inside)("prompts/context.txt")
	if err != nil || string(content) != "local prompt" {
		t.Fatalf("local nested prompt rejected: content=%q err=%v", content, err)
	}
	outside := t.TempDir()
	writeDraftFile(t, outside, "private.txt", "must not upload")
	directory := t.TempDir()
	file := writeDraftFile(t, directory, "workflow.json", `{"type":"workflow","id":"new","workflow":{},"prompts":{"context":{"file":"linked/private.txt"}}}`)
	if err := os.Symlink(outside, filepath.Join(directory, "linked")); err != nil {
		t.Fatal(err)
	}
	transport, _, err := callOrdos(t, nil, "workflow", "create", "--draft", "draft-1", "--file", file)
	if err == nil || len(transport.requests) != 0 {
		t.Fatalf("external prompt accepted: err=%v requests=%d", err, len(transport.requests))
	}
	transport, _, err = callOrdos(t, []answer{{status: 200, body: draftResponse}}, "definitions", "sync", "draft-1", directory)
	if err == nil || len(transport.requests) != 1 {
		t.Fatalf("external prompt synchronized: err=%v requests=%d", err, len(transport.requests))
	}
}
