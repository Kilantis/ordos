package configfiles

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"code.kilantis.com/ordos/internal/documents"
	"gopkg.in/yaml.v3"
)

// Documents exports the selected subjects, or all subjects when none are
// selected. Secret values and registry passwords become environment references.
// Successful exports fit within the limit of a request.
func Documents(ctx context.Context, store Store, subjects []string) (map[string][]byte, error) {
	written, err := configurationDocuments(ctx, store, subjects)
	if err != nil {
		return nil, err
	}
	total := 0
	for _, content := range written {
		total += len(content)
	}
	if total > MaxTotalBytes {
		return nil, &documents.Error{Problems: []string{fmt.Sprintf("the configuration exceeds %d bytes", MaxTotalBytes)}}
	}
	return written, nil
}

func configurationDocuments(ctx context.Context, store Store, subjects []string) (map[string][]byte, error) {
	if len(subjects) == 0 {
		subjects = documents.Configuration
	}
	written := map[string][]byte{}
	var settings json.RawMessage
	for _, kind := range documents.Configuration {
		if !slices.Contains(subjects, kind) {
			continue
		}
		if !store.available(kind) {
			return nil, &documents.Error{Problems: []string{"this project has no " + kind}}
		}
		var content []byte
		var err error
		switch kind {
		case ParametersKind:
			content, err = parametersDocument(ctx, store.Parameters)
		case SecretsKind:
			content, err = secretsDocument(ctx, store)
		case RegistriesKind:
			content, err = registriesDocument(ctx, store)
		case PricesKind:
			content, err = pricesDocument(ctx, store.Prices)
		default:
			if settings == nil {
				current, err := store.Settings.Get(ctx)
				if err != nil {
					return nil, err
				}
				if settings, err = json.Marshal(current); err != nil {
					return nil, err
				}
			}
			content, err = settingsDocument(settings, kind)
		}
		if err != nil {
			return nil, err
		}
		written[FileName(kind)] = content
	}
	return written, nil
}

func parametersDocument(ctx context.Context, store Parameters) ([]byte, error) {
	listed, err := listEntries(ctx, Store{Parameters: store}, ParametersKind)
	if err != nil {
		return nil, err
	}
	values := &yaml.Node{Kind: yaml.MappingNode}
	for _, name := range slices.Sorted(maps.Keys(listed)) {
		parameter, err := store.GetParameter(ctx, name)
		if err != nil {
			return nil, err
		}
		values.Content = append(values.Content, scalar(name), scalar(parameter.Value))
	}
	return document(ParametersKind, "parameters", values)
}

func secretsDocument(ctx context.Context, store Store) ([]byte, error) {
	listed, err := listEntries(ctx, store, SecretsKind)
	if err != nil {
		return nil, err
	}
	names := &yaml.Node{Kind: yaml.MappingNode}
	for _, name := range slices.Sorted(maps.Keys(listed)) {
		names.Content = append(names.Content, scalar(name), sourceNode(EnvironmentName(name)))
	}
	return document(SecretsKind, "secrets", names)
}

func registriesDocument(ctx context.Context, store Store) ([]byte, error) {
	listed, err := listEntries(ctx, store, RegistriesKind)
	if err != nil {
		return nil, err
	}
	hosts := &yaml.Node{Kind: yaml.MappingNode}
	for _, host := range slices.Sorted(maps.Keys(listed)) {
		hosts.Content = append(hosts.Content, scalar(host), &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{
			scalar("username"), scalar(listed[host].username),
			scalar("password"), sourceNode(RegistryEnvironmentName(host)),
		}})
	}
	return document(RegistriesKind, "registries", hosts)
}

func pricesDocument(ctx context.Context, store Prices) ([]byte, error) {
	prices, err := listPrices(ctx, store)
	if err != nil {
		return nil, err
	}
	models := &yaml.Node{Kind: yaml.MappingNode}
	for _, name := range slices.Sorted(maps.Keys(prices)) {
		categories := &yaml.Node{Kind: yaml.MappingNode}
		for _, category := range slices.Sorted(maps.Keys(prices[name].Prices)) {
			// Untagged, a decimal is written as a number and read back as written.
			categories.Content = append(categories.Content, scalar(category), &yaml.Node{Kind: yaml.ScalarNode, Value: prices[name].Prices[category]})
		}
		models.Content = append(models.Content, scalar(name), &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{
			scalar("currency"), scalar(prices[name].Currency),
			scalar("prices"), categories,
		}})
	}
	return document(PricesKind, "models", models)
}

func settingsDocument(settings json.RawMessage, kind string) ([]byte, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(settings, &root); err != nil {
		return nil, err
	}
	if len(root.Content) != 1 {
		return nil, fmt.Errorf("settings are not an object")
	}
	fields := root.Content[0]
	written := &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{scalar("type"), scalar(kind)}}
	for at := 0; at+1 < len(fields.Content); at += 2 {
		switch name, value := fields.Content[at], fields.Content[at+1]; {
		case SettingsSubject(name.Value) != kind:
		case holdsOneSetting(kind):
			written.Content = append(written.Content, value.Content...)
		default:
			written.Content = append(written.Content, name, value)
		}
	}
	plainStyle(written)
	return encode(written)
}

func document(kind, field string, value *yaml.Node) ([]byte, error) {
	if len(value.Content) == 0 {
		value.Style = yaml.FlowStyle
	}
	return encode(&yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{scalar("type"), scalar(kind), scalar(field), value}})
}

func encode(root *yaml.Node) ([]byte, error) {
	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(root); err != nil {
		return nil, err
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func scalar(value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
}

func sourceNode(name string) *yaml.Node {
	return &yaml.Node{Kind: yaml.MappingNode, Style: yaml.FlowStyle, Content: []*yaml.Node{scalar("env"), scalar(name)}}
}

// plainStyle gives nodes read from JSON the encoder's block styles.
func plainStyle(node *yaml.Node) {
	node.Style = 0
	for _, child := range node.Content {
		plainStyle(child)
	}
}
