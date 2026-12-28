package api

import (
	"bytes"
	"encoding/json"
	"fmt"

	"code.kilantis.com/ordos/internal/definitions"
	"github.com/danielgtaylor/huma/v2"
)

// WorkflowValue is a literal string or a reference. Drafts may leave its name empty.
type WorkflowValue struct {
	Literal   string
	Secret    *string
	Variable  *string
	Parameter *string
}

func (v WorkflowValue) MarshalJSON() ([]byte, error) {
	var reference map[string]string
	for _, ref := range []struct {
		kind string
		name *string
	}{{"secret", v.Secret}, {"variable", v.Variable}, {"parameter", v.Parameter}} {
		if ref.name == nil {
			continue
		}
		if reference != nil || v.Literal != "" {
			return nil, fmt.Errorf("workflow value must have exactly one source")
		}
		reference = map[string]string{ref.kind: *ref.name}
	}
	if reference != nil {
		return json.Marshal(reference)
	}
	return json.Marshal(v.Literal)
}

func (v *WorkflowValue) UnmarshalJSON(data []byte) error {
	var value WorkflowValue
	data = bytes.TrimSpace(data)
	if len(data) > 0 && data[0] == '"' {
		if err := json.Unmarshal(data, &value.Literal); err != nil {
			return err
		}
	} else {
		decoder := json.NewDecoder(bytes.NewReader(data))
		opening, err := decoder.Token()
		if err != nil || opening != json.Delim('{') || !decoder.More() {
			return fmt.Errorf("workflow value must be a string, {secret: name}, {variable: name} or {parameter: name}")
		}
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		var name *string
		if err := decoder.Decode(&name); err != nil || name == nil {
			return fmt.Errorf("workflow value reference name must be a string")
		}
		if decoder.More() {
			return fmt.Errorf("workflow value must reference exactly one secret, variable or parameter")
		}
		if _, err := decoder.Token(); err != nil {
			return err
		}
		switch token {
		case "secret":
			value.Secret = name
		case "variable":
			value.Variable = name
		case "parameter":
			value.Parameter = name
		default:
			return fmt.Errorf("workflow value reference must use secret, variable or parameter")
		}
	}
	*v = value
	return nil
}

func (WorkflowValue) Schema(huma.Registry) *huma.Schema {
	return &huma.Schema{OneOf: []*huma.Schema{
		{Type: "string"}, referenceSchema("secret"), referenceSchema("variable"), referenceSchema("parameter"),
	}}
}

func referenceSchema(name string) *huma.Schema {
	return &huma.Schema{
		Type:       "object",
		Properties: map[string]*huma.Schema{name: {Type: "string"}},
		Required:   []string{name}, AdditionalProperties: false,
	}
}

// WorkflowFile is the source of a file destination: a WorkflowValue, a prompt,
// text and references to prompts in a list, or {resource: key}.
type WorkflowFile struct {
	WorkflowValue
	Prompt   definitions.Prompt
	Resource *string
}

func (f WorkflowFile) MarshalJSON() ([]byte, error) {
	if f.Prompt != nil || f.Resource != nil {
		if f.Prompt != nil && f.Resource != nil || f.WorkflowValue != (WorkflowValue{}) {
			return nil, fmt.Errorf("workflow file must have exactly one source")
		}
		if f.Resource != nil {
			return json.Marshal(map[string]string{"resource": *f.Resource})
		}
		return json.Marshal(f.Prompt)
	}
	return json.Marshal(f.WorkflowValue)
}

func (f *WorkflowFile) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	var reference map[string]json.RawMessage
	if len(data) > 0 && data[0] == '[' || json.Unmarshal(data, &reference) == nil && reference["prompt"] != nil {
		var prompt definitions.Prompt
		if err := json.Unmarshal(data, &prompt); err != nil {
			return err
		}
		if prompt == nil {
			prompt = definitions.Prompt{}
		}
		*f = WorkflowFile{Prompt: prompt}
		return nil
	}
	if raw, found := reference["resource"]; found && len(reference) == 1 {
		var resource *string
		if err := json.Unmarshal(raw, &resource); err != nil || resource == nil {
			return fmt.Errorf("a resource reference must be a string")
		}
		*f = WorkflowFile{Resource: resource}
		return nil
	}
	var value WorkflowValue
	if err := json.Unmarshal(data, &value); err != nil {
		return fmt.Errorf("workflow file must be a string, {secret: name}, {variable: name}, {parameter: name}, {resource: key}, {prompt: name}, {prompt: {variable: name}} or a list of text and prompt references")
	}
	*f = WorkflowFile{WorkflowValue: value}
	return nil
}

func (WorkflowFile) Schema(registry huma.Registry) *huma.Schema {
	return &huma.Schema{OneOf: append(WorkflowValue{}.Schema(registry).OneOf, referenceSchema("resource"), promptReference(), promptList())}
}

// VersionVariable stands for definitions.Variable in the API schema: text, or
// {experiment, arms}.
type VersionVariable struct{}

func (VersionVariable) Schema(huma.Registry) *huma.Schema {
	return &huma.Schema{OneOf: []*huma.Schema{{Type: "string"}, {
		Type: "object",
		Properties: map[string]*huma.Schema{
			"experiment": {Type: "string"},
			"arms":       {Type: "object", AdditionalProperties: &huma.Schema{Type: "string"}},
		},
		Required: []string{"experiment", "arms"}, AdditionalProperties: false,
	}}}
}

// Prompt stands for definitions.Prompt in the API schema: text, {prompt: name},
// {prompt: {variable: name}} or a list of these.
type Prompt struct{}

func (Prompt) Schema(huma.Registry) *huma.Schema {
	return &huma.Schema{OneOf: []*huma.Schema{{Type: "string"}, promptReference(), promptList()}}
}

func promptReference() *huma.Schema {
	return &huma.Schema{
		Type:       "object",
		Properties: map[string]*huma.Schema{"prompt": {OneOf: []*huma.Schema{{Type: "string", MinLength: new(1)}, referenceSchema("variable")}}},
		Required:   []string{"prompt"}, AdditionalProperties: false,
	}
}

func promptList() *huma.Schema {
	return &huma.Schema{Type: "array", Items: &huma.Schema{OneOf: []*huma.Schema{{Type: "string"}, promptReference()}}}
}
