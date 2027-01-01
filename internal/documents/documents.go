// Package documents reads the files of a project folder: YAML or JSON
// documents, each an object whose type tells what it declares. The CLI and the
// server share it, so that a file means the same thing wherever it is read.
package documents

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// The types of documents. Definitions are published together as a version;
// configuration applies directly.
var (
	Definitions   = []string{"workflow", "trigger", "variables", "project"}
	Configuration = []string{"parameters", "secrets", "registries", "prices", "execution", "indexing", "lifecycle", "audit"}
)

// MaxFileBytes bounds one file.
const MaxFileBytes = 8 << 20

// maxDepth bounds the nesting of a document.
const maxDepth = 100

// Error reports the problems found in files. Each problem names the files
// involved.
type Error struct {
	Problems []string
}

func (e *Error) Error() string { return strings.Join(e.Problems, "; ") }

// Document is one object declared in a file.
type Document struct {
	// File is the path of the file, relative to the folder.
	File string
	// Place names the document in messages: its file and, when the file holds
	// several documents, the line it starts at.
	Place string
	Type  string
	// Root is the object, type included. Its keys are unique text and it has
	// no alias.
	Root *yaml.Node
}

// Configuration reports whether the document holds configuration, rather than
// definitions.
func (d Document) Configuration() bool { return slices.Contains(Configuration, d.Type) }

// Field returns the value of a field of the document, nil when absent.
func (d Document) Field(name string) *yaml.Node {
	for at := 0; at+1 < len(d.Root.Content); at += 2 {
		if d.Root.Content[at].Value == name {
			return d.Root.Content[at+1]
		}
	}
	return nil
}

// Fields returns the fields of the document beside its type, numbers as
// json.Number.
func (d Document) Fields() (map[string]any, error) {
	encoded, err := d.JSON()
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	var fields map[string]any
	if err := decoder.Decode(&fields); err != nil {
		return nil, err
	}
	delete(fields, "type")
	return fields, nil
}

// JSON returns the document as JSON, its keys in the order they are written.
func (d Document) JSON() (json.RawMessage, error) {
	value, err := jsonValue(d.Root)
	if err != nil {
		return nil, err
	}
	return json.Marshal(value)
}

// Read reads the documents of files, given by path relative to the folder, in
// path order then as each file orders them. Files other than those Named
// reports are ignored. The error is an *Error listing every problem.
func Read(files map[string][]byte) ([]Document, error) {
	var found []Document
	var problems []string
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if !Named(name) {
			continue
		}
		roots, err := parse(files[name], MaxFileBytes)
		if err != nil {
			problems = append(problems, name+": "+err.Error())
			continue
		}
		for _, root := range roots {
			document := Document{File: name, Place: name, Root: root}
			if len(roots) > 1 {
				document.Place = fmt.Sprintf("%s:%d", name, root.Line)
			}
			if field := document.Field("type"); field != nil && field.Kind == yaml.ScalarNode {
				document.Type = field.Value
			}
			if !slices.Contains(Definitions, document.Type) && !slices.Contains(Configuration, document.Type) {
				problems = append(problems, fmt.Sprintf("%s: type must be one of %s, got %q", document.Place, strings.Join(slices.Concat(Definitions, Configuration), ", "), document.Type))
				continue
			}
			found = append(found, document)
		}
	}
	if len(problems) > 0 {
		return nil, &Error{Problems: problems}
	}
	return found, nil
}

// parse returns the objects of a file: one for JSON, one per document for
// YAML, whose empty documents are skipped.
func parse(data []byte, limit int) ([]*yaml.Node, error) {
	if len(data) > limit {
		return nil, fmt.Errorf("a file holds at most %d bytes", limit)
	}
	var roots []*yaml.Node
	if json.Valid(data) {
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.UseNumber()
		root, err := jsonNode(decoder, 0)
		if err != nil {
			return nil, err
		}
		roots = append(roots, root)
	} else {
		decoder := yaml.NewDecoder(bytes.NewReader(data))
		for {
			var document yaml.Node
			if err := decoder.Decode(&document); err == io.EOF {
				break
			} else if err != nil {
				return nil, err
			}
			if len(document.Content) != 1 || document.Content[0].Tag == "!!null" {
				continue
			}
			roots = append(roots, document.Content[0])
		}
	}
	if len(roots) == 0 {
		return nil, errors.New("the file holds no document")
	}
	for _, root := range roots {
		if root.Kind != yaml.MappingNode {
			return nil, at(root, errors.New("a document must be an object stating its type"))
		}
		if err := check(root, 0); err != nil {
			return nil, err
		}
	}
	return roots, nil
}

// check refuses the YAML features JSON cannot express, and repeated keys.
func check(node *yaml.Node, depth int) error {
	if depth > maxDepth {
		return fmt.Errorf("a document nests at most %d levels", maxDepth)
	}
	switch {
	case node.Kind == yaml.MappingNode && node.Tag == "!!map":
		seen := make(map[string]bool, len(node.Content)/2)
		for index := 0; index < len(node.Content); index += 2 {
			key := node.Content[index]
			if key.Kind != yaml.ScalarNode || key.Tag != "!!str" {
				return at(key, errors.New("keys must be text"))
			}
			if seen[key.Value] {
				return at(key, fmt.Errorf("duplicate key %q", key.Value))
			}
			seen[key.Value] = true
			if err := check(node.Content[index+1], depth+1); err != nil {
				return err
			}
		}
		return nil
	case node.Kind == yaml.SequenceNode && node.Tag == "!!seq":
		for _, child := range node.Content {
			if err := check(child, depth+1); err != nil {
				return err
			}
		}
		return nil
	case node.Kind == yaml.ScalarNode && slices.Contains([]string{"!!str", "!!timestamp", "!!bool", "!!int", "!!float", "!!null"}, node.Tag):
		return nil
	case node.Kind == yaml.AliasNode:
		return at(node, errors.New("aliases are not supported"))
	}
	return at(node, fmt.Errorf("unsupported value or tag %q", node.Tag))
}

// at names the line of a node, known in YAML only.
func at(node *yaml.Node, err error) error {
	if node.Line == 0 {
		return err
	}
	return fmt.Errorf("line %d: %w", node.Line, err)
}

// jsonNode reads a JSON value as the node YAML gives it. Numbers keep their
// text.
func jsonNode(decoder *json.Decoder, depth int) (*yaml.Node, error) {
	if depth > maxDepth {
		return nil, fmt.Errorf("a document nests at most %d levels", maxDepth)
	}
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	switch token := token.(type) {
	case string:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: token}, nil
	case json.Number:
		tag := "!!int"
		if strings.ContainsAny(token.String(), ".eE") {
			tag = "!!float"
		}
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: token.String()}, nil
	case bool:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: fmt.Sprint(token)}, nil
	case nil:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"}, nil
	}
	node := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	if token == json.Delim('[') {
		node = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	}
	for decoder.More() {
		child, err := jsonNode(decoder, depth+1)
		if err != nil {
			return nil, err
		}
		node.Content = append(node.Content, child)
	}
	_, err = decoder.Token()
	return node, err
}

// jsonValue converts a checked node to the value encoding/json writes.
func jsonValue(node *yaml.Node) (any, error) {
	switch node.Kind {
	case yaml.MappingNode:
		object := Object{values: make(map[string]any, len(node.Content)/2)}
		for index := 0; index < len(node.Content); index += 2 {
			value, err := jsonValue(node.Content[index+1])
			if err != nil {
				return nil, err
			}
			object.Set(node.Content[index].Value, value)
		}
		return object, nil
	case yaml.SequenceNode:
		list := make([]any, len(node.Content))
		for index, child := range node.Content {
			value, err := jsonValue(child)
			if err != nil {
				return nil, err
			}
			list[index] = value
		}
		return list, nil
	}
	if node.Tag == "!!str" || node.Tag == "!!timestamp" {
		return node.Value, nil
	}
	// A number JSON can write keeps its digits.
	if number := json.Number(node.Value); node.Tag != "!!bool" && node.Tag != "!!null" && json.Valid([]byte(number)) {
		return number, nil
	}
	var value any
	if err := node.Decode(&value); err != nil {
		return nil, at(node, err)
	}
	return value, nil
}

// ToJSON converts a file of one JSON or YAML document to JSON. limit bounds
// both the input and the converted document.
func ToJSON(data []byte, limit int) (json.RawMessage, error) {
	if len(data) > limit {
		return nil, fmt.Errorf("the document exceeds the %d-byte request limit", limit)
	}
	roots, err := parse(data, limit)
	if err != nil {
		return nil, err
	}
	if len(roots) != 1 {
		return nil, errors.New("the file must hold exactly one document")
	}
	value, err := jsonValue(roots[0])
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	if len(encoded) > limit {
		return nil, fmt.Errorf("the converted document exceeds the %d-byte request limit", limit)
	}
	return encoded, nil
}
