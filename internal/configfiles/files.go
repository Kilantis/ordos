// Package configfiles applies the configuration that the documents of a project
// folder declare, and writes the project's configuration as such documents:
// parameters, secret names, registry credentials, model prices and runtime
// settings.
package configfiles

import (
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"code.kilantis.com/ordos/internal/documents"
	"gopkg.in/yaml.v3"
)

// The types of configuration documents. A subject of the project's
// configuration is named like its type.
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

// FileName is the file an export writes for a type.
func FileName(kind string) string { return kind + ".yaml" }

// IndexingSettings are the runtime settings an indexing document holds.
// Lifecycle and audit documents hold the fields of the setting named like them,
// and an execution document all the other settings.
var IndexingSettings = []string{"languages", "indexConcurrency"}

// entriesField names the field holding the entries of the types that are not
// settings.
var entriesField = map[string]string{ParametersKind: "parameters", SecretsKind: "secrets", RegistriesKind: "registries", PricesKind: "models"}

// MaxTotalBytes bounds the configuration documents a request or an export
// holds.
const MaxTotalBytes = 8 << 20

// SettingsSubject names the type holding a runtime setting.
func SettingsSubject(field string) string {
	if slices.Contains(IndexingSettings, field) {
		return IndexingKind
	}
	if holdsOneSetting(field) {
		return field
	}
	return ExecutionKind
}

// settingsKinds are the types that hold runtime settings, in the order they
// apply.
var settingsKinds = []string{ExecutionKind, IndexingKind, LifecycleKind, AuditKind}

// holdsOneSetting reports whether documents of the type hold the fields of the
// setting named like it.
func holdsOneSetting(kind string) bool { return kind == LifecycleKind || kind == AuditKind }

// ofType returns the documents of a type, after checking their fields when the
// type holds entries.
func ofType(declared []documents.Document, kind string) ([]documents.Document, error) {
	var found []documents.Document
	var problems []string
	for _, document := range declared {
		if document.Type != kind {
			continue
		}
		found = append(found, document)
		field, listed := entriesField[kind]
		for at := 0; listed && at < len(document.Root.Content); at += 2 {
			if key := document.Root.Content[at].Value; key != "type" && key != field {
				problems = append(problems, fmt.Sprintf("%s: unknown field %q in a %s document; it holds %s", document.Place, key, kind, field))
			}
		}
	}
	if len(problems) > 0 {
		return nil, &documents.Error{Problems: problems}
	}
	return found, nil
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

// readSource reads the source of an entry declared in file: null for the
// default variable, text when allowed, or {env: NAME} or {file: path}, a path
// relative to the directory of that file.
func readSource(file string, node *yaml.Node, fallback string, textAllowed bool) (source, error) {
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
	if node.Kind != yaml.MappingNode || len(node.Content) != 2 || node.Content[1].Tag != "!!str" {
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
		if !path.IsAbs(value) {
			value = path.Join(path.Dir(file), value)
		}
		return source{file: value}, nil
	default:
		return source{}, errors.New("a value is text, {env: NAME} or {file: path}")
	}
}

// Values are the values entries read: environment variables, and the files
// {file: path} names, by the paths References returns.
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

// entry is one named entry of a parameters, secrets or registries document.
type entry struct {
	name   string
	place  string
	source source
	// username is a registry's account, empty when a document does not state it.
	username string
}

// readEntries reads the entries that documents of one type declare. The value
// of the secrets field may also be a list of names.
func readEntries(declared []documents.Document, kind string) ([]entry, error) {
	found, err := ofType(declared, kind)
	if err != nil {
		return nil, err
	}
	var entries []entry
	var problems []string
	places := map[string]string{}
	for _, document := range found {
		read, err := documentEntries(document)
		if err != nil {
			problems = append(problems, document.Place+": "+err.Error())
		}
		for _, one := range read {
			if first, twice := places[one.name]; twice {
				problems = append(problems, fmt.Sprintf("%s: %s/%s is also declared in %s", document.Place, kind, one.name, first))
				continue
			}
			places[one.name] = document.Place
			one.place = document.Place
			entries = append(entries, one)
		}
	}
	if len(problems) > 0 {
		return nil, &documents.Error{Problems: problems}
	}
	return entries, nil
}

func documentEntries(document documents.Document) ([]entry, error) {
	field := entriesField[document.Type]
	node := document.Field(field)
	if node == nil || node.Tag == "!!null" {
		return nil, nil
	}
	var entries []entry
	if node.Kind == yaml.SequenceNode && document.Type == SecretsKind {
		for _, item := range node.Content {
			if item.Tag != "!!str" || item.Value == "" {
				return nil, errors.New("secrets lists names")
			}
			entries = append(entries, entry{name: item.Value, source: source{env: EnvironmentName(item.Value)}})
		}
		return entries, nil
	}
	if node.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s maps names to values", field)
	}
	for at := 0; at+1 < len(node.Content); at += 2 {
		name, value := node.Content[at].Value, node.Content[at+1]
		var one entry
		var err error
		switch document.Type {
		case ParametersKind:
			one.source, err = readSource(document.File, value, EnvironmentName(name), true)
		case SecretsKind:
			one.source, err = readSource(document.File, value, EnvironmentName(name), false)
		case RegistriesKind:
			name = strings.ToLower(strings.TrimSpace(name))
			one, err = readRegistry(document.File, name, value)
		}
		if err != nil {
			return nil, fmt.Errorf("%s %s: %w", field, name, err)
		}
		one.name = name
		entries = append(entries, one)
	}
	return entries, nil
}

func readRegistry(file, host string, node *yaml.Node) (entry, error) {
	read := entry{source: source{env: RegistryEnvironmentName(host)}}
	if node.Kind != yaml.MappingNode {
		return read, errors.New("a registry states its username and, optionally, where its password is read")
	}
	for at := 0; at+1 < len(node.Content); at += 2 {
		key, value := node.Content[at].Value, node.Content[at+1]
		switch key {
		case "username":
			if value.Tag != "!!str" || value.Value == "" {
				return read, errors.New("username is text")
			}
			read.username = value.Value
		case "password":
			password, err := readSource(file, value, RegistryEnvironmentName(host), false)
			if err != nil {
				return read, fmt.Errorf("password: %w", err)
			}
			read.source = password
		default:
			return read, fmt.Errorf("unknown field %q; a registry has username and password", key)
		}
	}
	return read, nil
}

// References lists the environment variables and the files the entries of
// documents read their values from, so that a client sends those values alone.
// Files are given by path relative to the folder, or absolute.
func References(declared []documents.Document, selection documents.Selection) (environment, paths []string, err error) {
	environmentNames, filePaths := map[string]bool{}, map[string]bool{}
	for _, kind := range []string{ParametersKind, SecretsKind, RegistriesKind} {
		entries, err := readEntries(declared, kind)
		if err != nil {
			return nil, nil, err
		}
		for _, one := range entries {
			if selection.Ignores(kind + "/" + one.name) {
				continue
			}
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
