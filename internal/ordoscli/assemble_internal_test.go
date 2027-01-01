//go:build integration

package ordoscli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestAssemble_WritesOneDocumentPerWorkflowAndTrigger(t *testing.T) {
	output := filepath.Join(t.TempDir(), "assembled")
	transport, shown, err := callOrdos(t, nil, "definitions", "assemble", demoFolder(t), "--output", output)
	if err != nil {
		t.Fatal(err)
	}
	if len(transport.requests) != 0 {
		t.Fatalf("sent %d requests", len(transport.requests))
	}
	entries, err := os.ReadDir(output)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if !slices.Equal(names, []string{"trigger.source.json", "workflow.build.json"}) {
		t.Fatalf("written files = %v", names)
	}
	data, err := os.ReadFile(filepath.Join(output, "workflow.build.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got, want any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{"type":"workflow","id":"build","workflow":{},
		"steps":[{"name":"compile","jobs":["compile"]}],
		"jobs":{"compile":{"image":"golang","commands":[{"run":"make"}]}}}`), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("workflow.build.json = %s", data)
	}
	shows(t, shown, "workflows/build build/jobs.yaml, build/workflow.yaml workflow.build.json", "triggers/source source.json trigger.source.json")

	if _, _, err := callOrdos(t, nil, "definitions", "assemble", demoFolder(t), "--output", output); err == nil || !strings.Contains(err.Error(), "is not empty") {
		t.Fatalf("existing output: %v", err)
	}
	if _, _, err := callOrdos(t, nil, "definitions", "assemble", demoFolder(t)); err == nil || !strings.Contains(err.Error(), "--output is required") {
		t.Fatalf("no output: %v", err)
	}
}

func TestAssemble_WrittenDocumentsApplyTheSameObjects(t *testing.T) {
	folder := writeFolder(t,
		"build/workflow.yaml", "type: workflow\nid: team/build\nworkflow: {}\nsteps: [{name: compile, jobs: [compile]}]\njobs: {compile: {image: golang, commands: [{run: make}]}}\n",
		"variables.yaml", "type: variables\nexperiments:\n  depth: {short: 80, long: 20}\nvariables:\n  model:\n    experiment: depth\n    arms: {short: small, long: large}\n",
		"project.yaml", "type: project\nprompts:\n  tone: {file: tone.md}\nelements:\n  ticket: {counters: {coverage: {title: Coverage, mode: last}}}\n",
		"tone.md", "Be <brief> & clear.\n",
	)
	assembled := filepath.Join(t.TempDir(), "assembled")
	if _, _, err := callOrdos(t, nil, "definitions", "assemble", folder, "--output", assembled); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(assembled, "workflow.team.build.json")); err != nil || !strings.Contains(string(data), `"id": "team/build"`) {
		t.Fatalf("workflow of a team = %s, %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(assembled, "project.json")); err != nil || !strings.Contains(string(data), "Be <brief> & clear.") {
		t.Fatalf("project = %s, %v", data, err)
	}
	var saved [2]map[string]any
	for index, from := range []string{folder, assembled} {
		transport, _, err := callOrdos(t, ok(`{"id":"draft-1","etag":"1","definitions":{"workflows":{},"triggers":{}}}`, noAssets, savedDraft), "definitions", "sync", "draft-1", from)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(transport.bodies[2]), &saved[index]); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(saved[0], saved[1]) {
		t.Fatalf("the assembled folder declares %v, want %v", saved[1], saved[0])
	}
}

func TestAssemble_Example(t *testing.T) {
	output := filepath.Join(t.TempDir(), "assembled")
	_, shown, err := callOrdos(t, nil, "definitions", "assemble", "../../examples/definitions", "--output", output)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(output, "workflow.review.json"))
	if err != nil {
		t.Fatal(err)
	}
	var review struct {
		Workflow struct {
			Description string `json:"description"`
		} `json:"workflow"`
		Steps []json.RawMessage          `json:"steps"`
		Jobs  map[string]json.RawMessage `json:"jobs"`
	}
	if err := json.Unmarshal(data, &review); err != nil {
		t.Fatal(err)
	}
	if review.Workflow.Description == "" || len(review.Steps) != 1 || review.Jobs["review"] == nil {
		t.Fatalf("example workflow = %s", data)
	}
	if !strings.Contains(shown, "review/jobs.yaml, review/workflow.yaml") {
		t.Errorf("output = %s", shown)
	}
	if _, err := os.Stat(filepath.Join(output, "trigger.demo-source.json")); err != nil {
		t.Fatal(err)
	}
}

func TestAssemble_ProblemsWriteNothing(t *testing.T) {
	oversized := writeFolder(t,
		"small.json", `{"type":"trigger","id":"small","definition":{"path":"/api/v1/hooks/small"}}`,
		"workflow.json", `{"type":"workflow","id":"large","workflow":{},"prompts":{"first":"`+strings.Repeat("a", 600000)+`"}}`,
		"prompts.json", `{"type":"workflow","id":"large","prompts":{"second":"`+strings.Repeat("b", 600000)+`"}}`,
	)
	half := strings.Repeat("x", 600000)
	for _, test := range []struct{ folder, want string }{
		{oversized, "a document holds at most"},
		{writeFolder(t, "a.yaml", "type: variables\nvariables: {a: "+half+"}\n", "b.yaml", "type: variables\nvariables: {b: "+half+"}\n"), "variables.json: a document holds at most"},
		{writeFolder(t, "a.yaml", "type: project\nprompts: {a: "+half+"}\n", "b.yaml", "type: project\nprompts: {b: "+half+"}\n"), "project.json: a document holds at most"},
		{writeFolder(t, "w.yaml", "type: workflow\nid: build\nworkflow: {assets: demo/v1}\n"), "assets"},
	} {
		output := t.TempDir()
		_, _, err := callOrdos(t, nil, "definitions", "assemble", test.folder, "--output", output)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("error = %v, want %q", err, test.want)
		}
		if entries, err := os.ReadDir(output); err != nil || len(entries) != 0 {
			t.Errorf("a refused folder left files: %v, %v", entries, err)
		}
	}
}
