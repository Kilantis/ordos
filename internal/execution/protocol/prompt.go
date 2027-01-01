package protocol

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// MaxPromptBytes limits prompt text retained in manifests and attempt snapshots.
const MaxPromptBytes = 65536

// The ways a command receives its instructions.
const (
	PromptOnStdin = "stdin"
	PromptInEnv   = "env"
	// PromptOverACP makes the worker instruct the command through the Agent
	// Client Protocol, on its standard input and output, and collect the
	// conversation.
	PromptOverACP = "acp"
)

// Prompt supplies instructions to one command.
type Prompt struct {
	// Command is the zero-based index in the job's commands.
	Command int    `json:"command" minimum:"0"`
	Input   string `json:"input" enum:"stdin,env,acp"`
	Body    string `json:"body"`
	// Tokens reports the token consumption that an agent sends over ACP.
	Tokens bool `json:"tokens,omitempty"`
}

// CheckPromptInput validates how a command receives its instructions.
func CheckPromptInput(input, command string) error {
	switch input {
	case PromptInEnv:
		return nil
	case PromptOnStdin, PromptOverACP:
		if strings.Contains(command, PromptMarker) {
			return fmt.Errorf("a command with the prompt input %s cannot use %s", input, PromptMarker)
		}
		return nil
	}
	return fmt.Errorf("prompt input must be stdin, env or acp")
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
	if p.Tokens && p.Input != PromptOverACP {
		return fmt.Errorf("token reporting requires ACP input")
	}
	return CheckPromptInput(p.Input, "")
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
		if err := CheckPromptInput(prompt.Input, commands[prompt.Command]); err != nil {
			return fmt.Errorf("command %d: %w", prompt.Command, err)
		}
	}
	return nil
}

// PromptMarker expands to a quoted environment reference, never to prompt text.
const PromptMarker = "{{prompt}}"

// PromptVariable is reserved for commands receiving their prompt through env.
const PromptVariable = "ORDOS_PROMPT"
