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
)

// PromptPart is one piece of agent instructions: literal text, or the name of
// a prompt the workflow or the project declares.
type PromptPart struct {
	Text string
	Name string
}

// Prompt is agent instructions written in pieces: a command runs their texts
// in order, separated by a blank line. It is written as text, {prompt: name}
// or a list of these.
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
		if part.Name != "" {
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

// expand replaces references found in prompts with their text. Unresolved
// references remain available for validation.
func (p Prompt) expand(prompts map[string]string) Prompt {
	if len(p) == 0 {
		return nil
	}
	expanded := make(Prompt, 0, len(p))
	for _, part := range p {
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

// MarshalJSON writes one piece of text as text, one named piece as
// {prompt: name}, and anything else as a list.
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
	if p.Name != "" {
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
		return errors.New("a prompt piece must be text or {prompt: name}")
	}
	raw, found := reference["prompt"]
	if !found || len(reference) != 1 {
		return errors.New("a prompt reference declares only prompt: name")
	}
	var name string
	if err := json.Unmarshal(raw, &name); err != nil || name == "" {
		return errors.New("a prompt reference names a prompt")
	}
	*p = PromptPart{Name: name}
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

// checkPromptReferences rejects empty text and unknown prompt names.
func checkPromptReferences(refusal *Refusal, field string, prompt Prompt, known map[string]string) {
	for index, part := range prompt {
		where := field
		if len(prompt) > 1 {
			where = fmt.Sprintf("%s[%d]", field, index)
		}
		switch {
		case part.Name != "":
			if _, found := known[part.Name]; !found {
				refusal.refuse(where, "a prompt of the workflow or of the project", quote(part.Name))
			}
		case strings.TrimSpace(part.Text) == "":
			refusal.refuse(where, "text or {prompt: name}", "empty text")
		}
	}
}

// CheckProjectPrompts checks the prompts and the context of the project
// definitions: the context reads prompts of the project.
func CheckProjectPrompts(prompts map[string]string, context Prompt) error {
	refusal := &Refusal{}
	checkPrompts(refusal, "prompts", prompts)
	for index, part := range context {
		where := fmt.Sprintf("context[%d]", index)
		switch {
		case part.Name != "":
			if _, found := prompts[part.Name]; !found {
				refusal.refuse(where, "a prompt of the project", quote(part.Name))
			}
		case strings.TrimSpace(part.Text) == "":
			refusal.refuse(where, "text or {prompt: name}", "empty text")
		}
	}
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
