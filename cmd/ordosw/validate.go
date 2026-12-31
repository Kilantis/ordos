package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/big"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"gopkg.in/yaml.v3"

	"code.kilantis.com/ordos/internal/cliargs"
)

const validationFileLimit = 8 << 20

func runValidate(args []string, input io.Reader, errs io.Writer) int {
	flags := flag.NewFlagSet("ordosw validate", flag.ContinueOnError)
	flags.SetOutput(errs)
	schema := flags.String("schema", "", "JSON Schema file, in JSON or YAML")
	flags.Usage = func() {
		fmt.Fprintln(errs, "usage: ordosw validate DOCUMENT --schema SCHEMA\nUse - as DOCUMENT to read standard input. Success is silent.")
	}
	values, err := cliargs.Parse(flags, args)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		return failureExitCode
	}
	if len(values) != 1 || *schema == "" || *schema == "-" {
		flags.Usage()
		return failureExitCode
	}
	if err := validateFile(values[0], *schema, input); err != nil {
		fmt.Fprintln(errs, err)
		return failureExitCode
	}
	return 0
}

func validateFile(document, schema string, input io.Reader) error {
	path, err := filepath.Abs(schema)
	if err != nil {
		return err
	}
	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft2020)
	compiler.AssertFormat()
	compiler.UseLoader(validationLoader{})
	compiled, err := compiler.Compile((&url.URL{Scheme: "file", Path: filepath.ToSlash(path)}).String())
	if err != nil {
		return fmt.Errorf("schema %s: %w", schema, err)
	}
	var value any
	if document == "-" {
		value, err = readValidationDocument(input)
	} else {
		value, err = loadValidationDocument(document)
	}
	if err != nil {
		return fmt.Errorf("document %s: %w", document, err)
	}
	if err := compiled.Validate(value); err != nil {
		return fmt.Errorf("document %s: %w", document, err)
	}
	return nil
}

type validationLoader struct{}

func (validationLoader) Load(address string) (any, error) {
	location, err := url.Parse(address)
	if err != nil {
		return nil, err
	}
	if location.Scheme != "file" || location.Host != "" || location.RawQuery != "" {
		return nil, fmt.Errorf("schema references must use local files: %s", address)
	}
	return loadValidationDocument(filepath.FromSlash(location.Path))
}

func loadValidationDocument(path string) (any, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return readValidationDocument(file)
}

func readValidationDocument(reader io.Reader) (any, error) {
	data, err := io.ReadAll(io.LimitReader(reader, validationFileLimit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > validationFileLimit {
		return nil, fmt.Errorf("document exceeds 8 MiB")
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var node yaml.Node
	if err := decoder.Decode(&node); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("expected one document")
		}
		return nil, err
	}
	var remainder any
	if err := decoder.Decode(&remainder); err != io.EOF {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("expected one document")
	}
	// Let yaml.v3 check duplicate keys, alias cycles and excessive alias expansion.
	var decoded any
	if err := node.Decode(&decoded); err != nil {
		return nil, err
	}
	return validationValue(node.Content[0])
}

func validationValue(node *yaml.Node) (any, error) {
	switch node.Kind {
	case yaml.AliasNode:
		return validationValue(node.Alias)
	case yaml.MappingNode:
		value := make(map[string]any, len(node.Content)/2)
		for i := 0; i < len(node.Content); i += 2 {
			key := node.Content[i]
			if key.Tag == "!!merge" {
				return nil, fmt.Errorf("line %d: YAML merge keys are not supported", key.Line)
			}
			if key.Tag != "!!str" {
				return nil, fmt.Errorf("line %d: object keys must be strings", key.Line)
			}
			item, err := validationValue(node.Content[i+1])
			if err != nil {
				return nil, err
			}
			value[key.Value] = item
		}
		return value, nil
	case yaml.SequenceNode:
		value := make([]any, len(node.Content))
		for i, child := range node.Content {
			item, err := validationValue(child)
			if err != nil {
				return nil, err
			}
			value[i] = item
		}
		return value, nil
	case yaml.ScalarNode:
		switch node.Tag {
		case "!!str", "!!timestamp":
			return node.Value, nil
		case "!!null":
			return nil, nil
		case "!!bool":
			var value bool
			err := node.Decode(&value)
			return value, err
		case "!!int", "!!float":
			number := strings.ReplaceAll(node.Value, "_", "")
			number = strings.TrimPrefix(number, "+")
			if node.Tag == "!!int" {
				if value, ok := new(big.Int).SetString(number, 0); ok {
					number = value.String()
				}
			} else {
				if strings.HasPrefix(number, ".") {
					number = "0" + number
				}
				if strings.HasPrefix(number, "-.") {
					number = "-0" + number[1:]
				}
				number = strings.ReplaceAll(strings.ReplaceAll(number, ".e", ".0e"), ".E", ".0E")
				if strings.HasSuffix(number, ".") {
					number += "0"
				}
				start, end := 0, strings.IndexAny(number, ".eE")
				if strings.HasPrefix(number, "-") {
					start = 1
				}
				if end < 0 {
					end = len(number)
				}
				digits := strings.TrimLeft(number[start:end], "0")
				if digits == "" {
					digits = "0"
				}
				number = number[:start] + digits + number[end:]
			}
			value, err := jsonschema.UnmarshalJSON(strings.NewReader(number))
			if _, ok := value.(json.Number); err == nil && ok {
				return value, nil
			}
		}
	}
	return nil, fmt.Errorf("line %d: value is not JSON-compatible (%s)", node.Line, node.Tag)
}
