package folder_test

import (
	"encoding/json"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/definitions/folder"
)

func TestBody_JoinsRootSectionsIntoTheWorkflow(t *testing.T) {
	document, err := folder.Decode([]byte(`{"type":"workflow","id":"review","workflow":{"image":"busybox"},"steps":[{"name":"build","jobs":["compile"]}],"jobs":{"compile":{"commands":[{"run":"go build ./..."}]}},"prompts":{"review":"Read the change"}}`))
	if err != nil {
		t.Fatal(err)
	}
	body, err := document.Body("workflow")
	if err != nil {
		t.Fatal(err)
	}
	var got, want any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{"image":"busybox","steps":[{"name":"build","jobs":["compile"]}],"jobs":{"compile":{"commands":[{"run":"go build ./..."}]}},"prompts":{"review":"Read the change"}}`), &want); err != nil {
		t.Fatal(err)
	}
	if string(mustJSON(t, got)) != string(mustJSON(t, want)) {
		t.Fatalf("body = %s", body)
	}
	if _, err := document.Body("trigger"); err == nil {
		t.Fatal("a workflow document was read as a trigger")
	}
}

func TestBody_RefusesMisplacedOrMalformedSections(t *testing.T) {
	for _, test := range []struct {
		name     string
		kind     string
		document folder.Document
	}{
		{"nested steps", "workflow", folder.Document{Workflow: raw(`{"steps":[]}`), Steps: raw(`[]`)}},
		{"nested jobs", "workflow", folder.Document{Workflow: raw(`{"jobs":{}}`)}},
		{"nested prompts", "workflow", folder.Document{Workflow: raw(`{"prompts":{"nested":"text"}}`)}},
		{"null steps", "workflow", folder.Document{Workflow: raw(`{}`), Steps: raw(`null`)}},
		{"object steps", "workflow", folder.Document{Workflow: raw(`{}`), Steps: raw(`{}`)}},
		{"string steps", "workflow", folder.Document{Workflow: raw(`{}`), Steps: raw(`"step"`)}},
		{"list jobs", "workflow", folder.Document{Workflow: raw(`{}`), Jobs: raw(`[]`)}},
		{"missing workflow", "workflow", folder.Document{Steps: raw(`[]`)}},
		{"null workflow", "workflow", folder.Document{Workflow: raw(`null`)}},
		{"workflow with definition", "workflow", folder.Document{Workflow: raw(`{}`), Definition: raw(`{}`)}},
		{"trigger with prompts", "trigger", folder.Document{Definition: raw(`{}`), Prompts: raw(`{"review":"text"}`)}},
		{"trigger with steps", "trigger", folder.Document{Definition: raw(`{}`), Steps: raw(`[]`)}},
		{"trigger without definition", "trigger", folder.Document{}},
		{"unknown kind", "hook", folder.Document{Definition: raw(`{}`)}},
	} {
		if body, err := test.document.Body(test.kind); err == nil {
			t.Errorf("%s: accepted %s", test.name, body)
		}
	}
	if body, err := (folder.Document{Workflow: raw(`{}`), Steps: raw(`[]`)}).Body("workflow"); err != nil || string(body) != `{"steps":[]}` {
		t.Fatalf("empty steps: %s, %v", body, err)
	}
}

func TestDecode_RefusesUnknownFields(t *testing.T) {
	if _, err := folder.Decode([]byte(`{"type":"workflow","id":"new","workflow":{},"stpes":[]}`)); err == nil {
		t.Fatal("accepted a misspelled field")
	}
}

func raw(text string) json.RawMessage { return json.RawMessage(text) }

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

func TestToJSONRejectsDuplicateKeys(t *testing.T) {
	for _, input := range []string{
		`{"type":"workflow","type":"trigger"}`,
		`{"jobs":{"build":{"image":"first"},"build":{"image":"second"}}}`,
		`{"prompts":{"review":"first","review":"second"}}`,
		`{"steps":[{"name":"first","name":"second"}]}`,
		`{"jobs":{"build":{},"bu\u0069ld":{}}}`,
	} {
		if _, err := folder.ToJSON([]byte(input), folder.MaxFileBytes); err == nil || !strings.Contains(err.Error(), "duplicate JSON key") {
			t.Errorf("accepted duplicate keys in %s: %v", input, err)
		}
	}
}

func TestToJSONPreservesJSONValues(t *testing.T) {
	// Equal names in separate objects are allowed; numbers keep their precision.
	input := `{"jobs":{"first":{"retries":12345678901234567890},"second":{"retries":1}},"values":[null,true,1e1000,"text",[],{}]}`
	got, err := folder.ToJSON([]byte(input), folder.MaxFileBytes)
	if err != nil || string(got) != input {
		t.Fatalf("JSON changed: %s, %v", got, err)
	}
}
