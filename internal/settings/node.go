package settings

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// entry associates a YAML field with its diagnostic path and value.
type entry struct {
	name  string
	where string
	value *yaml.Node
}

// readDocument reads one YAML mapping. Empty documents are valid here; required
// fields report their own absence. Invalid document structure stops field
// validation to avoid a cascade of misleading missing-field errors.
// Additional documents are rejected so content after --- cannot be ignored.
func (r *configReader) readDocument(text []byte, file, want string) (*yaml.Node, bool) {
	documents := yaml.NewDecoder(bytes.NewReader(text))
	var document yaml.Node
	switch err := documents.Decode(&document); {
	case errors.Is(err, io.EOF):
		// Comments and blank lines are an empty configuration, not invalid YAML.
		return nil, true
	case err != nil:
		r.syntaxError(file, err)
		return nil, false
	}
	var second yaml.Node
	switch err := documents.Decode(&second); {
	case errors.Is(err, io.EOF):
	case err != nil:
		r.syntaxError(file, err)
		return nil, false
	default:
		r.whole(file+" to contain one document", fmt.Sprintf("a second document at line %d", second.Line))
		return nil, false
	}
	if document.Kind == 0 || len(document.Content) == 0 {
		return nil, true
	}
	node := document.Content[0]
	if node.Kind == yaml.ScalarNode && node.Tag == nullTag {
		return nil, true
	}
	if node.Kind != yaml.MappingNode {
		r.whole(file+" to contain a mapping of "+want, kindOf(node))
		return nil, false
	}
	return node, true
}

// syntaxError reports the location of a YAML error. An unquoted secret that
// starts with * reads as an anchor, whose name the error would repeat.
func (r *configReader) syntaxError(file string, err error) {
	detail := err.Error()
	if r.file == secretsFile && strings.Contains(detail, "unknown anchor") {
		detail = "an unknown anchor: quote a value that starts with *"
	}
	r.whole(file+" to contain valid YAML", detail)
}

// These YAML tags distinguish absent values from encoded binary secrets.
const (
	nullTag   = "!!null"
	binaryTag = "!!binary"
)

// blank treats missing fields and YAML nulls alike.
func blank(node *yaml.Node) bool {
	return node == nil || node.Kind == yaml.ScalarNode && node.Tag == nullTag
}

// kindOf describes a node's shape without disclosing its value, including secrets.
func kindOf(node *yaml.Node) string {
	switch {
	case node == nil:
		return "nothing"
	case node.Kind == yaml.MappingNode:
		return "a mapping"
	case node.Kind == yaml.SequenceNode:
		return "a list"
	case node.Kind == yaml.ScalarNode && node.Tag == nullTag:
		return "nothing"
	case node.Kind == yaml.ScalarNode:
		return "a scalar"
	}
	return "nothing"
}

// readEntries returns mapping fields in declaration order. Duplicate fields are
// errors because choosing one value would silently discard the other.
func (r *configReader) readEntries(node *yaml.Node, where, want string) []entry {
	if blank(node) {
		return nil
	}
	if node.Kind != yaml.MappingNode {
		r.refuse(where, want, kindOf(node))
		return nil
	}
	entries := make([]entry, 0, len(node.Content)/2)
	firstLines := map[string]int{}
	for i := 0; i+1 < len(node.Content); i += 2 {
		name := node.Content[i].Value
		field := entry{name: name, where: at(where, name), value: node.Content[i+1]}
		if first, duplicate := firstLines[name]; duplicate {
			r.refuse(field.where, "a unique field", fmt.Sprintf("duplicate field on lines %d and %d", first, node.Content[i].Line))
			continue
		}
		firstLines[name] = node.Content[i].Line
		entries = append(entries, field)
	}
	return entries
}

// readFields rejects unknown fields instead of silently ignoring typos. Errors
// list the accepted names so operators can correct them.
func (r *configReader) readFields(node *yaml.Node, where, want string, known ...string) map[string]*yaml.Node {
	fields := map[string]*yaml.Node{}
	for _, field := range r.readEntries(node, where, want) {
		if !slices.Contains(known, field.name) {
			r.refuse(field.where, oneOf(known), quote(field.name))
			continue
		}
		fields[field.name] = field.value
	}
	return fields
}

// readOneName requires exactly one supported backend and returns its section.
// Missing, unknown, or multiple selections produce a single selection error.
func (r *configReader) readOneName(node *yaml.Node, where string, known ...string) (string, *yaml.Node) {
	if blank(node) {
		r.refuse(where, oneOf(known), "nothing")
		return "", nil
	}
	if node.Kind != yaml.MappingNode {
		r.refuse(where, oneOf(known), kindOf(node))
		return "", nil
	}
	var written []string
	for i := 0; i+1 < len(node.Content); i += 2 {
		written = append(written, node.Content[i].Value)
	}
	if len(written) == 1 && slices.Contains(known, written[0]) {
		return written[0], node.Content[1]
	}
	r.refuse(where, oneOf(known), namesGot(written))
	return "", nil
}

// namesGot includes all selected names when reporting an invalid backend choice.
func namesGot(written []string) string {
	if len(written) == 0 {
		return "nothing"
	}
	quoted := make([]string, 0, len(written))
	for _, name := range written {
		quoted = append(quoted, quote(name))
	}
	return strings.Join(quoted, " and ")
}

// readText reads a scalar, returning an empty string for absent or null fields.
// The field-specific reader decides whether an empty value is valid.
func (r *configReader) readText(node *yaml.Node, where, want string) string {
	if blank(node) {
		return ""
	}
	if node.Kind != yaml.ScalarNode {
		r.refuse(where, want, kindOf(node))
		return ""
	}
	return node.Value
}

// readOptions reads a mapping of scalars whose names this package does not know.
func (r *configReader) readOptions(node *yaml.Node, where string) map[string]string {
	var options map[string]string
	for _, option := range r.readEntries(node, where, "a mapping of engine options") {
		if options == nil {
			options = map[string]string{}
		}
		options[option.name] = r.readValue(option.value, option.where, false)
	}
	return options
}

// readNumber parses an integer, returning zero for absent or null fields.
func (r *configReader) readNumber(node *yaml.Node, where, want string) int {
	if blank(node) {
		return 0
	}
	if node.Kind != yaml.ScalarNode {
		r.refuse(where, want, kindOf(node))
		return 0
	}
	value, err := strconv.Atoi(node.Value)
	if err != nil {
		// The invalid value and expected type are sufficient; omit parser details.
		r.refuse(where, want, quote(node.Value))
		return 0
	}
	return value
}

// readFlag parses a boolean, defaulting absent or null fields to false.
func (r *configReader) readFlag(node *yaml.Node, where string) bool {
	if blank(node) {
		return false
	}
	if node.Kind != yaml.ScalarNode {
		r.refuse(where, "true or false", kindOf(node))
		return false
	}
	value, err := strconv.ParseBool(node.Value)
	if err != nil {
		r.refuse(where, "true or false", quote(node.Value))
		return false
	}
	return value
}

// readDuration parses a nonnegative duration. Missing values return zero; the
// field-specific reader determines whether that means a default or no limit.
func (r *configReader) readDuration(node *yaml.Node, where string) time.Duration {
	if blank(node) {
		return 0
	}
	if node.Kind != yaml.ScalarNode {
		r.refuse(where, "a duration such as 20m or 4h", kindOf(node))
		return 0
	}
	length, err := time.ParseDuration(node.Value)
	if err != nil {
		// Units are required, as in 30s; time.ParseDuration also accepts bare 0.
		r.refuse(where, "a duration such as 20m or 4h", quote(node.Value))
		return 0
	}
	if length < 0 {
		r.refuse(where, "a nonnegative duration", quote(node.Value))
		return 0
	}
	return length
}
