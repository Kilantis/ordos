//go:build integration

package ordoscli

import (
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions/folder"
	"encoding/json"
	"gopkg.in/yaml.v3"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestDefinitionCommands_ReadPublishedDefinitions(t *testing.T) {
	body := `{"id":"build","revision":3,"definition":{"steps":[],"proof":{"secret":"token-name"}}}`
	for _, collection := range []struct{ command, route string }{{"workflow", "definitions/workflows"}, {"trigger", "definitions/triggers"}} {
		for _, operation := range []struct {
			name, method, suffix string
			args                 []string
		}{
			{"read", http.MethodGet, "/build", []string{"build"}},
			{"list", http.MethodGet, "?cursor=next%2Bpage&limit=12", []string{"--limit", "12", "--cursor", "next+page"}},
		} {
			t.Run(collection.command+"/"+operation.name, func(t *testing.T) {
				args := append([]string{collection.command, operation.name}, operation.args...)
				transport, output, err := callOrdos(t, []answer{{status: http.StatusOK, body: body}}, args...)
				if err != nil {
					t.Fatal(err)
				}
				request := transport.requests[0]
				wantURL := "https://project.example/api/v1/" + collection.route + operation.suffix
				if request.Method != operation.method || request.URL.String() != wantURL {
					t.Fatalf("request = %s %s, want %s %s", request.Method, request.URL, operation.method, wantURL)
				}
				var shown map[string]any
				if err := json.Unmarshal([]byte(output), &shown); err != nil {
					t.Fatal(err)
				}
				if shown["revision"] != float64(3) || shown["id"] != "build" {
					t.Fatalf("output lost editable metadata: %s", output)
				}
			})
		}
	}
}

func TestDefinitionFile_StdinAndInvalidInput(t *testing.T) {
	data, err := readDefinitionFile("-", strings.NewReader(`{"id":"gitlab","definition":{}}`))
	if err != nil || string(data) != `{"id":"gitlab","definition":{}}` {
		t.Fatalf("stdin = %s, %v", data, err)
	}
	for _, input := range []string{"", `{} {}`, strings.Repeat(" ", maxDefinitionBytes+1)} {
		if _, err := readDefinitionFile("-", strings.NewReader(input)); err == nil {
			t.Fatal("invalid or oversized input was accepted")
		}
	}
}

func TestDefinitionCommands_RequireDraft(t *testing.T) {
	for _, args := range [][]string{
		{"workflow", "create"}, {"trigger", "update", "gitlab"},
		{"workflow", "delete", "build"}, {"trigger", "delete", "gitlab"},
	} {
		transport, _, err := callOrdos(t, nil, args...)
		if err == nil || len(transport.requests) != 0 {
			t.Fatalf("%v: error %v, requests %d", args, err, len(transport.requests))
		}
	}
}

func TestDefinitionFile_YAMLUsesJSONFields(t *testing.T) {
	file := filepath.Join(t.TempDir(), "definition.yaml")
	if err := os.WriteFile(file, []byte("id: build\nworkflow:\n  priority: 0\n  paused: false\n  commands: [echo hello]\n  env:\n    DATE: 2026-09-08\n"), 0600); err != nil {
		t.Fatal(err)
	}
	body, err := readDefinitionFile(file, nil)
	if err != nil {
		t.Fatal(err)
	}
	var actual map[string]any
	if err := json.Unmarshal(body, &actual); err != nil {
		t.Fatal(err)
	}
	definition := actual["workflow"].(map[string]any)
	if actual["id"] != "build" || definition["priority"] != float64(0) || definition["paused"] != false || definition["env"].(map[string]any)["DATE"] != "2026-09-08" {
		t.Fatalf("converted definition = %s", body)
	}
	for _, invalid := range []string{
		"id: first\nid: second\n", "definition:\n  1: value\n", "id: a\n---\nid: b\n",
		"definition: !custom value\n", "definition: !custom {}\n", "definition: !custom []\n", "definition: [.nan]\n",
	} {
		if _, err := readDefinitionFile("-", strings.NewReader(invalid)); err == nil {
			t.Fatalf("accepted ambiguous YAML: %q", invalid)
		}
	}
}

func TestDefinitionFile_EnvironmentAndFilesRoundTrip(t *testing.T) {
	const input = `type: workflow
id: build
workflow:
  env:
    LOG_LEVEL: debug
    ORDOS_BOARD_URL: {variable: ordos-board-url}
    GITLAB_TOKEN: {secret: gitlab-token}
  files:
    ~/.ssh/known_hosts: {variable: git-known-hosts}
    ~/.ssh/id_ed25519: {secret: git-key}
    ~/.gitconfig: |
      [user]
        name = Demo
steps:
  - name: build
    env: {LOG_LEVEL: ""}
    jobs: [build]
jobs:
  build:
    files: {empty: ""}
`
	encoded, err := readDefinitionFile("-", strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	document, err := folder.Decode(encoded)
	if err != nil {
		t.Fatal(err)
	}
	body, err := document.Body("workflow")
	if err != nil {
		t.Fatal(err)
	}
	var spec api.WorkflowSpec
	if err := json.Unmarshal(body, &spec); err != nil {
		t.Fatal(err)
	}
	if spec.Env["ORDOS_BOARD_URL"].Variable == nil || *spec.Env["ORDOS_BOARD_URL"].Variable != "ordos-board-url" || spec.Env["GITLAB_TOKEN"].Secret == nil || *spec.Env["GITLAB_TOKEN"].Secret != "gitlab-token" || spec.Files["~/.gitconfig"].Literal != "[user]\n  name = Demo\n" || spec.Files["~/.ssh/id_ed25519"].Secret == nil || *spec.Files["~/.ssh/id_ed25519"].Secret != "git-key" {
		t.Fatalf("values lost on import: %+v", spec)
	}
	var output map[string]any
	if err := json.Unmarshal(encoded, &output); err != nil {
		t.Fatal(err)
	}
	yamlData, err := yaml.Marshal(output)
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{string(encoded), string(yamlData)} {
		again, err := readDefinitionFile("-", strings.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		var restored map[string]any
		if err := json.Unmarshal(again, &restored); err != nil || !reflect.DeepEqual(restored, output) {
			t.Fatalf("round trip changed the definition: %s, %v", again, err)
		}
	}
}
