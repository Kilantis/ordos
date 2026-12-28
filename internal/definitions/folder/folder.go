package folder

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/definitions"
)

// AssetsDirectory is the top-level directory of a definitions folder that holds
// assets rather than definitions.
const AssetsDirectory = "assets"

// VariablesKind is the type of the fragments that declare the variables of
// the definitions, common to all their workflows. They state no id.
const VariablesKind = "variables"

// ProjectKind is the type of the fragments that declare the prompts and the
// context of the project. They state no id. A fragment of type PromptsKind
// is read as one of them.
const (
	ProjectKind = "project"
	PromptsKind = "prompts"
)

// Reader returns the content of a folder file by its folder-relative,
// slash-separated path, or an error matching fs.ErrNotExist.
type Reader func(name string) ([]byte, error)

// MapReader reads the files of a folder held in memory.
func MapReader(files map[string][]byte) Reader {
	return func(name string) ([]byte, error) {
		data, found := files[name]
		if !found {
			return nil, fs.ErrNotExist
		}
		return data, nil
	}
}

// Definition is one workflow or trigger assembled from its fragments.
type Definition struct {
	Document
	// Files lists the folder-relative paths of its fragments, in merge order.
	Files []string
}

// Error reports the problems found in a definitions folder. Each problem names
// the files involved.
type Error struct {
	Problems []string
}

func (e *Error) Error() string { return strings.Join(e.Problems, "; ") }

// Fragment reports whether a folder-relative, slash-separated path is a
// definition fragment: a .yaml, .yml or .json file outside the top-level
// assets directory, dot-files and dot-directories.
func Fragment(name string) bool {
	if ignored(name) || strings.HasPrefix(name, AssetsDirectory+"/") {
		return false
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".yaml", ".yml", ".json":
		return true
	}
	return false
}

// ignored reports a path inside a dot-directory or naming a dot-file.
func ignored(name string) bool {
	for part := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(part, ".") {
			return true
		}
	}
	return false
}

// Assets maps the files below the top-level assets directory to asset keys,
// their paths below that directory. Dot-files and dot-directories are skipped.
func Assets[T any](files map[string]T) map[string]T {
	assets := map[string]T{}
	for name, data := range files {
		key, found := strings.CutPrefix(name, AssetsDirectory+"/")
		if found && !ignored(name) {
			assets[key] = data
		}
	}
	return assets
}

// Unwrap returns the files of the definitions folder an archive holds, keyed by
// their paths in that folder. The folder is the archive root, unless every
// file outside dot-directories lies in a single top-level directory other
// than assets: archiving a folder commonly stores it under its own name.
func Unwrap[T any](files map[string]T) map[string]T {
	top := ""
	for name := range files {
		if ignored(name) {
			continue
		}
		first, _, nested := strings.Cut(name, "/")
		if !nested || (top != "" && first != top) {
			return files
		}
		top = first
	}
	if top == "" || top == AssetsDirectory {
		return files
	}
	unwrapped := make(map[string]T, len(files))
	for name, data := range files {
		if rest, found := strings.CutPrefix(name, top+"/"); found {
			unwrapped[rest] = data
		}
	}
	return unwrapped
}

// Assemble reads the fragments of a definitions folder, given as folder-relative
// slash-separated paths and their contents, and returns its definitions
// ordered by type and ID. Files other than fragments are ignored; read
// returns the files that prompts written as {file: path} name.
//
// Every fragment states type and id; the fragments sharing both form one
// definition and are merged in path order. Objects merge recursively, lists
// are concatenated, and a value other than an object or a list may be
// declared by one fragment only. A step name, job name or prompt name may be
// declared once per workflow. The returned error is an *Error listing every
// problem found.
func Assemble(files map[string][]byte, read Reader) ([]Definition, error) {
	var problems []string
	groups := map[[2]string][]fragment{}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if !Fragment(name) {
			continue
		}
		parsed, err := readFragment(name, files[name], read)
		if err != nil {
			problems = append(problems, name+": "+err.Error())
			continue
		}
		if parsed.kind == VariablesKind || parsed.kind == ProjectKind {
			continue
		}
		identity := [2]string{parsed.kind, parsed.id}
		groups[identity] = append(groups[identity], parsed)
	}
	if len(problems) > 0 {
		return nil, &Error{Problems: problems}
	}
	definitions := make([]Definition, 0, len(groups))
	for _, identity := range slices.SortedFunc(maps.Keys(groups), func(a, b [2]string) int {
		return strings.Compare(a[0]+"\x00"+a[1], b[0]+"\x00"+b[1])
	}) {
		definition, issues := assemble(identity[0], identity[1], groups[identity])
		problems = append(problems, issues...)
		if len(issues) == 0 {
			definitions = append(definitions, definition)
		}
	}
	if len(problems) > 0 {
		return nil, &Error{Problems: problems}
	}
	return definitions, nil
}

// fragment is one parsed file: its identity and its other root fields.
type fragment struct {
	file     string
	kind, id string
	fields   map[string]any
	// variables are what a variables fragment declares.
	variables VariableSet
}

// allowedFields lists the root fields each type accepts besides type and id.
var allowedFields = map[string][]string{
	"workflow": {"workflow", "steps", "jobs", "prompts"},
	"trigger":  {"definition"},
}

// readFragment parses one fragment. With read, its prompts written as
// {file: path} become the text of that file; without, they are left as
// written.
func readFragment(name string, data []byte, read Reader) (fragment, error) {
	body, err := ToJSON(data, MaxFileBytes)
	if err != nil {
		return fragment{}, err
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var root map[string]any
	if err := decoder.Decode(&root); err != nil || root == nil {
		return fragment{}, errors.New("a definition file must be an object stating type and id")
	}
	kind, _ := root["type"].(string)
	id, _ := root["id"].(string)
	if kind == VariablesKind {
		return readVariables(name, root)
	}
	if kind == ProjectKind || kind == PromptsKind {
		return readProjectFragment(name, root, body, read)
	}
	if kind == "" || id == "" {
		return fragment{}, errors.New("a definition file must state type and id")
	}
	if _, err := Collection(kind); err != nil {
		return fragment{}, err
	}
	delete(root, "type")
	delete(root, "id")
	for _, key := range slices.Sorted(maps.Keys(root)) {
		if !slices.Contains(allowedFields[kind], key) {
			return fragment{}, fmt.Errorf("unknown field %q in a %s definition", key, kind)
		}
		value := root[key]
		switch key {
		case "steps":
			if _, isList := value.([]any); !isList {
				return fragment{}, errors.New("steps must be a list")
			}
		default:
			declared, isObject := value.(map[string]any)
			if !isObject {
				return fragment{}, fmt.Errorf("%s must be an object", key)
			}
			if key == "workflow" {
				for _, nested := range []string{"steps", "jobs", "prompts"} {
					if _, found := declared[nested]; found {
						return fragment{}, errors.New("steps, jobs and prompts belong at the document root, not inside workflow")
					}
				}
			}
			if key == "prompts" {
				if err := readPromptFiles(name, declared, read); err != nil {
					return fragment{}, err
				}
			}
		}
	}
	return fragment{file: name, kind: kind, id: id, fields: root}, nil
}

// readProjectFragment checks a project fragment: without id, with a
// prompts object, a context, element declarations, or several of these.
// body is the fragment as JSON, whose element declarations keep their order.
func readProjectFragment(name string, root map[string]any, body json.RawMessage, read Reader) (fragment, error) {
	delete(root, "type")
	for _, key := range slices.Sorted(maps.Keys(root)) {
		if key != "prompts" && key != "context" && key != "elements" {
			return fragment{}, fmt.Errorf("unknown field %q in a project file", key)
		}
	}
	if _, found := root["elements"]; found {
		var raw struct {
			Elements json.RawMessage `json:"elements"`
		}
		if err := json.Unmarshal(body, &raw); err != nil {
			return fragment{}, err
		}
		declared, err := readElements(raw.Elements)
		if err != nil {
			return fragment{}, err
		}
		root["elements"] = declared
	}
	if declared, found := root["prompts"]; found {
		prompts, isObject := declared.(map[string]any)
		if !isObject {
			return fragment{}, errors.New("prompts must be an object")
		}
		if err := readPromptFiles(name, prompts, read); err != nil {
			return fragment{}, err
		}
	}
	return fragment{file: name, kind: ProjectKind, fields: root}, nil
}

// readPromptFiles checks that each named prompt is text or {file: path}, and
// with read replaces the latter with the text of the file, at path relative
// to the directory of the fragment declaring it.
func readPromptFiles(fragment string, prompts map[string]any, read Reader) error {
	for _, prompt := range slices.Sorted(maps.Keys(prompts)) {
		if _, isText := prompts[prompt].(string); isText {
			continue
		}
		reference, _ := prompts[prompt].(map[string]any)
		file, isText := reference["file"].(string)
		if len(reference) != 1 || !isText {
			return fmt.Errorf("prompt %q must be text or {file: path}", prompt)
		}
		if read == nil {
			continue
		}
		text, err := readPromptFile(fragment, file, read)
		if err != nil {
			return fmt.Errorf("prompt %q: %w", prompt, err)
		}
		prompts[prompt] = text
	}
	return nil
}

func readPromptFile(fragment, file string, read Reader) (string, error) {
	target := path.Join(path.Dir(fragment), file)
	switch {
	case file == "" || path.IsAbs(file) || !fs.ValidPath(target):
		return "", fmt.Errorf("file %q is not a path inside the folder", file)
	case ignored(target) || Fragment(target) || strings.HasPrefix(target, AssetsDirectory+"/"):
		return "", fmt.Errorf("file %q is a dot-file, a definition file or an asset", target)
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

// ReadPromptFiles replaces the prompts of a definition file read from name
// written as {file: path} with the text of the files read returns.
func (d *Document) ReadPromptFiles(name string, read Reader) error {
	if len(d.Prompts) == 0 {
		return nil
	}
	var prompts map[string]any
	if err := json.Unmarshal(d.Prompts, &prompts); err != nil || prompts == nil {
		return errors.New("prompts must be an object")
	}
	if err := readPromptFiles(name, prompts, read); err != nil {
		return err
	}
	encoded, err := encode(prompts)
	d.Prompts = encoded
	return err
}

// Project holds the prompts, the context and the element declarations of
// the project a definitions folder declares. Context is nil when no fragment
// declares one.
type Project struct {
	Prompts  map[string]string
	Context  json.RawMessage
	Elements map[string]definitions.ElementDeclaration
}

// ReadProject reads the project fragments of a definitions folder, merged in path
// order: a prompt name and an element type are declared once, and the
// contexts they declare are concatenated. A nil reader reads referenced files
// from files. The returned error is an *Error listing every problem found.
func ReadProject(files map[string][]byte, read Reader) (Project, error) {
	if read == nil {
		read = MapReader(files)
	}
	var problems []string
	project := Project{Prompts: map[string]string{}}
	var context []any
	declared := false
	origins := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if !Fragment(name) {
			continue
		}
		parsed, err := readFragment(name, files[name], read)
		if err != nil {
			problems = append(problems, name+": "+err.Error())
			continue
		}
		if parsed.kind != ProjectKind {
			continue
		}
		prompts, _ := parsed.fields["prompts"].(map[string]any)
		for _, prompt := range slices.Sorted(maps.Keys(prompts)) {
			if first, seen := origins["prompts/"+prompt]; seen {
				problems = append(problems, fmt.Sprintf("prompt %q is declared in %s and %s", prompt, first, name))
				continue
			}
			origins["prompts/"+prompt] = name
			project.Prompts[prompt] = prompts[prompt].(string)
		}
		types, _ := parsed.fields["elements"].(map[string]definitions.ElementDeclaration)
		for _, typ := range slices.Sorted(maps.Keys(types)) {
			if first, seen := origins["elements/"+typ]; seen {
				problems = append(problems, fmt.Sprintf("element type %q is declared in %s and %s", typ, first, name))
				continue
			}
			origins["elements/"+typ] = name
			if project.Elements == nil {
				project.Elements = map[string]definitions.ElementDeclaration{}
			}
			project.Elements[typ] = types[typ]
		}
		if value, found := parsed.fields["context"]; found {
			declared = true
			if list, isList := value.([]any); isList {
				context = append(context, list...)
			} else {
				context = append(context, value)
			}
		}
	}
	if len(problems) > 0 {
		return Project{}, &Error{Problems: problems}
	}
	if declared {
		if context == nil {
			context = []any{}
		}
		encoded, err := encode(context)
		if err != nil {
			return Project{}, err
		}
		project.Context = encoded
	}
	return project, nil
}

// readVariables checks a variables fragment: type variables, then a variables
// object, an experiments object or both, without id.
func readVariables(name string, root map[string]any) (fragment, error) {
	delete(root, "type")
	if len(root) == 0 {
		return fragment{}, errors.New("a variables file declares variables or experiments")
	}
	set := newVariableSet()
	for _, key := range slices.Sorted(maps.Keys(root)) {
		if key != "variables" && key != "experiments" {
			return fragment{}, fmt.Errorf("unknown field %q in a variables file", key)
		}
		declared, isObject := root[key].(map[string]any)
		if !isObject {
			return fragment{}, fmt.Errorf("the field %s of a variables file is an object", key)
		}
		for _, one := range slices.Sorted(maps.Keys(declared)) {
			encoded, err := json.Marshal(declared[one])
			if err != nil {
				return fragment{}, err
			}
			if key == "variables" {
				var variable definitions.Variable
				if err := json.Unmarshal(encoded, &variable); err != nil {
					return fragment{}, fmt.Errorf("variable %q: %w", one, err)
				}
				set.Variables[one] = variable
				continue
			}
			var weights map[string]*int
			if err := json.Unmarshal(encoded, &weights); err != nil || weights == nil {
				return fragment{}, fmt.Errorf("experiment %q must give a whole number to each arm, such as {a: 80, b: 20}", one)
			}
			experiment := make(definitions.Experiment, len(weights))
			for arm, weight := range weights {
				if weight == nil {
					return fragment{}, fmt.Errorf("experiment %q needs a weight for arm %q", one, arm)
				}
				experiment[arm] = *weight
			}
			set.Experiments[one] = experiment
		}
	}
	return fragment{file: name, kind: VariablesKind, variables: set}, nil
}

// VariableSet is what the variables files of a folder declare.
type VariableSet struct {
	Variables   map[string]definitions.Variable
	Experiments map[string]definitions.Experiment
}

func newVariableSet() VariableSet {
	return VariableSet{Variables: make(map[string]definitions.Variable), Experiments: make(map[string]definitions.Experiment)}
}

// Variables reads the variables fragments of a definitions folder, merged in path
// order. A name declared in two places is an error naming both files. The
// returned error is an *Error listing every problem found.
func Variables(files map[string][]byte) (VariableSet, error) {
	var problems []string
	set := newVariableSet()
	origins := map[string]string{}
	first := func(kind, one, name string) bool {
		if other, seen := origins[kind+"/"+one]; seen {
			problems = append(problems, fmt.Sprintf("%s %q is declared in %s and %s", kind, one, other, name))
			return false
		}
		origins[kind+"/"+one] = name
		return true
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if !Fragment(name) {
			continue
		}
		parsed, err := readFragment(name, files[name], nil)
		if err != nil {
			problems = append(problems, name+": "+err.Error())
			continue
		}
		if parsed.kind != VariablesKind {
			continue
		}
		for _, one := range slices.Sorted(maps.Keys(parsed.variables.Variables)) {
			if first("variable", one, name) {
				set.Variables[one] = parsed.variables.Variables[one]
			}
		}
		for _, one := range slices.Sorted(maps.Keys(parsed.variables.Experiments)) {
			if first("experiment", one, name) {
				set.Experiments[one] = parsed.variables.Experiments[one]
			}
		}
	}
	if len(problems) > 0 {
		return VariableSet{}, &Error{Problems: problems}
	}
	return set, nil
}

// assemble merges the fragments of one definition, in path order.
func assemble(kind, id string, fragments []fragment) (Definition, []string) {
	var problems []string
	merged := map[string]any{}
	settings := merger{origins: map[string]string{}}
	named := map[string]string{}
	files := make([]string, 0, len(fragments))
	for _, part := range fragments {
		files = append(files, part.file)
		for _, key := range slices.Sorted(maps.Keys(part.fields)) {
			value := part.fields[key]
			switch key {
			case "steps":
				steps := value.([]any)
				for _, step := range steps {
					declared, _ := step.(map[string]any)
					name, _ := declared["name"].(string)
					if name == "" {
						continue
					}
					if problem := declareOnce(named, "step", name, part.file); problem != "" {
						problems = append(problems, problem)
					}
				}
				existing, found := merged[key].([]any)
				if !found {
					merged[key] = steps
				} else {
					merged[key] = append(existing, steps...)
				}
			case "jobs", "prompts":
				entries, _ := merged[key].(map[string]any)
				if entries == nil {
					entries = map[string]any{}
					merged[key] = entries
				}
				declared := value.(map[string]any)
				for _, name := range slices.Sorted(maps.Keys(declared)) {
					if problem := declareOnce(named, strings.TrimSuffix(key, "s"), name, part.file); problem != "" {
						problems = append(problems, problem)
						continue
					}
					entries[name] = declared[name]
				}
			default:
				if err := settings.merge(merged, []string{key}, value, part.file); err != nil {
					problems = append(problems, err.Error())
				}
			}
		}
	}
	required := "workflow"
	if kind == "trigger" {
		required = "definition"
	}
	if _, found := merged[required]; !found {
		problems = append(problems, fmt.Sprintf("%s %q: no fragment declares its %s object (%s)", kind, id, required, strings.Join(files, ", ")))
	}
	if len(problems) > 0 {
		return Definition{}, problems
	}
	encoded, err := encode(merged)
	if err != nil {
		return Definition{}, []string{fmt.Sprintf("%s %q: %v", kind, id, err)}
	}
	document, err := Decode(encoded)
	if err != nil {
		return Definition{}, []string{fmt.Sprintf("%s %q: %v", kind, id, err)}
	}
	document.Type, document.ID = kind, id
	return Definition{Document: document, Files: files}, nil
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

// declareOnce records the file declaring a named step, job or prompt and
// describes a second declaration.
func declareOnce(named map[string]string, label, name, file string) string {
	key := label + "\x00" + name
	previous, found := named[key]
	switch {
	case !found:
		named[key] = file
		return ""
	case previous == file:
		return fmt.Sprintf("%s: %s %q is declared twice", file, label, name)
	}
	return fmt.Sprintf("%s: %s %q is also declared in %s", file, label, name, previous)
}

// merger merges the settings objects of fragments and remembers which file
// declared each value, to name both files of a conflict.
type merger struct {
	// origins maps a field path, joined by NUL, to the file that added it.
	origins map[string]string
}

func (m *merger) merge(parent map[string]any, field []string, value any, file string) error {
	key := field[len(field)-1]
	existing, found := parent[key]
	if !found {
		parent[key] = value
		m.origins[strings.Join(field, "\x00")] = file
		return nil
	}
	switch current := existing.(type) {
	case map[string]any:
		if incoming, isObject := value.(map[string]any); isObject {
			for _, name := range slices.Sorted(maps.Keys(incoming)) {
				if err := m.merge(current, append(slices.Clip(field), name), incoming[name], file); err != nil {
					return err
				}
			}
			return nil
		}
	case []any:
		if incoming, isList := value.([]any); isList {
			parent[key] = append(slices.Clip(current), incoming...)
			return nil
		}
	}
	return fmt.Errorf("%s: %s is also declared in %s", file, fieldPath(field), m.origin(field))
}

// origin returns the file that added the value at a path or its nearest ancestor.
func (m *merger) origin(field []string) string {
	for length := len(field); length > 0; length-- {
		if file, found := m.origins[strings.Join(field[:length], "\x00")]; found {
			return file
		}
	}
	return "another fragment"
}

var plainField = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)

// fieldPath displays a path as dotted fields, quoting names that are not plain.
func fieldPath(field []string) string {
	var shown strings.Builder
	for index, name := range field {
		switch {
		case !plainField.MatchString(name):
			shown.WriteString("[" + strconv.Quote(name) + "]")
		case index > 0:
			shown.WriteString("." + name)
		default:
			shown.WriteString(name)
		}
	}
	return shown.String()
}
