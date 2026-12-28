package folder

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strconv"

	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/workflow"
	"gopkg.in/yaml.v3"
)

// WorkflowsDirectory and TriggersDirectory hold the definition files Export
// writes: a directory per workflow and a file per trigger, named after their
// identifier.
const (
	WorkflowsDirectory = "workflows"
	TriggersDirectory  = "triggers"
)

// VariablesFile is the path Export gives the variables of the definitions.
const VariablesFile = "variables.yaml"

// WorkflowDirectory is the directory Export gives the files of workflow id.
func WorkflowDirectory(id string) string { return WorkflowsDirectory + "/" + id }

// TriggerFile is the path Export gives the trigger id.
func TriggerFile(id string) string { return TriggersDirectory + "/" + id + ".yaml" }

// ProjectFile is the path Export gives the prompts and the context of the
// project. PromptsDirectory is the directory of the prompt files, at the
// root of the folder and in each workflow's directory.
const (
	ProjectFile      = "project.yaml"
	PromptsDirectory = "prompts"
)

// fileName matches the job names Export can give a file: a name that does
// not start with a dot and holds no separator.
var fileName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

// promptFileName matches the prompt names Export can give a file, with an
// optional extension.
var promptFileName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*(\.[A-Za-z0-9]+)?$`)

// WorkflowDocuments writes a workflow, as a draft stores it, as the files of
// its directory, keyed by path: its settings and its named prompts in
// workflow.yaml, its steps in steps.yaml, each job in jobs/<name>.yaml, and
// the text of each named prompt in prompts/, as definitions.PromptFile names it.
// A job or prompt whose name cannot name such a file stays in workflow.yaml.
// Fields keep the order of body.
func WorkflowDocuments(id string, body json.RawMessage) (map[string][]byte, error) {
	if !workflow.IsID(id) {
		return nil, refuseExport()
	}
	var spec yaml.Node
	if err := yaml.Unmarshal(body, &spec); err != nil {
		return nil, err
	}
	if len(spec.Content) != 1 || spec.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("a workflow is a JSON object")
	}
	plain(&spec)
	directory := WorkflowDirectory(id) + "/"
	documents := map[string]*yaml.Node{}
	files := map[string][]byte{}
	settings := &yaml.Node{Kind: yaml.MappingNode}
	main := envelope("workflow", id)
	main.Content = append(main.Content, scalar("workflow"), settings)
	documents[directory+"workflow.yaml"] = main
	fields := spec.Content[0].Content
	for at := 0; at+1 < len(fields); at += 2 {
		key, value := fields[at], fields[at+1]
		switch key.Value {
		case "steps":
			steps := envelope("workflow", id)
			steps.Content = append(steps.Content, key, value)
			documents[directory+"steps.yaml"] = steps
		case "jobs":
			kept := &yaml.Node{Kind: yaml.MappingNode}
			for entry := 0; entry+1 < len(value.Content); entry += 2 {
				name := value.Content[entry]
				if !fileName.MatchString(name.Value) {
					kept.Content = append(kept.Content, name, value.Content[entry+1])
					continue
				}
				one := envelope("workflow", id)
				one.Content = append(one.Content, key, &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{name, value.Content[entry+1]}})
				documents[directory+"jobs/"+name.Value+".yaml"] = one
			}
			if len(kept.Content) > 0 {
				main.Content = append(main.Content, key, kept)
			}
		case "prompts":
			main.Content = append(main.Content, key, promptFiles(value, directory, files))
		default:
			settings.Content = append(settings.Content, key, value)
		}
	}
	for name, root := range documents {
		data, err := encodeDocument(root)
		if err != nil {
			return nil, err
		}
		files[name] = data
	}
	return files, nil
}

// promptFiles writes into files the text of each prompt of a prompts object
// that a file can hold, below directory, and returns the object declaring
// them as {file: path}, relative to directory.
func promptFiles(prompts *yaml.Node, directory string, files map[string][]byte) *yaml.Node {
	declared := &yaml.Node{Kind: yaml.MappingNode}
	for entry := 0; entry+1 < len(prompts.Content); entry += 2 {
		name, text := prompts.Content[entry], prompts.Content[entry+1]
		file := PromptsDirectory + "/" + definitions.PromptFile(name.Value)
		if _, taken := files[directory+file]; taken || !promptFileName.MatchString(name.Value) || Fragment(file) || text.Kind != yaml.ScalarNode {
			declared.Content = append(declared.Content, name, text)
			continue
		}
		files[directory+file] = []byte(text.Value)
		reference := &yaml.Node{Kind: yaml.MappingNode, Style: yaml.FlowStyle, Content: []*yaml.Node{scalar("file"), scalar(file)}}
		declared.Content = append(declared.Content, name, reference)
	}
	return declared
}

// ProjectDocuments writes the prompts, the context and the element
// declarations of the project as the files of the folder root:
// project.yaml declaring them, and the text of each prompt in prompts/.
// Nothing is written when there are none.
func ProjectDocuments(prompts map[string]string, context json.RawMessage, declared map[string]definitions.ElementDeclaration) (map[string][]byte, error) {
	files := map[string][]byte{}
	if len(prompts) == 0 && len(context) == 0 && len(declared) == 0 {
		return files, nil
	}
	root := &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{scalar("type"), scalar(ProjectKind)}}
	if len(declared) > 0 {
		root.Content = append(root.Content, scalar("elements"), elementsNode(declared))
	}
	if len(context) > 0 {
		var value yaml.Node
		if err := yaml.Unmarshal(context, &value); err != nil {
			return nil, err
		}
		plain(&value)
		root.Content = append(root.Content, scalar("context"), value.Content[0])
	}
	if len(prompts) > 0 {
		values := &yaml.Node{Kind: yaml.MappingNode}
		for _, name := range slices.Sorted(maps.Keys(prompts)) {
			values.Content = append(values.Content, scalar(name), scalar(prompts[name]))
		}
		root.Content = append(root.Content, scalar("prompts"), promptFiles(values, "", files))
	}
	data, err := encodeDocument(root)
	if err != nil {
		return nil, err
	}
	files[ProjectFile] = data
	return files, nil
}

// elementsNode writes element declarations by type, their counters,
// sections and entries as mappings in declaration order.
func elementsNode(declared map[string]definitions.ElementDeclaration) *yaml.Node {
	types := &yaml.Node{Kind: yaml.MappingNode}
	for _, typ := range slices.Sorted(maps.Keys(declared)) {
		declaration := declared[typ]
		parts := &yaml.Node{Kind: yaml.MappingNode}
		if len(declaration.Counters) > 0 {
			counters := &yaml.Node{Kind: yaml.MappingNode}
			for _, counter := range declaration.Counters {
				fields := &yaml.Node{Kind: yaml.MappingNode, Style: yaml.FlowStyle, Content: []*yaml.Node{scalar("title"), scalar(counter.Title), scalar("mode"), scalar(counter.Mode)}}
				if counter.Unit != "" {
					fields.Content = append(fields.Content, scalar("unit"), scalar(counter.Unit))
				}
				counters.Content = append(counters.Content, scalar(counter.Key), fields)
			}
			parts.Content = append(parts.Content, scalar("counters"), counters)
		}
		if len(declaration.Sections) > 0 {
			sections := &yaml.Node{Kind: yaml.MappingNode}
			for _, section := range declaration.Sections {
				sections.Content = append(sections.Content, scalar(section.Key), &yaml.Node{Kind: yaml.MappingNode, Style: yaml.FlowStyle, Content: []*yaml.Node{scalar("title"), scalar(section.Title)}})
			}
			parts.Content = append(parts.Content, scalar("sections"), sections)
		}
		if len(declaration.Entries) > 0 {
			entries := &yaml.Node{Kind: yaml.MappingNode}
			for _, entry := range declaration.Entries {
				fields := &yaml.Node{Kind: yaml.MappingNode, Style: yaml.FlowStyle, Content: []*yaml.Node{scalar("title"), scalar(entry.Title)}}
				for _, field := range [][2]string{{"section", entry.Section}, {"state", entry.State}, {"who", entry.Who}, {"link", entry.Link}, {"detail", entry.Detail}} {
					if field[1] != "" {
						fields.Content = append(fields.Content, scalar(field[0]), scalar(field[1]))
					}
				}
				entries.Content = append(entries.Content, scalar(entry.Key), fields)
			}
			parts.Content = append(parts.Content, scalar("entries"), entries)
		}
		types.Content = append(types.Content, scalar(typ), parts)
	}
	return types
}

// TriggerDocument writes a trigger definition as one complete definition file.
func TriggerDocument(id string, body json.RawMessage) ([]byte, error) {
	if !definitions.IsTriggerID(id) {
		return nil, refuseExport()
	}
	var definition yaml.Node
	if err := yaml.Unmarshal(body, &definition); err != nil {
		return nil, err
	}
	if len(definition.Content) != 1 || definition.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("a trigger definition is a JSON object")
	}
	plain(&definition)
	root := envelope("trigger", id)
	root.Content = append(root.Content, scalar("definition"), definition.Content[0])
	return encodeDocument(root)
}

// VariablesDocument writes the variables and the experiments of definitions as
// one variables file, sorted by name.
func VariablesDocument(set VariableSet) ([]byte, error) {
	root := &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{scalar("type"), scalar(VariablesKind)}}
	if len(set.Experiments) > 0 {
		experiments := &yaml.Node{Kind: yaml.MappingNode}
		for _, name := range slices.Sorted(maps.Keys(set.Experiments)) {
			weights := &yaml.Node{Kind: yaml.MappingNode, Style: yaml.FlowStyle}
			for _, arm := range slices.Sorted(maps.Keys(set.Experiments[name])) {
				weights.Content = append(weights.Content, scalar(arm), &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(set.Experiments[name][arm])})
			}
			experiments.Content = append(experiments.Content, scalar(name), weights)
		}
		root.Content = append(root.Content, scalar("experiments"), experiments)
	}
	values := &yaml.Node{Kind: yaml.MappingNode}
	for _, name := range slices.Sorted(maps.Keys(set.Variables)) {
		variable := set.Variables[name]
		if variable.Arms == nil {
			values.Content = append(values.Content, scalar(name), scalar(variable.Value))
			continue
		}
		arms := &yaml.Node{Kind: yaml.MappingNode}
		for _, arm := range slices.Sorted(maps.Keys(variable.Arms)) {
			arms.Content = append(arms.Content, scalar(arm), scalar(variable.Arms[arm]))
		}
		values.Content = append(values.Content, scalar(name),
			&yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{scalar("experiment"), scalar(variable.Experiment), scalar("arms"), arms}})
	}
	if len(values.Content) > 0 {
		root.Content = append(root.Content, scalar("variables"), values)
	}
	return encodeDocument(root)
}

func envelope(kind, id string) *yaml.Node {
	return &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{scalar("type"), scalar(kind), scalar("id"), scalar(id)}}
}

func scalar(value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
}

// encodeDocument writes YAML in the styles of its nodes.
func encodeDocument(root *yaml.Node) ([]byte, error) {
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

// plain gives a node read from JSON the encoder's own styles: strings keep
// their value, multi-line ones become literal blocks.
func plain(node *yaml.Node) {
	node.Style = 0
	for _, child := range node.Content {
		plain(child)
	}
}

// refuseExport refuses the invalid identifier of a draft definition: it could
// leave the export directory or take the files of another definition.
func refuseExport() error {
	return &definitions.Refusal{Faults: []definitions.Fault{{Field: "id", Want: "a valid identifier, which names the exported files", Got: "an invalid identifier"}}}
}
