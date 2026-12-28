//go:build integration

package ordoscli

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/documents"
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

func TestProject_ReadsStandardInput(t *testing.T) {
	project, err := readProject("-", strings.NewReader("type: workflow\nid: build\nworkflow:\n  priority: 0\n  paused: false\n  env: {DATE: 2026-09-08}\n---\ntype: secrets\nsecrets: [token]\n"))
	if err != nil {
		t.Fatal(err)
	}
	declared, err := project.definitions(false)
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		Priority *int
		Paused   *bool
		Env      map[string]string
	}
	if err := json.Unmarshal(declared["workflows/build"].Value, &workflow); err != nil {
		t.Fatal(err)
	}
	if len(declared) != 1 || !project.hasConfiguration() || workflow.Priority == nil || workflow.Paused == nil || workflow.Env["DATE"] != "2026-09-08" {
		t.Fatalf("declared = %+v", declared)
	}
	for _, input := range []string{
		`{} {}`, "type: workflow\nid: a\nid: b\n", "type: trigger\nid: a\ndefinition:\n  1: value\n",
		"type: trigger\nid: a\ndefinition: !custom {}\n", "type: trigger\nid: a\ndefinition: {at: [.nan]}\n",
		"type: workflow\nid: a\nprompts: {context: {file: context.md}}\n",
		strings.Repeat(" ", documents.MaxFileBytes+1),
	} {
		project, err := readProject("-", strings.NewReader(input))
		if err == nil {
			_, err = project.definitions(false)
		}
		if err == nil {
			t.Errorf("accepted %.80q", input)
		}
	}
}

func TestProject_EnvironmentAndFilesOfAWorkflow(t *testing.T) {
	project, err := readProject("-", strings.NewReader(`type: workflow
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
`))
	if err != nil {
		t.Fatal(err)
	}
	declared, err := project.definitions(false)
	if err != nil {
		t.Fatal(err)
	}
	var spec api.WorkflowSpec
	if err := json.Unmarshal(declared["workflows/build"].Value, &spec); err != nil {
		t.Fatal(err)
	}
	if spec.Env["ORDOS_BOARD_URL"].Variable == nil || *spec.Env["ORDOS_BOARD_URL"].Variable != "ordos-board-url" || spec.Env["GITLAB_TOKEN"].Secret == nil || *spec.Env["GITLAB_TOKEN"].Secret != "gitlab-token" || spec.Files["~/.gitconfig"].Literal != "[user]\n  name = Demo\n" || spec.Files["~/.ssh/id_ed25519"].Secret == nil || *spec.Files["~/.ssh/id_ed25519"].Secret != "git-key" {
		t.Fatalf("values lost: %+v", spec)
	}
}
