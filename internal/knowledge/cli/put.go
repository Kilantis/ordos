package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"

	"code.kilantis.com/ordos/internal/knowledge"
	"gopkg.in/yaml.v3"
)

// put creates or conditionally replaces an entry addressed by scope and key.
func (c *Command) put(ctx context.Context, send Send, stdin io.Reader, out io.Writer) error {
	if c.create == (c.etag != "") {
		return fmt.Errorf("choose --create or --etag")
	}
	if (c.file == "") == (c.entryFile == "") {
		return fmt.Errorf("choose --file or --entry-file")
	}
	path, err := c.keyPath()
	if err != nil {
		return err
	}
	var publication knowledge.Publication
	if c.entryFile != "" {
		for _, name := range []string{"title", "media-type", "language", "source", "source-id", "source-url", "source-version"} {
			if c.provided(name) {
				return fmt.Errorf("--entry-file cannot be combined with --%s", name)
			}
		}
		data, err := readFile(c.entryFile, stdin, c.maxBytes)
		if err != nil {
			return err
		}
		if err = decodePublication(data, &publication); err != nil {
			return err
		}
	} else {
		data, err := readFile(c.file, stdin, c.maxBytes)
		if err != nil {
			return err
		}
		publication = knowledge.Publication{Metadata: knowledge.Metadata{
			Title: c.title, MediaType: c.mediaType, Language: c.language,
			Source: knowledge.Source{Name: c.source, ID: c.sourceID, URL: c.sourceURL, Version: c.sourceVersion},
		}, Text: string(data)}
	}
	query := url.Values{}
	if c.create {
		query.Set("allowMissing", "true")
	}
	for k, v := range c.jobScopeQuery() {
		query[k] = v
	}
	return call(ctx, send, "PUT", path, query, publication, c.etag, out)
}

func readFile(name string, stdin io.Reader, max int64) ([]byte, error) {
	input := stdin
	if name != "-" {
		file, err := os.Open(name)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		input = file
	}
	data, err := io.ReadAll(io.LimitReader(input, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, fmt.Errorf("knowledge entry input exceeds --max-bytes (%d)", max)
	}
	return data, nil
}

func decodePublication(data []byte, out *knowledge.Publication) error {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var node yaml.Node
	if err := decoder.Decode(&node); err != nil {
		return err
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("expected exactly one YAML document")
	}
	value, err := yamlValue(&node, 0)
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	jsonDecoder := json.NewDecoder(bytes.NewReader(encoded))
	jsonDecoder.DisallowUnknownFields()
	return jsonDecoder.Decode(out)
}

func yamlValue(node *yaml.Node, depth int) (any, error) {
	if depth > 16 {
		return nil, fmt.Errorf("YAML nesting is too deep")
	}
	switch node.Kind {
	case yaml.DocumentNode:
		if len(node.Content) == 1 {
			return yamlValue(node.Content[0], depth+1)
		}
	case yaml.MappingNode:
		value := map[string]any{}
		for i := 0; i < len(node.Content); i += 2 {
			key := node.Content[i]
			if key.Kind != yaml.ScalarNode || key.Tag != "!!str" {
				return nil, fmt.Errorf("knowledge entry field names must be strings")
			}
			if _, exists := value[key.Value]; exists {
				return nil, fmt.Errorf("duplicate knowledge entry field %q", key.Value)
			}
			item, err := yamlValue(node.Content[i+1], depth+1)
			if err != nil {
				return nil, err
			}
			value[key.Value] = item
		}
		return value, nil
	case yaml.SequenceNode:
		value := make([]any, len(node.Content))
		for i, child := range node.Content {
			item, err := yamlValue(child, depth+1)
			if err != nil {
				return nil, err
			}
			value[i] = item
		}
		return value, nil
	case yaml.ScalarNode:
		var value any
		if err := node.Decode(&value); err != nil {
			return nil, err
		}
		return value, nil
	}
	return nil, fmt.Errorf("YAML aliases and unsupported nodes are not accepted")
}
