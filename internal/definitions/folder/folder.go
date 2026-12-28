// Package folder reads the definitions that the documents of a project folder
// declare, and writes definitions as such a folder.
package folder

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/documents"
)

// MaxFileBytes bounds one document of a definition, as JSON, and the text of a
// prompt file.
const MaxFileBytes = 1 << 20

// Object is one object of the definitions that documents declare.
type Object struct {
	// Value is the object as a draft stores it, or the part of it that partial
	// documents declare.
	Value json.RawMessage
	// Places names the documents that declare it, in merge order.
	Places []string
}

// Read returns the objects of the definitions that documents declare, by path:
// workflows/<id>, triggers/<id>, variables/<name>, experiments/<name>,
// prompts/<name>, elements/<type> and context. Configuration documents are
// left out. read returns the files that prompts written as {file: path} name;
// a nil reader leaves these prompts as written.
//
// The documents of a workflow or a trigger merge as documents.Merger does, but
// a step, a job and a prompt are declared by one document. Unless partial, one
// of them declares the workflow or definition object. Any other object is
// declared once, except the context, whose parts are concatenated. The error
// is a *documents.Error listing every problem.
func Read(declared []documents.Document, read documents.Reader, partial bool) (map[string]Object, error) {
	reading := reader{read: read, partial: partial, objects: map[string]Object{}, fragments: map[string][]fragment{}}
	for _, document := range declared {
		if !slices.Contains(documents.Definitions, document.Type) {
			continue
		}
		if err := reading.add(document); err != nil {
			reading.problems = append(reading.problems, document.Place+": "+err.Error())
		}
	}
	for _, at := range slices.Sorted(maps.Keys(reading.fragments)) {
		reading.assemble(at)
	}
	if len(reading.context.Places) > 0 {
		reading.objects["context"] = reading.context
	}
	if len(reading.problems) > 0 {
		return nil, &documents.Error{Problems: reading.problems}
	}
	return reading.objects, nil
}

type reader struct {
	read      documents.Reader
	partial   bool
	objects   map[string]Object
	context   Object
	fragments map[string][]fragment
	problems  []string
}

// fragment is what one document declares of a workflow or a trigger.
type fragment struct {
	place  string
	fields map[string]any
}

// allowedFields lists the fields each type accepts besides type and id.
var allowedFields = map[string][]string{
	"workflow":  {"workflow", "steps", "jobs", "prompts"},
	"trigger":   {"definition"},
	"variables": {"variables", "experiments"},
	"project":   {"prompts", "context", "elements"},
}

func (r *reader) add(document documents.Document) error {
	encoded, err := document.JSON()
	if err != nil {
		return err
	}
	if len(encoded) > MaxFileBytes {
		return fmt.Errorf("a definition document holds at most %d bytes", MaxFileBytes)
	}
	fields, err := document.Fields()
	if err != nil {
		return err
	}
	named := document.Type == "workflow" || document.Type == "trigger"
	id, _ := fields["id"].(string)
	if named {
		if id == "" {
			return fmt.Errorf("a %s states its id", document.Type)
		}
		delete(fields, "id")
	}
	for _, key := range slices.Sorted(maps.Keys(fields)) {
		if !slices.Contains(allowedFields[document.Type], key) {
			return fmt.Errorf("unknown field %q in a %s document", key, document.Type)
		}
		if err := checkField(key, fields[key]); err != nil {
			return err
		}
	}
	if prompts, found := fields["prompts"].(map[string]any); found {
		if err := r.readPromptFiles(document.File, prompts); err != nil {
			return err
		}
	}
	if named {
		at := document.Type + "s/" + id
		r.fragments[at] = append(r.fragments[at], fragment{place: document.Place, fields: fields})
		return nil
	}
	for _, key := range slices.Sorted(maps.Keys(fields)) {
		switch key {
		case "context":
			if err := r.addContext(fields[key], document.Place); err != nil {
				return err
			}
		case "elements":
			if err := r.addElements(encoded, document.Place); err != nil {
				return err
			}
		default:
			objects := fields[key].(map[string]any)
			for _, name := range slices.Sorted(maps.Keys(objects)) {
				value, err := encode(objects[name])
				if err != nil {
					return err
				}
				r.addObject(key+"/"+name, value, document.Place)
			}
		}
	}
	return nil
}

func checkField(key string, value any) error {
	switch key {
	case "context":
		return nil
	case "steps":
		if _, isList := value.([]any); !isList {
			return errors.New("steps must be a list")
		}
		return nil
	}
	declared, isObject := value.(map[string]any)
	if !isObject {
		return fmt.Errorf("%s must be an object", key)
	}
	if key == "workflow" {
		for _, nested := range []string{"steps", "jobs", "prompts"} {
			if _, found := declared[nested]; found {
				return errors.New("steps, jobs and prompts belong at the document root, not inside workflow")
			}
		}
	}
	return nil
}

func (r *reader) addObject(at string, value json.RawMessage, place string) {
	if first, seen := r.objects[at]; seen {
		r.problems = append(r.problems, fmt.Sprintf("%s: %s is also declared in %s", place, at, first.Places[0]))
		return
	}
	r.objects[at] = Object{Value: value, Places: []string{place}}
}

func (r *reader) addContext(value any, place string) error {
	parts := []any{}
	if r.context.Value != nil {
		if err := json.Unmarshal(r.context.Value, &parts); err != nil {
			return err
		}
	}
	if list, isList := value.([]any); isList {
		parts = append(parts, list...)
	} else {
		parts = append(parts, value)
	}
	encoded, err := encode(parts)
	if err != nil {
		return err
	}
	r.context = Object{Value: encoded, Places: append(r.context.Places, place)}
	return nil
}

// addElements reads the element declarations from the encoded document, whose
// counters, sections and entries keep their order.
func (r *reader) addElements(encoded json.RawMessage, place string) error {
	document, err := documents.ReadObject(encoded)
	if err != nil {
		return err
	}
	types, err := documents.ReadObject(document.Raw("elements"))
	if err != nil {
		return err
	}
	for _, typ := range types.Keys() {
		// A partial declaration is complete once merged.
		if !r.partial {
			if _, err := ReadElement(typ, types.Raw(typ)); err != nil {
				return err
			}
		}
		r.addObject("elements/"+typ, types.Raw(typ), place)
	}
	return nil
}

// readPromptFiles checks that each named prompt is text or {file: path}, and
// replaces the latter with the text of the file, at path relative to the
// directory of the file declaring it. A partial document may remove a prompt
// with null.
func (r *reader) readPromptFiles(declaring string, prompts map[string]any) error {
	for _, prompt := range slices.Sorted(maps.Keys(prompts)) {
		if _, isText := prompts[prompt].(string); isText || prompts[prompt] == nil && r.partial {
			continue
		}
		reference, _ := prompts[prompt].(map[string]any)
		file, isText := reference["file"].(string)
		if len(reference) != 1 || !isText {
			return fmt.Errorf("prompt %q must be text or {file: path}", prompt)
		}
		if r.read == nil {
			continue
		}
		text, err := readPromptFile(declaring, file, r.read)
		if err != nil {
			return fmt.Errorf("prompt %q: %w", prompt, err)
		}
		prompts[prompt] = text
	}
	return nil
}

func readPromptFile(declaring, file string, read documents.Reader) (string, error) {
	target := path.Join(path.Dir(declaring), file)
	switch {
	case file == "" || path.IsAbs(file) || !fs.ValidPath(target):
		return "", fmt.Errorf("file %q is not a path inside the folder", file)
	case !documents.Plain(target):
		return "", fmt.Errorf("file %q is a dot-file, a file of documents or an asset", target)
	}
	data, err := read(target)
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("file %q does not exist", target)
	}
	if err != nil {
		return "", fmt.Errorf("file %q: %w", target, err)
	}
	if len(data) > MaxFileBytes || !utf8.Valid(data) {
		return "", fmt.Errorf("file %q is not UTF-8 text of at most %d bytes", target, MaxFileBytes)
	}
	return string(data), nil
}

// assemble merges the documents of one workflow or trigger, in order.
func (r *reader) assemble(at string) {
	collection, id, _ := strings.Cut(at, "/")
	kind := strings.TrimSuffix(collection, "s")
	found := len(r.problems)
	merged := map[string]any{}
	var settings documents.Merger
	named := map[string]string{}
	var places []string
	for _, part := range r.fragments[at] {
		places = append(places, part.place)
		for _, key := range slices.Sorted(maps.Keys(part.fields)) {
			if key == "jobs" || key == "prompts" {
				r.addNamed(merged, named, key, part)
				continue
			}
			if key == "steps" {
				for _, step := range part.fields[key].([]any) {
					declared, _ := step.(map[string]any)
					if name, _ := declared["name"].(string); name != "" {
						r.declareOnce(named, "step", name, part.place)
					}
				}
			}
			if err := settings.Merge(merged, key, part.fields[key], part.place); err != nil {
				r.problems = append(r.problems, err.Error())
			}
		}
	}
	body, declared := merged["workflow"].(map[string]any)
	required := "workflow"
	if kind == "trigger" {
		body, declared = merged["definition"].(map[string]any)
		required = "definition"
	}
	if !declared && !r.partial {
		r.problems = append(r.problems, fmt.Sprintf("%s %q: no document declares its %s object (%s)", kind, id, required, strings.Join(places, ", ")))
	}
	if body == nil {
		body = map[string]any{}
	}
	for _, key := range []string{"steps", "jobs", "prompts"} {
		if value, found := merged[key]; found {
			body[key] = value
		}
	}
	if len(r.problems) > found {
		return
	}
	encoded, err := encode(body)
	if err != nil {
		r.problems = append(r.problems, fmt.Sprintf("%s %q: %v", kind, id, err))
		return
	}
	r.objects[at] = Object{Value: encoded, Places: places}
}

// addNamed adds the jobs or prompts of a document, each declared once.
func (r *reader) addNamed(merged map[string]any, named map[string]string, key string, part fragment) {
	entries, _ := merged[key].(map[string]any)
	if entries == nil {
		entries = map[string]any{}
		merged[key] = entries
	}
	declared := part.fields[key].(map[string]any)
	for _, name := range slices.Sorted(maps.Keys(declared)) {
		if r.declareOnce(named, strings.TrimSuffix(key, "s"), name, part.place) {
			entries[name] = declared[name]
		}
	}
}

// declareOnce records the document declaring a named step, job or prompt, and
// reports a second declaration.
func (r *reader) declareOnce(named map[string]string, label, name, place string) bool {
	key := label + "\x00" + name
	previous, found := named[key]
	switch {
	case !found:
		named[key] = place
		return true
	case previous == place:
		r.problems = append(r.problems, fmt.Sprintf("%s: %s %q is declared twice", place, label, name))
	default:
		r.problems = append(r.problems, fmt.Sprintf("%s: %s %q is also declared in %s", place, label, name, previous))
	}
	return false
}

// encode writes JSON without escaping <, > and &, keeping commands readable.
func encode(value any) (json.RawMessage, error) {
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(encoded.Bytes(), []byte("\n")), nil
}
