package folder

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/documents"
)

func TestWorkflowDocuments_AssembleBack(t *testing.T) {
	body := json.RawMessage(`{"name":"Delivery","description":"Codes the ticket.\nThen reviews it.","image":"busybox","steps":[{"name":"build","jobs":["build","check"]}],"jobs":{"build":{"commands":[{"run":"echo \"$HOME\"\nls"}]},"check":{"commands":[{"run":"true"}]},".odd":{"commands":[{"run":"true"}]}},"prompts":{"plan":"Plan: 1\n","notes.txt":"Short.","bad/name":"Kept inline."}}`)
	written, err := WorkflowDocuments("delivery", body)
	if err != nil {
		t.Fatal(err)
	}
	paths := slices.Sorted(maps.Keys(written))
	want := []string{"workflows/delivery/jobs/build.yaml", "workflows/delivery/jobs/check.yaml", "workflows/delivery/prompts/notes.txt", "workflows/delivery/prompts/plan.md", "workflows/delivery/steps.yaml", "workflows/delivery/workflow.yaml"}
	if !slices.Equal(paths, want) {
		t.Fatalf("files %v, want %v", paths, want)
	}
	workflow := written["workflows/delivery/workflow.yaml"]
	for _, line := range []string{".odd:", "plan: {file: prompts/plan.md}", "notes.txt: {file: prompts/notes.txt}", "bad/name: Kept inline."} {
		if !strings.Contains(string(workflow), line) {
			t.Errorf("workflow.yaml lacks %q:\n%s", line, workflow)
		}
	}
	if text := string(written["workflows/delivery/prompts/plan.md"]); text != "Plan: 1\n" {
		t.Errorf("plan.md = %q", text)
	}
	trigger, err := TriggerDocument("gitlab", json.RawMessage(`{"path":"/api/v1/hooks/gitlab","verification":{"kind":"none"}}`))
	if err != nil {
		t.Fatal(err)
	}
	files := maps.Clone(written)
	files[TriggerFile("gitlab")] = trigger
	objects := readBack(t, files)
	if len(objects) != 2 {
		t.Fatalf("read %d objects", len(objects))
	}
	for at, want := range map[string]json.RawMessage{"workflows/delivery": body, "triggers/gitlab": json.RawMessage(`{"path":"/api/v1/hooks/gitlab","verification":{"kind":"none"}}`)} {
		if got := objects[at].Value; canonical(t, got) != canonical(t, want) {
			t.Errorf("%s: got %s, want %s\nfile:\n%s", at, got, want, workflow)
		}
	}
}

// readBack reads the objects of a written folder.
func readBack(t *testing.T, files map[string][]byte) map[string]Object {
	t.Helper()
	declared, err := documents.Read(files)
	if err != nil {
		t.Fatal(err)
	}
	objects, err := Read(declared, documents.MapReader(files), false)
	if err != nil {
		t.Fatal(err)
	}
	return objects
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
	document, err := VariablesDocument(map[string]definitions.Variable{
		"channel": definitions.Plain("#builds"), "Région du dépôt": definitions.Plain("eu-west\nsecond line"), "count": definitions.Plain("3"),
		"model": {Experiment: "models", Arms: map[string]string{"a": "large", "2": "true"}},
	}, map[string]definitions.Experiment{"models": {"a": 80, "2": 20}})
	if err != nil {
		t.Fatal(err)
	}
	objects := readBack(t, map[string][]byte{VariablesFile: document})
	for at, want := range map[string]string{
		"variables/channel": `"#builds"`, "variables/Région du dépôt": `"eu-west\nsecond line"`, "variables/count": `"3"`,
		"variables/model": `{"arms":{"2":"true","a":"large"},"experiment":"models"}`, "experiments/models": `{"2":20,"a":80}`,
	} {
		if got := string(objects[at].Value); got != want {
			t.Errorf("%s = %s, want %s, from\n%s", at, got, want, document)
		}
	}
	if len(objects) != 5 {
		t.Errorf("objects = %v", objects)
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
	objects := readBack(t, files)
	for name, text := range prompts {
		if got := canonical(t, objects["prompts/"+name].Value); got != canonical(t, mustEncode(t, text)) {
			t.Errorf("prompt %s = %s", name, got)
		}
	}
	if string(objects["context"].Value) != string(context) || len(objects) != 4 {
		t.Fatalf("read back %v from\n%s", objects, files[ProjectFile])
	}
	if empty, err := ProjectDocuments(nil, nil, nil); err != nil || len(empty) != 0 {
		t.Fatalf("no prompts wrote %v, %v", empty, err)
	}
}

func mustEncode(t *testing.T, value any) json.RawMessage {
	t.Helper()
	encoded, err := encode(value)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

func TestWorkflowDocuments_NestWorkflowsByID(t *testing.T) {
	body := json.RawMessage(`{"description":"Reviews a change.","steps":[{"name":"read","description":"Reads it.","jobs":["read"]}],"jobs":{"read":{"description":"Reads it.","files":{"kit/":{"resource":"kit/"}},"commands":[{"run":"true"}]}}}`)
	files := map[string][]byte{}
	for _, id := range []string{"team", "team/review", "team/review/fast"} {
		written, err := WorkflowDocuments(id, body)
		if err != nil {
			t.Fatal(err)
		}
		for name, data := range written {
			if _, taken := files[name]; taken {
				t.Fatalf("%s is written by two workflows", name)
			}
			files[name] = data
		}
	}
	if files["workflows/team/review/jobs/read.yaml"] == nil {
		t.Fatalf("team/review is not in its own directory: %v", slices.Sorted(maps.Keys(files)))
	}
	objects := readBack(t, files)
	if len(objects) != 3 {
		t.Fatalf("read back %v", objects)
	}
	for at, one := range objects {
		if canonical(t, one.Value) != canonical(t, body) {
			t.Errorf("%s = %s, want %s", at, one.Value, body)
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
