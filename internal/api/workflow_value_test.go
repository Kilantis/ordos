package api_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"code.kilantis.com/ordos/internal/api"
)

func TestWorkflowValueJSON(t *testing.T) {
	for _, input := range []string{`""`, `"debug"`, `"[user]\n  name = Demo\n"`, `{"secret":"git-key"}`, `{"variable":"region"}`, `{"parameter":"ordos-board-url"}`, `{"secret":""}`, `{"variable":""}`, `{"parameter":""}`} {
		t.Run(input, func(t *testing.T) {
			var value api.WorkflowValue
			if err := json.Unmarshal([]byte(input), &value); err != nil {
				t.Fatal(err)
			}
			out, err := json.Marshal(value)
			if err != nil || string(out) != input {
				t.Fatalf("round trip: %s, %v", out, err)
			}
		})
	}
	for _, input := range []string{`null`, `true`, `42`, `[]`, `{}`, `{"secret":null}`, `{"secret":42}`, `{"secret":"a","variable":"b"}`, `{"variable":"a","parameter":"b"}`, `{"secret":"a","extra":"b"}`, `{"value":"literal"}`, `{"secret":"a","secret":"b"}`} {
		t.Run(input, func(t *testing.T) {
			var value api.WorkflowValue
			if err := json.Unmarshal([]byte(input), &value); err == nil {
				t.Fatal("accepted invalid value")
			}
		})
	}
}

func TestWorkflowSchema(t *testing.T) {
	server, _ := newTestServer(t, &testProject{})
	data, err := server.OpenAPI()
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Properties map[string]struct {
					MinItems             int `json:"minItems"`
					AdditionalProperties struct {
						OneOf []map[string]any `json:"oneOf"`
					} `json:"additionalProperties"`
				} `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	steps, ok := doc.Components.Schemas["WorkflowSpec"].Properties["steps"]
	if !ok || steps.MinItems != 0 {
		t.Fatal("workflow schema must allow empty steps in summaries and drafts")
	}
	choices := doc.Components.Schemas["WorkflowJob"].Properties["env"].AdditionalProperties.OneOf
	if len(choices) != 4 || choices[0]["type"] != "string" {
		t.Fatalf("missing value union: %v", choices)
	}
	for i, key := range []string{"secret", "variable", "parameter"} {
		if choices[i+1]["additionalProperties"] != false || !reflect.DeepEqual(choices[i+1]["required"], []any{key}) {
			t.Fatalf("reference schema is not exclusive: %v", choices[i+1])
		}
	}
}
