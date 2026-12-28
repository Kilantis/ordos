package definitions

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/workflow"
)

// PromptPart is one piece of agent instructions: literal text, the name of a
// prompt the workflow or the project declares, or the variable of the
// definitions that holds this name.
type PromptPart struct {
	Text     string
	Name     string
	Variable string
}

// promptWant describes a prompt in a refusal.
const promptWant = "text, {prompt: name} or {prompt: {variable: name}}"

// Prompt is agent instructions written in pieces: a command runs their texts
// in order, separated by a blank line. It is written as text, {prompt: name},
// {prompt: {variable: name}} or a list of these.
type Prompt []PromptPart

// Text is a prompt of one piece of text; empty text is no prompt.
func Text(text string) Prompt {
	if text == "" {
		return nil
	}
	return Prompt{{Text: text}}
}

// Body returns the text of a prompt whose pieces are all text, and whether
// they are.
func (p Prompt) Body() (string, bool) {
	texts := make([]string, 0, len(p))
	for _, part := range p {
		if part.Name != "" || part.Variable != "" {
			return "", false
		}
		texts = append(texts, part.Text)
	}
	return joinPrompt(texts), true
}

// Names lists the names of the prompts the pieces read.
func (p Prompt) Names() []string {
	var names []string
	for _, part := range p {
		if part.Name != "" {
			names = append(names, part.Name)
		}
	}
	return names
}

// Variables lists the variables that choose prompts for the pieces.
func (p Prompt) Variables() []string {
	var names []string
	for _, part := range p {
		if part.Variable != "" {
			names = append(names, part.Variable)
		}
	}
	return names
}

// expand replaces references found in prompts with their text. Unknown
// references remain available for validation, and those an experiment chooses
// until the arm is known.
func (p Prompt) expand(prompts map[string]string, variables map[string]Variable) Prompt {
	if len(p) == 0 {
		return nil
	}
	expanded := make(Prompt, 0, len(p))
	for _, part := range p {
		if chosen, found := variables[part.Variable]; found && part.Variable != "" && chosen.Arms == nil {
			part = PromptPart{Name: chosen.Value}
		}
		if text, found := prompts[part.Name]; found && part.Name != "" {
			part = PromptPart{Text: text}
		}
		expanded = append(expanded, part)
	}
	if body, complete := expanded.Body(); complete {
		return Text(body)
	}
	return expanded
}

// joinPrompt ends each text but the last with exactly one blank line.
func joinPrompt(texts []string) string {
	var joined strings.Builder
	for index, text := range texts {
		if index < len(texts)-1 {
			text = strings.TrimRight(text, "\n") + "\n\n"
		}
		joined.WriteString(text)
	}
	return joined.String()
}

// MarshalJSON writes one piece as itself, and anything else as a list.
func (p Prompt) MarshalJSON() ([]byte, error) {
	if len(p) == 1 {
		return p[0].MarshalJSON()
	}
	parts := []PromptPart(p)
	if parts == nil {
		parts = []PromptPart{}
	}
	return json.Marshal(parts)
}

func (p *Prompt) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) > 0 && data[0] == '[' {
		var parts []PromptPart
		if err := json.Unmarshal(data, &parts); err != nil {
			return err
		}
		*p = parts
		return nil
	}
	var part PromptPart
	if err := json.Unmarshal(data, &part); err != nil {
		return err
	}
	if part == (PromptPart{}) {
		*p = nil
		return nil
	}
	*p = Prompt{part}
	return nil
}

func (p PromptPart) MarshalJSON() ([]byte, error) {
	switch {
	case p.Variable != "":
		return json.Marshal(map[string]map[string]string{"prompt": {"variable": p.Variable}})
	case p.Name != "":
		return json.Marshal(map[string]string{"prompt": p.Name})
	}
	return json.Marshal(p.Text)
}

func (p *PromptPart) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) > 0 && data[0] == '"' {
		*p = PromptPart{}
		return json.Unmarshal(data, &p.Text)
	}
	var reference map[string]json.RawMessage
	if err := json.Unmarshal(data, &reference); err != nil || reference == nil {
		return errors.New("a prompt piece must be " + promptWant)
	}
	raw, found := reference["prompt"]
	if !found || len(reference) != 1 {
		return errors.New("a prompt reference declares only prompt")
	}
	var name string
	if json.Unmarshal(raw, &name) == nil && name != "" {
		*p = PromptPart{Name: name}
		return nil
	}
	var chosen map[string]string
	if json.Unmarshal(raw, &chosen) != nil || len(chosen) != 1 || chosen["variable"] == "" {
		return errors.New("a prompt reference names a prompt, or the {variable: name} that holds this name")
	}
	*p = PromptPart{Variable: chosen["variable"]}
	return nil
}

// promptName is a name starting with a letter, followed by letters, digits
// or hyphens, and an optional extension.
var promptName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]*(\.[A-Za-z0-9]+)?$`)

const promptNameWant = "a name starting with a letter, followed by letters, digits or hyphens, and an optional extension such as .md"

// PromptFile is the file a named prompt is written to in a definitions folder:
// its name, with .md when it has no extension.
func PromptFile(name string) string {
	if path.Ext(name) == "" {
		return name + ".md"
	}
	return name
}

// checkPrompts checks the names and texts of named prompts declared under
// field. Two names written to the same file are refused.
func checkPrompts(refusal *Refusal, field string, prompts map[string]string) {
	files := make(map[string]string, len(prompts))
	for _, name := range slices.Sorted(maps.Keys(prompts)) {
		where := field + "." + shorten(name)
		if !promptName.MatchString(name) {
			refusal.refuse(where, promptNameWant, quote(name))
		} else if other, taken := files[PromptFile(name)]; taken {
			refusal.refuse(where, fmt.Sprintf("a name written to another file than %s", quote(other)), quote(name))
		} else {
			files[PromptFile(name)] = name
		}
		if err := checkPromptText(prompts[name]); err != nil {
			refusal.refuse(where, "valid prompt text", err.Error())
		}
	}
}

// checkPromptText checks the text of a prompt as a command receives it.
func checkPromptText(text string) error {
	return protocol.Prompt{Input: "stdin", Body: text}.Check()
}

// checkPromptReferences refuses empty text, and a reference to a prompt that
// known does not hold, with each value of the variable that chooses it.
func checkPromptReferences(refusal *Refusal, field, want string, prompt Prompt, known map[string]string, variables map[string]Variable) {
	for index, part := range prompt {
		where := field
		if len(prompt) > 1 {
			where = fmt.Sprintf("%s[%d]", field, index)
		}
		names := []string{part.Name}
		switch {
		case part.Variable != "":
			variable, found := variables[part.Variable]
			if !found {
				refusal.refuse(where, "a variable of the definitions", quote(part.Variable))
				continue
			}
			where, names = where+".variable", slices.Sorted(slices.Values(variable.values()))
		case part.Name == "" && strings.TrimSpace(part.Text) == "":
			refusal.refuse(where, promptWant, "empty text")
			continue
		case part.Name == "":
			continue
		}
		for _, name := range names {
			if _, found := known[name]; !found {
				refusal.refuse(where, want, quote(name))
			}
		}
	}
}

// CheckTrialContext checks the project references inherited by a trial.
// Unrelated project prompts may still be unfinished.
func CheckTrialContext(spec workflow.Spec[Job], defs Definitions) error {
	if !receivesContext(spec) {
		return nil
	}
	refusal := &Refusal{}
	checkPromptReferences(refusal, "context", "a prompt of the project", defs.Context, defs.Prompts, defs.Variables)
	return refusal.err()
}

// CheckProjectPrompts checks the prompts and the context of the project
// definitions: the context reads prompts of the project.
func CheckProjectPrompts(defs Definitions) error {
	refusal := &Refusal{}
	checkPrompts(refusal, "prompts", defs.Prompts)
	checkPromptReferences(refusal, "context", "a prompt of the project", defs.Context, defs.Prompts, defs.Variables)
	return refusal.err()
}

// WorkflowPrompts combines project and workflow prompts. Workflow prompts
// override project prompts with the same name.
func WorkflowPrompts(project, workflow map[string]string) map[string]string {
	prompts := make(map[string]string, len(project)+len(workflow))
	maps.Copy(prompts, project)
	maps.Copy(prompts, workflow)
	return prompts
}

// checkArms checks the longest possible command prompt without enumerating
// combinations. Pieces from the same experiment always use the same arm.
func (p Prompt) checkArms(prompts map[string]string, variables map[string]Variable) error {
	sizes := map[string]map[string]int{}
	total := 0
	for i, part := range p {
		size := func(text string) int {
			if i < len(p)-1 {
				return len(strings.TrimRight(text, "\n")) + 2
			}
			return len(text)
		}
		if part.Variable == "" {
			if strings.ContainsRune(part.Text, 0) {
				return errors.New("prompt contains NUL")
			}
			total += size(part.Text)
			continue
		}
		v := variables[part.Variable]
		if sizes[v.Experiment] == nil {
			sizes[v.Experiment] = map[string]int{}
		}
		for arm, name := range v.Arms {
			sizes[v.Experiment][arm] += size(prompts[name])
		}
	}
	for _, arms := range sizes {
		longest := 0
		for _, n := range arms {
			longest = max(longest, n)
		}
		total += longest
	}
	if total > protocol.MaxPromptBytes {
		return fmt.Errorf("prompt with context reaches %d bytes, maximum %d", total, protocol.MaxPromptBytes)
	}
	return nil
}
