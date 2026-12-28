package ordoscli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/definitions/folder"
	"code.kilantis.com/ordos/internal/documents"
	"code.kilantis.com/ordos/internal/workflow"
)

// assembleDefinitions writes the definitions of a folder as one JSON document
// per workflow and trigger, one for the variables and one for the project,
// prompt files included. It contacts no server.
func assembleDefinitions(_ context.Context, _ *client, out io.Writer, p *parser) error {
	output := p.flags.String("output", "", "empty or new `DIRECTORY` receiving the documents")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	if *output == "" {
		return &mistyped{err: errors.New("--output is required")}
	}
	project, err := readProject(named[0], os.Stdin)
	if err != nil {
		return err
	}
	declared, err := project.definitions(false)
	if err != nil {
		return err
	}
	// Decoding the definitions finds the fields the server would refuse.
	_, _, err = api.ChangeDefinitions(api.Definitions{}, declared, api.DocumentsChange{})
	var refused *api.Failure
	if errors.As(err, &refused) {
		return errors.New(correctionOf(refused))
	}
	if err != nil {
		return err
	}
	outputs, rows, err := assembledDocuments(declared)
	if err != nil {
		return err
	}
	if err := emptyDirectory(*output); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(outputs)) {
		if err := os.WriteFile(filepath.Join(*output, name), outputs[name], 0o644); err != nil {
			return err
		}
	}
	return writeList(out, []string{"OBJECT", "FILES", "OUTPUT"}, rows)
}

// sharedDocuments are the documents that hold several objects, with their
// collections in the order they are written.
var sharedDocuments = []struct {
	file, kind  string
	collections []string
}{
	{"project.json", "project", []string{"context", "prompts", "elements"}},
	{"variables.json", "variables", []string{"experiments", "variables"}},
}

// assembledDocuments writes declared objects as documents, by file name, and
// lists where each object comes from and goes.
func assembledDocuments(declared map[string]folder.Object) (map[string][]byte, [][]string, error) {
	outputs := map[string][]byte{}
	var rows [][]string
	add := func(file string, document documents.Object) error {
		encoded, err := indented(document)
		outputs[file] = encoded
		return err
	}
	collections := map[string]*documents.Object{}
	for _, at := range slices.Sorted(maps.Keys(declared)) {
		collection, name, _ := strings.Cut(at, "/")
		file := ""
		if collection == "workflows" || collection == "triggers" {
			kind := strings.TrimSuffix(collection, "s")
			if kind == "workflow" && !workflow.IsID(name) || kind == "trigger" && !definitions.IsTriggerID(name) {
				return nil, nil, fmt.Errorf("%s: the ID cannot name an output file", at)
			}
			document, err := assembledDocument(kind, name, declared[at].Value)
			file = kind + "." + strings.ReplaceAll(name, "/", ".") + ".json"
			if err == nil {
				err = add(file, document)
			}
			if err != nil {
				return nil, nil, fmt.Errorf("%s: %w", at, err)
			}
		} else {
			if collections[collection] == nil {
				collections[collection] = &documents.Object{}
			}
			collections[collection].Set(name, declared[at].Value)
		}
		for _, shared := range sharedDocuments {
			if slices.Contains(shared.collections, collection) {
				file = shared.file
			}
		}
		rows = append(rows, []string{at, strings.Join(declared[at].Places, ", "), file})
	}
	for _, shared := range sharedDocuments {
		var document documents.Object
		document.Set("type", shared.kind)
		for _, collection := range shared.collections {
			switch {
			case collections[collection] == nil:
			case collection == "context":
				document.Set(collection, declared[collection].Value)
			default:
				document.Set(collection, collections[collection])
			}
		}
		if len(document.Keys()) > 1 {
			if err := add(shared.file, document); err != nil {
				return nil, nil, fmt.Errorf("%s: %w", shared.file, err)
			}
		}
	}
	return outputs, rows, nil
}

// assembledDocument writes the value of a workflow or a trigger as its document
// does: the steps, jobs and prompts of a workflow beside its other fields.
func assembledDocument(kind, id string, value json.RawMessage) (documents.Object, error) {
	var document documents.Object
	document.Set("type", kind)
	document.Set("id", id)
	if kind == "trigger" {
		document.Set("definition", value)
		return document, nil
	}
	body, err := documents.ReadObject(value)
	if err != nil {
		return document, err
	}
	document.Set("workflow", &body)
	for _, part := range []string{"steps", "jobs", "prompts"} {
		if raw := body.Raw(part); raw != nil {
			body.Remove(part)
			document.Set(part, raw)
		}
	}
	return document, nil
}

func indented(document any) ([]byte, error) {
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(document); err != nil {
		return nil, err
	}
	if encoded.Len() > folder.MaxFileBytes {
		return nil, fmt.Errorf("a document holds at most %d bytes", folder.MaxFileBytes)
	}
	return encoded.Bytes(), nil
}

// writeList writes aligned rows like writeTable without shortening values:
// they name files and keys that must be read in full.
func writeList(out io.Writer, header []string, rows [][]string) error {
	to := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	for _, row := range append([][]string{header}, rows...) {
		cells := make([]string, len(row))
		for index, value := range row {
			cells[index] = oneLine(value)
		}
		if _, err := fmt.Fprintln(to, strings.Join(cells, "\t")); err != nil {
			return err
		}
	}
	return to.Flush()
}
