package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/definitions/folder"
	"code.kilantis.com/ordos/internal/documents"
	"code.kilantis.com/ordos/internal/objects"
)

// DocumentsChange tells how the documents of a folder change definitions. By
// default, a declared object takes exactly the declared state.
type DocumentsChange struct {
	// Patch changes only the fields the documents declare.
	Patch bool
	// Delete deletes the declared objects.
	Delete bool
	// Selection chooses the undeclared objects to delete and the objects to
	// leave unchanged.
	documents.Selection
}

// Over limits unprefixed pruning to the types present, including documents
// with empty collections. Each project document covers all project objects.
func (how DocumentsChange) Over(docs []documents.Document, assets int) DocumentsChange {
	if !how.Prune || how.Prefix != "" {
		return how
	}
	held := map[string]bool{}
	for _, doc := range docs {
		held[doc.Type] = true
	}
	how.Ignore = slices.Clone(how.Ignore)
	if !held["workflow"] {
		how.Ignore = append(how.Ignore, "workflows")
	}
	if !held["trigger"] {
		how.Ignore = append(how.Ignore, "triggers")
	}
	if !held["variables"] {
		how.Ignore = append(how.Ignore, "variables", "experiments")
	}
	if !held["project"] {
		how.Ignore = append(how.Ignore, "context", "prompts", "elements")
	}
	if assets == 0 {
		how.Ignore = append(how.Ignore, "resources")
	}
	return how
}

// The changes reported for an object of the definitions.
const (
	ObjectCreated   = "created"
	ObjectUpdated   = "updated"
	ObjectUnchanged = "unchanged"
	ObjectRemoved   = "removed"
)

// DefinitionChange is what documents do to one object of the definitions.
type DefinitionChange struct {
	Path   string `json:"path" doc:"workflows/<id>, triggers/<id>, variables/<name>, experiments/<name>, prompts/<name>, elements/<type>, context, or resources/<key> for a file of the assets directory."`
	Change string `json:"change" enum:"created,updated,unchanged,removed"`
}

// resource is the key of the file a change of the resources concerns.
func (c DefinitionChange) resource() string { return strings.TrimPrefix(c.Path, "resources/") }

// Changed reports whether changes hold more than unchanged objects.
func Changed(changes []DefinitionChange) bool {
	return slices.ContainsFunc(changes, func(one DefinitionChange) bool { return one.Change != ObjectUnchanged })
}

// ChangeDefinitions applies declared objects, by path, to definitions, and
// reports what happens to each object the change concerns. A declaration the
// definitions cannot hold is a Failure listing each problem with its documents.
func ChangeDefinitions(current Definitions, declared map[string]folder.Object, how DocumentsChange) (Definitions, []DefinitionChange, error) {
	before, err := definitionObjects(current)
	if err != nil {
		return Definitions{}, nil, err
	}
	next := Definitions{
		Workflows: map[string]WorkflowSpec{}, Triggers: map[string]definitions.EndpointDeclaration{},
		Variables: map[string]definitions.Variable{}, Experiments: map[string]definitions.Experiment{},
		Prompts: map[string]string{}, Elements: map[string]definitions.ElementDeclaration{}, Context: current.Context,
	}
	maps.Copy(next.Workflows, current.Workflows)
	maps.Copy(next.Triggers, current.Triggers)
	maps.Copy(next.Variables, current.Variables)
	maps.Copy(next.Experiments, current.Experiments)
	maps.Copy(next.Prompts, current.Prompts)
	maps.Copy(next.Elements, current.Elements)
	var concerned []string
	var violations []FieldViolation
	for _, at := range slices.Sorted(maps.Keys(declared)) {
		if how.Ignores(at) {
			continue
		}
		concerned = append(concerned, at)
		if how.Delete {
			next.remove(at)
			continue
		}
		if err := next.declare(at, before[at], declared[at].Value, how.Patch); err != nil {
			violations = append(violations, FieldViolation{Code: InvalidArgument, Description: fmt.Sprintf("%s (%s): %v", at, strings.Join(declared[at].Places, ", "), err)})
		}
	}
	if len(violations) > 0 {
		return Definitions{}, nil, Refuse(InvalidArgument, "the documents hold invalid definitions", WithFieldViolations(violations...))
	}
	for _, at := range slices.Sorted(maps.Keys(before)) {
		if _, kept := declared[at]; !kept && how.Prunes(at) {
			next.remove(at)
			concerned = append(concerned, at)
		}
	}
	after, err := definitionObjects(next)
	if err != nil {
		return Definitions{}, nil, err
	}
	changes := []DefinitionChange{}
	for _, at := range concerned {
		if change := changeOf(before[at], after[at]); change != "" {
			changes = append(changes, DefinitionChange{Path: at, Change: change})
		}
	}
	return next, changes, nil
}

// changeOf compares two states of an object, nil when absent. It is empty when
// both are.
func changeOf(before, after json.RawMessage) string {
	switch {
	case before == nil && after == nil:
		return ""
	case before == nil:
		return ObjectCreated
	case after == nil:
		return ObjectRemoved
	case string(before) == string(after):
		return ObjectUnchanged
	}
	return ObjectUpdated
}

// definitionObjects returns the objects of definitions by path, each as a
// document writes it.
func definitionObjects(d Definitions) (map[string]json.RawMessage, error) {
	objects := map[string]json.RawMessage{}
	add := func(at string, value any) error {
		encoded, err := json.Marshal(value)
		if err != nil {
			return fmt.Errorf("encode %s: %w", at, err)
		}
		objects[at] = encoded
		return nil
	}
	var errs []error
	for id, workflow := range d.Workflows {
		errs = append(errs, add("workflows/"+id, workflow))
	}
	for id, trigger := range d.Triggers {
		errs = append(errs, add("triggers/"+id, trigger))
	}
	for name, variable := range d.Variables {
		errs = append(errs, add("variables/"+name, variable))
	}
	for name, experiment := range d.Experiments {
		errs = append(errs, add("experiments/"+name, experiment))
	}
	for name, prompt := range d.Prompts {
		errs = append(errs, add("prompts/"+name, prompt))
	}
	for typ, declaration := range d.Elements {
		element, err := folder.Element(declaration)
		objects["elements/"+typ] = element
		errs = append(errs, err)
	}
	if len(d.Context) > 0 {
		errs = append(errs, add("context", d.Context))
	}
	return objects, errors.Join(errs...)
}

// declare gives the object at path its declared value or, with patch, changes
// the declared fields of its current value.
func (d *Definitions) declare(at string, current, value json.RawMessage, patch bool) error {
	if patch {
		if string(value) == "null" {
			return errors.New("null removes a field, not an object")
		}
		var err error
		if value, err = documents.Patch(current, value); err != nil {
			return err
		}
	}
	collection, name, _ := strings.Cut(at, "/")
	switch collection {
	case "workflows":
		return declareIn(d.Workflows, name, value)
	case "triggers":
		return declareIn(d.Triggers, name, value)
	case "variables":
		return declareIn(d.Variables, name, value)
	case "experiments":
		var weights map[string]*int
		if err := json.Unmarshal(value, &weights); err != nil || weights == nil || slices.Contains(slices.Collect(maps.Values(weights)), nil) {
			return errors.New("an experiment gives a whole number to each arm, such as {a: 80, b: 20}")
		}
		return declareIn(d.Experiments, name, value)
	case "prompts":
		return declareIn(d.Prompts, name, value)
	case "elements":
		declaration, err := folder.ReadElement(name, value)
		d.Elements[name] = declaration
		return err
	case "context":
		d.Context = definitions.Prompt{}
		return json.Unmarshal(value, &d.Context)
	}
	return fmt.Errorf("%q names no object of the definitions", at)
}

func declareIn[T any](collection map[string]T, name string, value json.RawMessage) error {
	var declared T
	if err := decodeStrict(value, &declared); err != nil {
		return err
	}
	collection[name] = declared
	return nil
}

func (d *Definitions) remove(at string) {
	collection, name, _ := strings.Cut(at, "/")
	switch collection {
	case "workflows":
		delete(d.Workflows, name)
	case "triggers":
		delete(d.Triggers, name)
	case "variables":
		delete(d.Variables, name)
	case "experiments":
		delete(d.Experiments, name)
	case "prompts":
		delete(d.Prompts, name)
	case "elements":
		delete(d.Elements, name)
	case "context":
		d.Context = nil
	}
}

// Resource identifies the content of a file published with the definitions.
type Resource struct {
	ETag       string
	Executable bool
	link       bool
}

// ResourceOf returns the resource a stored file holds.
func ResourceOf(object objects.Object) Resource {
	return Resource{ETag: object.ETag, Executable: object.Mode&0o111 != 0, link: object.Kind == objects.Symlink}
}

// ChangeResources reports what the files of a folder, by key, do to the
// resources of definitions.
func ChangeResources(current, declared map[string]Resource, how DocumentsChange) []DefinitionChange {
	changes := []DefinitionChange{}
	for _, key := range slices.Sorted(maps.Keys(declared)) {
		at := "resources/" + key
		stored, exists := current[key]
		change := ObjectUpdated
		switch {
		case how.Ignores(at) || how.Delete && !exists:
			continue
		case how.Delete:
			change = ObjectRemoved
		case !exists:
			change = ObjectCreated
		case stored == declared[key]:
			change = ObjectUnchanged
		}
		changes = append(changes, DefinitionChange{Path: at, Change: change})
	}
	for _, key := range slices.Sorted(maps.Keys(current)) {
		if _, kept := declared[key]; !kept && how.Prunes("resources/"+key) {
			changes = append(changes, DefinitionChange{Path: "resources/" + key, Change: ObjectRemoved})
		}
	}
	return changes
}

// documentsFailure reports the problems of documents as field violations.
func documentsFailure(err error) error {
	var invalid *documents.Error
	if !errors.As(err, &invalid) {
		return err
	}
	violations := make([]FieldViolation, len(invalid.Problems))
	for at, problem := range invalid.Problems {
		violations[at] = FieldViolation{Code: InvalidArgument, Description: problem}
	}
	return Refuse(InvalidArgument, "the documents are invalid", WithFieldViolations(violations...))
}
