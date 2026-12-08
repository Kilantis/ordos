// Package folder reads workflow and trigger definition files and assembles a
// definitions folder, whose definitions may be split into fragments anywhere in
// its tree. The CLI and the server share it so that a file means the same
// thing wherever it is read.
package folder

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"gopkg.in/yaml.v3"
)

// MaxFileBytes bounds one definition file, before and after its conversion to JSON.
const MaxFileBytes = 1 << 20

// ToJSON converts one JSON or YAML document to JSON. YAML uses the JSON field
// names without aliases, merge keys or custom tags. limit bounds both the
// input and the converted document.
func ToJSON(data []byte, limit int) (json.RawMessage, error) {
	if len(data) > limit {
		return nil, fmt.Errorf("definition exceeds the %d-byte request limit", limit)
	}
	if json.Valid(data) {
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.UseNumber()
		if err := checkJSONKeys(decoder); err != nil {
			return nil, err
		}
		return json.RawMessage(data), nil
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var document yaml.Node
	if err := decoder.Decode(&document); err != nil {
		return nil, fmt.Errorf("read YAML definition: %w", err)
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, errors.New("definition must contain exactly one YAML document")
	}
	value, err := yamlJSON(&document, 0)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("convert YAML definition to JSON: %w", err)
	}
	if len(encoded) > limit {
		return nil, fmt.Errorf("converted definition exceeds the %d-byte request limit", limit)
	}
	return encoded, nil
}

// checkJSONKeys checks keys before decoding into maps, which would discard duplicates.
// The caller has already checked JSON syntax.
func checkJSONKeys(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	switch token {
	case json.Delim('{'):
		keys := map[string]bool{}
		for decoder.More() {
			token, err := decoder.Token()
			if err != nil {
				return err
			}
			key := token.(string)
			if keys[key] {
				return fmt.Errorf("duplicate JSON key %q", key)
			}
			keys[key] = true
			if err := checkJSONKeys(decoder); err != nil {
				return err
			}
		}
	case json.Delim('['):
		for decoder.More() {
			if err := checkJSONKeys(decoder); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	_, err = decoder.Token()
	return err
}

// yamlJSON converts a YAML node to the equivalent JSON value, refusing the
// YAML features JSON cannot express.
func yamlJSON(node *yaml.Node, depth int) (any, error) {
	if depth > 100 {
		return nil, errors.New("YAML definition nesting exceeds 100 levels")
	}
	switch node.Kind {
	case yaml.DocumentNode:
		if len(node.Content) == 1 {
			return yamlJSON(node.Content[0], depth+1)
		}
	case yaml.MappingNode:
		if node.Tag != "!!map" {
			return nil, fmt.Errorf("YAML line %d: unsupported mapping tag %q", node.Line, node.Tag)
		}
		value := orderedObject{values: make(map[string]any, len(node.Content)/2)}
		for index := 0; index < len(node.Content); index += 2 {
			key := node.Content[index]
			if key.Kind != yaml.ScalarNode || key.Tag != "!!str" {
				return nil, fmt.Errorf("YAML line %d: mapping keys must be strings", key.Line)
			}
			if _, exists := value.values[key.Value]; exists {
				return nil, fmt.Errorf("YAML line %d: duplicate key %q", key.Line, key.Value)
			}
			item, err := yamlJSON(node.Content[index+1], depth+1)
			if err != nil {
				return nil, err
			}
			value.keys = append(value.keys, key.Value)
			value.values[key.Value] = item
		}
		return value, nil
	case yaml.SequenceNode:
		if node.Tag != "!!seq" {
			return nil, fmt.Errorf("YAML line %d: unsupported sequence tag %q", node.Line, node.Tag)
		}
		value := make([]any, len(node.Content))
		for index, child := range node.Content {
			item, err := yamlJSON(child, depth+1)
			if err != nil {
				return nil, err
			}
			value[index] = item
		}
		return value, nil
	case yaml.ScalarNode:
		switch node.Tag {
		case "!!str", "!!timestamp":
			return node.Value, nil
		case "!!bool", "!!int", "!!float", "!!null":
			var value any
			if err := node.Decode(&value); err != nil {
				return nil, err
			}
			return value, nil
		}
	}
	return nil, fmt.Errorf("YAML line %d: unsupported value or tag %q", node.Line, node.Tag)
}

// orderedObject encodes a YAML mapping as a JSON object with the keys in
// document order, which declarations listed in display order rely on.
type orderedObject struct {
	keys   []string
	values map[string]any
}

func (o orderedObject) MarshalJSON() ([]byte, error) {
	var out bytes.Buffer
	out.WriteByte('{')
	for index, key := range o.keys {
		if index > 0 {
			out.WriteByte(',')
		}
		name, err := json.Marshal(key)
		if err != nil {
			return nil, err
		}
		value, err := json.Marshal(o.values[key])
		if err != nil {
			return nil, err
		}
		out.Write(name)
		out.WriteByte(':')
		out.Write(value)
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}

// Document is the envelope of a definition file. A workflow carries its
// settings under Workflow, with its steps, jobs and prompts beside them at the
// root; a trigger carries Definition.
type Document struct {
	Type       string          `json:"type"`
	ID         string          `json:"id"`
	Definition json.RawMessage `json:"definition,omitempty"`
	Workflow   json.RawMessage `json:"workflow,omitempty"`
	Steps      json.RawMessage `json:"steps,omitempty"`
	Jobs       json.RawMessage `json:"jobs,omitempty"`
	Prompts    json.RawMessage `json:"prompts,omitempty"`
}

// Decode reads a definition file converted by ToJSON. Unknown fields are refused.
func Decode(body []byte) (Document, error) {
	var document Document
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&document); err != nil {
		return Document{}, err
	}
	return document, nil
}

// Collection names the draft collection of a definition type.
func Collection(kind string) (string, error) {
	switch kind {
	case "workflow":
		return "workflows", nil
	case "trigger":
		return "triggers", nil
	default:
		return "", fmt.Errorf("definition type must be workflow or trigger, got %q", kind)
	}
}

// Body returns the value a draft stores for the document, read as the given
// kind: a workflow's settings with its steps, jobs and prompts joined in, or a
// trigger's definition.
func (d Document) Body(kind string) (json.RawMessage, error) {
	switch kind {
	case "workflow":
		return d.workflowBody()
	case "trigger":
		if len(d.Workflow) != 0 || len(d.Steps) != 0 || len(d.Jobs) != 0 || len(d.Prompts) != 0 {
			return nil, errors.New("a trigger declares only its definition object")
		}
		if !isJSONObject(d.Definition) {
			return nil, errors.New("a trigger requires a definition object")
		}
		return d.Definition, nil
	}
	_, err := Collection(kind)
	return nil, err
}

func (d Document) workflowBody() (json.RawMessage, error) {
	if len(d.Definition) != 0 {
		return nil, errors.New("a workflow declares a workflow object, not definition")
	}
	var workflow map[string]json.RawMessage
	if json.Unmarshal(d.Workflow, &workflow) != nil || workflow == nil {
		return nil, errors.New("a workflow requires a workflow object, even when empty")
	}
	for _, part := range []struct {
		name  string
		value json.RawMessage
		list  bool
	}{{"steps", d.Steps, true}, {"jobs", d.Jobs, false}, {"prompts", d.Prompts, false}} {
		if _, nested := workflow[part.name]; nested {
			return nil, errors.New("steps, jobs and prompts belong at the document root, not inside workflow")
		}
		if len(part.value) == 0 {
			continue
		}
		if part.list && !isJSONArray(part.value) {
			return nil, fmt.Errorf("%s must be a list", part.name)
		}
		if !part.list && !isJSONObject(part.value) {
			return nil, fmt.Errorf("%s must be an object", part.name)
		}
		workflow[part.name] = part.value
	}
	return json.Marshal(workflow)
}

func isJSONObject(raw json.RawMessage) bool {
	var value map[string]json.RawMessage
	return json.Unmarshal(raw, &value) == nil && value != nil
}

func isJSONArray(raw json.RawMessage) bool {
	var value []json.RawMessage
	return json.Unmarshal(raw, &value) == nil && value != nil
}
