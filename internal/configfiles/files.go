// Package configfiles writes the project's configuration as YAML files and
// brings an ordos project to the values such files declare: project parameters,
// secret names, registry credentials, model prices and runtime settings.
package configfiles

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// The types of configuration files, each holding one subject of the
// project's configuration.
const (
	ParametersKind = "parameters"
	SecretsKind    = "secrets"
	RegistriesKind = "registries"
	PricesKind     = "prices"
	ExecutionKind  = "execution"
	IndexingKind   = "indexing"
	LifecycleKind  = "lifecycle"
	AuditKind      = "audit"
)

// Subjects lists the subjects in the order a sync applies them, with the
// file an export writes for each. A subject is named like its type.
var Subjects = []struct{ Kind, File string }{
	{ParametersKind, "parameters.yaml"},
	{SecretsKind, "secrets.yaml"},
	{RegistriesKind, "registries.yaml"},
	{PricesKind, "prices.yaml"},
	{ExecutionKind, "execution.yaml"},
	{IndexingKind, "indexing.yaml"},
	{LifecycleKind, "lifecycle.yaml"},
	{AuditKind, "audit.yaml"},
}

// IndexingSettings are the runtime settings an indexing file holds. Lifecycle
// and audit files hold the fields of the setting named like them, and an
// execution file all the other settings.
var IndexingSettings = []string{"languages", "indexConcurrency"}

// entriesField names the field holding the entries of a file that is not a
// settings file.
var entriesField = map[string]string{ParametersKind: "parameters", SecretsKind: "secrets", RegistriesKind: "registries", PricesKind: "models"}

const (
	// MaxFileBytes bounds one configuration file.
	MaxFileBytes = MaxTotalBytes
	// MaxTotalBytes bounds the uncompressed configuration accepted by sync and export.
	MaxTotalBytes = 8 << 20
)

// Error lists the problems of configuration files or of a sync, each naming
// its file or entry.
type Error struct{ Problems []string }

func (e *Error) Error() string { return strings.Join(e.Problems, "; ") }

func known(kind string) bool {
	return slices.ContainsFunc(Subjects, func(one struct{ Kind, File string }) bool { return one.Kind == kind })
}

func kinds() string {
	names := make([]string, len(Subjects))
	for at, one := range Subjects {
		names[at] = one.Kind
	}
	return strings.Join(names, ", ")
}

// SettingsSubject names the file of a runtime setting.
func SettingsSubject(field string) string {
	if slices.Contains(IndexingSettings, field) {
		return IndexingKind
	}
	if holdsOneSetting(field) {
		return field
	}
	return ExecutionKind
}

// settingsKinds are the types that hold runtime settings, in the order of
// Subjects.
var settingsKinds = []string{ExecutionKind, IndexingKind, LifecycleKind, AuditKind}

// holdsOneSetting reports whether files of the type hold the fields of the
// setting named like it.
func holdsOneSetting(kind string) bool { return kind == LifecycleKind || kind == AuditKind }

// file is one configuration file: its type and the fields beside it.
type file struct {
	name   string
	kind   string
	fields map[string]*yaml.Node
	// order keeps the fields in the order the file writes them.
	order []string
}

// readFiles reads configuration files by name. Each subject comes from one
// file.
func readFiles(contents map[string][]byte) (map[string]*file, error) {
	if err := checkDocumentSizes(contents); err != nil {
		return nil, err
	}
	files := map[string]*file{}
	var problems []string
	for _, name := range slices.Sorted(maps.Keys(contents)) {
		read, err := readFile(name, contents[name])
		if err != nil {
			problems = append(problems, name+": "+err.Error())
			continue
		}
		if previous, found := files[read.kind]; found {
			problems = append(problems, fmt.Sprintf("%s: type %s is already declared in %s", name, read.kind, previous.name))
			continue
		}
		files[read.kind] = read
	}
	if len(problems) > 0 {
		return nil, &Error{Problems: problems}
	}
	return files, nil
}

func readFile(name string, data []byte) (*file, error) {
	if len(data) > MaxFileBytes {
		return nil, fmt.Errorf("a configuration file holds at most %d bytes", MaxFileBytes)
	}
	var document yaml.Node
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&document); err != nil {
		return nil, err
	}
	if document.Kind != yaml.DocumentNode || len(document.Content) != 1 || document.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("a configuration file is an object stating its type")
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, errors.New("a configuration file must contain exactly one YAML document")
	}
	if err := checkNode(&document); err != nil {
		return nil, err
	}
	root := document.Content[0]
	read := &file{name: name, fields: map[string]*yaml.Node{}}
	for at := 0; at+1 < len(root.Content); at += 2 {
		key, value := root.Content[at].Value, root.Content[at+1]
		if key == "type" {
			read.kind = value.Value
			continue
		}
		read.fields[key] = value
		read.order = append(read.order, key)
	}
	if !known(read.kind) {
		return nil, fmt.Errorf("type must be one of %s, got %q", kinds(), read.kind)
	}
	if field, listed := entriesField[read.kind]; listed {
		for _, key := range read.order {
			if key != field {
				return nil, fmt.Errorf("unknown field %q in a %s file; it holds %s", key, read.kind, field)
			}
		}
	}
	return read, nil
}

// checkNode rejects ambiguous keys and aliases before fields are read into maps.
func checkNode(node *yaml.Node) error {
	if node.Kind == yaml.AliasNode {
		return errors.New("YAML aliases are not supported in configuration files")
	}
	if node.Kind == yaml.MappingNode {
		seen := map[string]bool{}
		for at := 0; at < len(node.Content); at += 2 {
			key := node.Content[at]
			if key.Kind != yaml.ScalarNode || key.Tag != "!!str" {
				return fmt.Errorf("line %d: mapping keys must be text", key.Line)
			}
			if seen[key.Value] {
				return fmt.Errorf("line %d: duplicate field %q", key.Line, key.Value)
			}
			seen[key.Value] = true
		}
	}
	for _, child := range node.Content {
		if err := checkNode(child); err != nil {
			return err
		}
	}
	return nil
}

// Ignore holds the subjects and entries a sync leaves unchanged.
type Ignore map[string][]string

// ParseIgnore reads subjects or subject/name values; a value can list several,
// separated by commas.
func ParseIgnore(values []string) (Ignore, error) {
	ignored := Ignore{}
	for _, value := range values {
		for _, one := range strings.Split(value, ",") {
			one = strings.TrimSpace(one)
			if one == "" {
				continue
			}
			subject, name, _ := strings.Cut(one, "/")
			if !known(subject) {
				return nil, fmt.Errorf("%q: ignore a subject among %s, or subject/name", one, kinds())
			}
			ignored[subject] = append(ignored[subject], name)
		}
	}
	return ignored, nil
}

// Whole reports whether the subject is ignored entirely.
func (i Ignore) Whole(subject string) bool { return slices.Contains(i[subject], "") }

func (i Ignore) entry(subject, name string) bool {
	return i.Whole(subject) || slices.Contains(i[subject], name)
}

// EnvironmentName is the variable an entry reads when its file names no
// source: its name in capitals, other characters as underscores.
func EnvironmentName(name string) string {
	var written strings.Builder
	for _, r := range strings.ToUpper(name) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			written.WriteRune(r)
		} else {
			written.WriteByte('_')
		}
	}
	return written.String()
}

// RegistryEnvironmentName is the variable a registry password is read from by
// default: registry.gitlab.com reads REGISTRY_GITLAB_COM_PASSWORD.
func RegistryEnvironmentName(host string) string {
	return EnvironmentName(host) + "_PASSWORD"
}

// source is where an entry takes its value: text written in the file, an
// environment variable, or a file the caller sends.
type source struct {
	text *string
	env  string
	file string
}

func (s source) describe() string {
	switch {
	case s.text != nil:
		return "the file"
	case s.file != "":
		return s.file
	default:
		return s.env
	}
}

// readSource reads an entry's source: null for the default variable, text
// when allowed, or {env: NAME} or {file: path}.
func readSource(node *yaml.Node, fallback string, textAllowed bool) (source, error) {
	if node == nil || node.Tag == "!!null" {
		return source{env: fallback}, nil
	}
	if node.Kind == yaml.ScalarNode {
		if !textAllowed {
			return source{}, errors.New("write the value in --env-file, the environment or a file, as {env: NAME} or {file: path}, never in the configuration")
		}
		if node.Tag != "!!str" {
			return source{}, fmt.Errorf("value %s must be text; quote numbers and booleans", node.Value)
		}
		text := node.Value
		return source{text: &text}, nil
	}
	if node.Kind != yaml.MappingNode || len(node.Content) != 2 || node.Content[1].Kind != yaml.ScalarNode {
		return source{}, errors.New("a value is text, {env: NAME} or {file: path}")
	}
	switch key, value := node.Content[0].Value, node.Content[1].Value; key {
	case "env":
		if value == "" {
			return source{}, errors.New("env names a variable")
		}
		return source{env: value}, nil
	case "file":
		if value == "" {
			return source{}, errors.New("file names a path")
		}
		return source{file: value}, nil
	default:
		return source{}, errors.New("a value is text, {env: NAME} or {file: path}")
	}
}

// Values are the values a sync reads its sources from: environment variables
// and the files {file: path} names, by the path as written.
type Values struct {
	Environment map[string]string
	Files       map[string]string
}

func (v Values) resolve(s source) (string, bool) {
	switch {
	case s.text != nil:
		return *s.text, true
	case s.file != "":
		value, found := v.Files[s.file]
		return value, found
	default:
		value, found := v.Environment[s.env]
		return value, found
	}
}

// entry is one named entry of a parameters, secrets or registries file.
type entry struct {
	name   string
	source source
	// username is a registry's account.
	username string
}

// readEntries reads the entries of a parameters, secrets or registries file.
// Secrets may also be a list of names.
func readEntries(read *file) ([]entry, error) {
	field := entriesField[read.kind]
	node := read.fields[field]
	if node == nil || node.Tag == "!!null" {
		return nil, nil
	}
	var entries []entry
	if node.Kind == yaml.SequenceNode && read.kind == SecretsKind {
		for _, item := range node.Content {
			if item.Kind != yaml.ScalarNode || item.Value == "" {
				return nil, errors.New("secrets lists names")
			}
			entries = append(entries, entry{name: item.Value, source: source{env: EnvironmentName(item.Value)}})
		}
		return uniqueEntries(entries)
	}
	if node.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s maps names to values", field)
	}
	for at := 0; at+1 < len(node.Content); at += 2 {
		name, value := node.Content[at].Value, node.Content[at+1]
		var one entry
		var err error
		switch read.kind {
		case ParametersKind:
			one.source, err = readSource(value, EnvironmentName(name), true)
		case SecretsKind:
			one.source, err = readSource(value, EnvironmentName(name), false)
		case RegistriesKind:
			name = strings.ToLower(strings.TrimSpace(name))
			one, err = readRegistry(name, value)
		}
		if err != nil {
			return nil, fmt.Errorf("%s %s: %w", field, name, err)
		}
		one.name = name
		entries = append(entries, one)
	}
	return uniqueEntries(entries)
}

func uniqueEntries(entries []entry) ([]entry, error) {
	seen := map[string]bool{}
	for _, one := range entries {
		if seen[one.name] {
			return nil, fmt.Errorf("%s is declared twice", one.name)
		}
		seen[one.name] = true
	}
	return entries, nil
}

func readRegistry(host string, node *yaml.Node) (entry, error) {
	read := entry{source: source{env: RegistryEnvironmentName(host)}}
	if node.Kind != yaml.MappingNode {
		return read, errors.New("a registry states its username and, optionally, where its password is read")
	}
	for at := 0; at+1 < len(node.Content); at += 2 {
		key, value := node.Content[at].Value, node.Content[at+1]
		switch key {
		case "username":
			if value.Kind != yaml.ScalarNode || value.Value == "" {
				return read, errors.New("username is text")
			}
			read.username = value.Value
		case "password":
			password, err := readSource(value, RegistryEnvironmentName(host), false)
			if err != nil {
				return read, fmt.Errorf("password: %w", err)
			}
			read.source = password
		default:
			return read, fmt.Errorf("unknown field %q; a registry has username and password", key)
		}
	}
	if read.username == "" {
		return read, errors.New("username is required")
	}
	return read, nil
}

// References lists the environment variables and the files the entries of
// configuration files read their values from, so that a client sends those
// values alone.
func References(contents map[string][]byte) (environment, paths []string, err error) {
	files, err := readFiles(contents)
	if err != nil {
		return nil, nil, err
	}
	environmentNames, filePaths := map[string]bool{}, map[string]bool{}
	for _, kind := range []string{ParametersKind, SecretsKind, RegistriesKind} {
		if files[kind] == nil {
			continue
		}
		entries, err := readEntries(files[kind])
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", files[kind].name, err)
		}
		for _, one := range entries {
			switch {
			case one.source.file != "":
				filePaths[one.source.file] = true
			case one.source.text == nil:
				environmentNames[one.source.env] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(environmentNames)), slices.Sorted(maps.Keys(filePaths)), nil
}

// ParseEnv reads NAME=value lines. Blank lines and lines starting with # are
// skipped, and an optional export prefix is allowed. A value in double quotes
// may span lines and use \n, \t, \" and \\ escapes; one in single quotes is
// literal; an unquoted value ends at " #". Other backslash sequences are literal.
func ParseEnv(content string) (map[string]string, error) {
	values := map[string]string{}
	text := strings.ReplaceAll(content, "\r\n", "\n")
	line := 0
	for len(text) > 0 {
		line++
		current, rest, _ := strings.Cut(text, "\n")
		text = rest
		trimmed := strings.TrimLeft(current, " \t")
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		name, value, found := strings.Cut(strings.TrimPrefix(trimmed, "export "), "=")
		name = strings.TrimSpace(name)
		if !found || name == "" || strings.ContainsAny(name, " \t") {
			return nil, fmt.Errorf("line %d: expected NAME=value", line)
		}
		value = strings.TrimLeft(value, " \t")
		switch {
		case strings.HasPrefix(value, `"`):
			// The value may continue on the following lines.
			quoted := value[1:]
			if rest != "" || strings.HasSuffix(content, "\n") {
				quoted += "\n" + rest
			}
			parsed, used, ok := doubleQuoted(quoted)
			if !ok {
				return nil, fmt.Errorf("line %d: unterminated double-quoted value", line)
			}
			after, remaining, _ := strings.Cut(quoted[used:], "\n")
			if trailing := strings.TrimSpace(after); trailing != "" && !strings.HasPrefix(trailing, "#") {
				return nil, fmt.Errorf("line %d: unexpected text after the closing quote", line)
			}
			line += strings.Count(quoted[:used], "\n")
			text = remaining
			value = parsed
		case strings.HasPrefix(value, "'"):
			end := strings.Index(value[1:], "'")
			if end < 0 {
				return nil, fmt.Errorf("line %d: unterminated single-quoted value", line)
			}
			if trailing := strings.TrimSpace(value[end+2:]); trailing != "" && !strings.HasPrefix(trailing, "#") {
				return nil, fmt.Errorf("line %d: unexpected text after the closing quote", line)
			}
			value = value[1 : end+1]
		default:
			if comment := strings.Index(value, " #"); comment >= 0 {
				value = value[:comment]
			}
			value = strings.TrimSpace(value)
		}
		values[name] = value
	}
	return values, nil
}

// doubleQuoted reads a value up to its closing quote, returning the value and
// the bytes it used, the quote included.
func doubleQuoted(text string) (string, int, bool) {
	var value strings.Builder
	for at := 0; at < len(text); at++ {
		switch text[at] {
		case '"':
			return value.String(), at + 1, true
		case '\\':
			if at+1 >= len(text) {
				return "", 0, false
			}
			at++
			switch text[at] {
			case 'n':
				value.WriteByte('\n')
			case 't':
				value.WriteByte('\t')
			case '"', '\\':
				value.WriteByte(text[at])
			default:
				value.WriteByte('\\')
				value.WriteByte(text[at])
			}
		default:
			value.WriteByte(text[at])
		}
	}
	return "", 0, false
}

// checkDocumentSizes keeps successful exports within the import limits.
func checkDocumentSizes(documents map[string][]byte) error {
	total := 0
	for _, content := range documents {
		total += len(content)
	}
	if total > MaxTotalBytes {
		return &Error{Problems: []string{fmt.Sprintf("configuration exceeds the %d-byte total limit", MaxTotalBytes)}}
	}
	return nil
}
