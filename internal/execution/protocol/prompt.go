package protocol

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// MaxPromptBytes limits prompt text retained in manifests and attempt snapshots.
const MaxPromptBytes = 65536

// Prompt supplies instructions to one command through stdin or the environment.
type Prompt struct {
	// Command is the zero-based index in the job's commands.
	Command int    `json:"command" minimum:"0"`
	Input   string `json:"input" enum:"stdin,env"`
	Body    string `json:"body"`
}

// Check validates the command index, transport and prompt text.
func (p Prompt) Check() error {
	if p.Command < 0 {
		return fmt.Errorf("prompt command must be zero or above, got %d", p.Command)
	}
	if strings.TrimSpace(p.Body) == "" || len(p.Body) > MaxPromptBytes ||
		!utf8.ValidString(p.Body) || strings.ContainsRune(p.Body, 0) {
		return fmt.Errorf("prompt body must contain 1 to %d UTF-8 bytes without NUL", MaxPromptBytes)
	}
	if p.Input != "stdin" && p.Input != "env" {
		return fmt.Errorf("prompt input must be stdin or env")
	}
	return nil
}

// CheckPrompts validates prompt assignments and rejects duplicate command indices.
func CheckPrompts(prompts []Prompt, commands []string) error {
	given := make(map[int]bool, len(prompts))
	for _, prompt := range prompts {
		if err := prompt.Check(); err != nil {
			return err
		}
		if prompt.Command >= len(commands) {
			return fmt.Errorf("prompt names command %d of %d", prompt.Command, len(commands))
		}
		if given[prompt.Command] {
			return fmt.Errorf("command %d is given two prompts", prompt.Command)
		}
		given[prompt.Command] = true
		if prompt.Input == "stdin" && strings.Contains(commands[prompt.Command], PromptMarker) {
			return fmt.Errorf("command %d reads its prompt on standard input and cannot use %s",
				prompt.Command, PromptMarker)
		}
	}
	return nil
}

// PromptMarker expands to a quoted environment reference, never to prompt text.
const PromptMarker = "{{prompt}}"

// PromptVariable is reserved for commands receiving their prompt through env.
const PromptVariable = "ORDOS_PROMPT"
