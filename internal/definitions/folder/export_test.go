package folder

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/definitions"
)

func TestWorkflowDocuments_AssembleBack(t *testing.T) {
	body := json.RawMessage(`{"name":"Delivery","description":"Codes the ticket.\nThen reviews it.","image":"busybox","steps":[{"name":"build","jobs":["build","check"]}],"jobs":{"build":{"commands":[{"run":"echo \"$HOME\"\nls"}]},"check":{"commands":[{"run":"true"}]},".odd":{"commands":[{"run":"true"}]}},"prompts":{"plan":"Plan: 1\n","notes.txt":"Short.","bad/name":"Kept inline."}}`)
	documents, err := WorkflowDocuments("delivery", body)
	if err != nil {
		t.Fatal(err)
	}
	paths := slices.Sorted(maps.Keys(documents))
	want := []string{"workflows/delivery/jobs/build.yaml", "workflows/delivery/jobs/check.yaml", "workflows/delivery/prompts/notes.txt", "workflows/delivery/prompts/plan.md", "workflows/delivery/steps.yaml", "workflows/delivery/workflow.yaml"}
	if !slices.Equal(paths, want) {
		t.Fatalf("files %v, want %v", paths, want)
	}
	workflow := documents["workflows/delivery/workflow.yaml"]
	for _, line := range []string{".odd:", "plan: {file: prompts/plan.md}", "notes.txt: {file: prompts/notes.txt}", "bad/name: Kept inline."} {
		if !strings.Contains(string(workflow), line) {
			t.Errorf("workflow.yaml lacks %q:\n%s", line, workflow)
		}
	}
	if text := string(documents["workflows/delivery/prompts/plan.md"]); text != "Plan: 1\n" {
		t.Errorf("plan.md = %q", text)
	}
	trigger, err := TriggerDocument("gitlab", json.RawMessage(`{"path":"/api/v1/hooks/gitlab","verification":{"kind":"none"}}`))
	if err != nil {
		t.Fatal(err)
	}
	files := maps.Clone(documents)
	files[TriggerFile("gitlab")] = trigger
	definitions, err := Assemble(files, MapReader(files))
	if err != nil {
		t.Fatalf("%v\n%s", err, workflow)
	}
	if len(definitions) != 2 {
		t.Fatalf("assembled %d definitions", len(definitions))
	}
	for _, definition := range definitions {
		kind := definition.Type
		got, err := definition.Body(kind)
		if err != nil {
			t.Fatal(err)
		}
		want := body
		if kind == "trigger" {
			want = json.RawMessage(`{"path":"/api/v1/hooks/gitlab","verification":{"kind":"none"}}`)
		}
		if canonical(t, got) != canonical(t, want) {
			t.Errorf("%s: got %s, want %s\nfile:\n%s", kind, got, want, workflow)
		}
	}
}

// canonical writes JSON with sorted keys, to compare values.
func canonical(t *testing.T, data json.RawMessage) string {
	t.Helper()
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatal(err)
	}
	sorted, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(sorted)
}

func TestVariablesDocument_ReadsBack(t *testing.T) {
	written := VariableSet{
		Variables: map[string]definitions.Variable{
			"channel": definitions.Plain("#builds"), "Région du dépôt": definitions.Plain("eu-west\nsecond line"), "count": definitions.Plain("3"),
			"model": {Experiment: "models", Arms: map[string]string{"a": "large", "2": "true"}},
		},
		Experiments: map[string]definitions.Experiment{"models": {"a": 80, "2": 20}},
	}
	document, err := VariablesDocument(written)
	if err != nil {
		t.Fatal(err)
	}
	read, err := Variables(map[string][]byte{VariablesFile: document})
	if err != nil {
		t.Fatalf("%v\n%s", err, document)
	}
	if !reflect.DeepEqual(read, written) {
		t.Fatalf("read %v, want %v, from\n%s", read, written, document)
	}
	assembled, err := Assemble(map[string][]byte{VariablesFile: document}, nil)
	if err != nil || len(assembled) != 0 {
		t.Fatalf("assembling a variables file alone: %v, %v", assembled, err)
	}
}

func TestVariables_MergesFilesAndRefusesDuplicates(t *testing.T) {
	read, err := Variables(map[string][]byte{
		"a.yaml": []byte("type: variables\nvariables:\n  first: one\n"),
		"b.yaml": []byte("type: variables\nvariables:\n  second: two\n"),
	})
	if err != nil || read.Variables["first"].Value != "one" || read.Variables["second"].Value != "two" {
		t.Fatalf("merged %v, %v", read, err)
	}
	for name, files := range map[string]map[string][]byte{
		"declared twice":              {"a.yaml": []byte("type: variables\nvariables: {x: one}\n"), "b.yaml": []byte("type: variables\nvariables: {x: two}\n")},
		"experiment declared twice":   {"a.yaml": []byte("type: variables\nexperiments: {x: {a: 1}}\n"), "b.yaml": []byte("type: variables\nexperiments: {x: {a: 1}}\n")},
		"missing weight":              {"a.yaml": []byte("type: variables\nexperiments: {x: {a: null, b: 1}}\n")},
		"missing text":                {"a.yaml": []byte("type: variables\nvariables: {v: {experiment: x, arms: {a: null}}}\n")},
		"weight not a whole number":   {"a.yaml": []byte("type: variables\nexperiments: {x: {a: 0.5}}\n")},
		"unknown field of a variable": {"a.yaml": []byte("type: variables\nvariables: {x: {experiment: y, arms: {a: one}, weight: 1}}\n")},
		"not text":                    {"a.yaml": []byte("type: variables\nvariables: {x: 3}\n")},
		"with an id":                  {"a.yaml": []byte("type: variables\nid: x\nvariables: {x: one}\n")},
		"not an object":               {"a.yaml": []byte("type: variables\nvariables: [x]\n")},
	} {
		if _, err := Variables(files); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	_, err = Variables(map[string][]byte{"a.yaml": []byte("type: variables\nvariables: {x: one}\n"), "b.yaml": []byte("type: variables\nvariables: {x: two}\n")})
	if err == nil || !strings.Contains(err.Error(), "a.yaml") || !strings.Contains(err.Error(), "b.yaml") {
		t.Fatalf("duplicate error names both files: %v", err)
	}
}

func TestProjectDocuments_ReadBack(t *testing.T) {
	prompts := map[string]string{"vocabulary": "Say knowledge base.\n", "notes.txt": "Short.", "bad name": "Inline."}
	context := json.RawMessage(`[{"prompt":"vocabulary"},"Answer in French."]`)
	files, err := ProjectDocuments(prompts, context, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"project.yaml", "prompts/notes.txt", "prompts/vocabulary.md"}; !slices.Equal(slices.Sorted(maps.Keys(files)), want) {
		t.Fatalf("files = %v", slices.Sorted(maps.Keys(files)))
	}
	if !strings.HasPrefix(string(files[ProjectFile]), "type: project\n") {
		t.Fatalf("project file type:\n%s", files[ProjectFile])
	}
	project, err := ReadProject(files, MapReader(files))
	if err != nil {
		t.Fatalf("%v\n%s", err, files[ProjectFile])
	}
	if !maps.Equal(project.Prompts, prompts) || string(project.Context) != string(context) {
		t.Fatalf("read back %v %s from\n%s", project.Prompts, project.Context, files[ProjectFile])
	}
	if empty, err := ProjectDocuments(nil, nil, nil); err != nil || len(empty) != 0 {
		t.Fatalf("no prompts wrote %v, %v", empty, err)
	}
}

func TestWorkflowDocuments_NestWorkflowsByID(t *testing.T) {
	body := json.RawMessage(`{"description":"Reviews a change.","steps":[{"name":"read","description":"Reads it.","jobs":["read"]}],"jobs":{"read":{"description":"Reads it.","files":{"kit/":{"resource":"kit/"}},"commands":[{"run":"true"}]}}}`)
	files := map[string][]byte{}
	for _, id := range []string{"team", "team/review", "team/review/fast"} {
		documents, err := WorkflowDocuments(id, body)
		if err != nil {
			t.Fatal(err)
		}
		for name, data := range documents {
			if _, taken := files[name]; taken {
				t.Fatalf("%s is written by two workflows", name)
			}
			files[name] = data
		}
	}
	if files["workflows/team/review/jobs/read.yaml"] == nil {
		t.Fatalf("team/review is not in its own directory: %v", slices.Sorted(maps.Keys(files)))
	}
	read, err := Assemble(files, MapReader(files))
	if err != nil || len(read) != 3 {
		t.Fatalf("read back %d definitions, %v", len(read), err)
	}
	for _, one := range read {
		got, err := one.Body("workflow")
		if err != nil {
			t.Fatal(err)
		}
		if canonical(t, got) != canonical(t, body) {
			t.Errorf("%s = %s, want %s", one.ID, got, body)
		}
	}
}

func TestExportRejectsUnsafeIdentifiers(t *testing.T) {
	for _, id := range []string{"", ".", "..", "../../outside", `..\outside`, "bad\x00name", "team//review", "team/jobs"} {
		if _, err := WorkflowDocuments(id, json.RawMessage(`{"steps":[]}`)); err == nil {
			t.Errorf("workflow ID %q accepted", id)
		}
		if _, err := TriggerDocument(id, json.RawMessage(`{}`)); err == nil {
			t.Errorf("trigger ID %q accepted", id)
		}
	}
}
