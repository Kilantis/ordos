// Package conversations is the model of what an agent said, thought and did
// while it worked. Storing conversations belongs to the store subpackage, and
// collecting them to the worker.
package conversations

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	ErrInvalid  = errors.New("invalid conversation")
	ErrNotFound = errors.New("no such conversation")
	// ErrClosed refuses messages to a conversation that has ended.
	ErrClosed = errors.New("the conversation has ended")
	// ErrTooLarge refuses a conversation larger than the project keeps.
	ErrTooLarge = errors.New("the conversation is larger than the project keeps")
)

// Role is who a message comes from.
type Role string

const (
	User    Role = "user"
	Agent   Role = "agent"
	Thought Role = "thought"
	Tool    Role = "tool"
)

// Message is one message, or one call of a tool.
type Message struct {
	At        time.Time `json:"at,omitzero" doc:"When the message began."`
	Role      Role      `json:"role" enum:"user,agent,thought,tool" doc:"user instructs the agent, agent is its answer, thought its reasoning and tool a call it made."`
	Text      string    `json:"text,omitempty" doc:"Markdown."`
	Tool      *ToolCall `json:"tool,omitempty" doc:"The call, with the role tool."`
	Truncated bool      `json:"truncated,omitempty" doc:"Whether the end of a text was left out for its size."`
}

// ToolCall is one use of a tool, with its result.
type ToolCall struct {
	Title  string `json:"title" minLength:"1" doc:"What the call does."`
	Kind   string `json:"kind,omitempty" doc:"Category the agent gave, such as read, edit, search or execute."`
	Status string `json:"status,omitempty" doc:"State the agent gave last, such as completed or failed."`
	Input  string `json:"input,omitempty" doc:"Parameters of the call. JSON when they are structured."`
	Output string `json:"output,omitempty"`
}

// Numbered is a stored message. Numbers start at one and have no gap.
type Numbered struct {
	Number int64 `json:"number"`
	Message
}

const (
	// MaxTextBytes bounds each text of a message.
	MaxTextBytes = 128 << 10
	// MaxBatchBytes and MaxBatchMessages say when a worker sends a batch. The
	// message that crosses the limit is part of it.
	MaxBatchBytes    = 256 << 10
	MaxBatchMessages = 100
	// MaxRequestBytes bounds the JSON of a batch, whose escapes can take six
	// times the size of the texts.
	MaxRequestBytes = 4 << 20

	maxNameBytes = 200
)

// Size counts the texts of the message.
func (m Message) Size() int64 {
	size := len(m.Text)
	if m.Tool != nil {
		size += len(m.Tool.Title) + len(m.Tool.Kind) + len(m.Tool.Status) + len(m.Tool.Input) + len(m.Tool.Output)
	}
	return int64(size)
}

func (m Message) Check() error {
	switch m.Role {
	case User, Agent, Thought:
		if m.Tool != nil {
			return fmt.Errorf("a message with the role %s has no tool: %w", m.Role, ErrInvalid)
		}
		if m.Text == "" {
			return fmt.Errorf("a message with the role %s needs a text: %w", m.Role, ErrInvalid)
		}
	case Tool:
		if m.Tool == nil || m.Text != "" {
			return fmt.Errorf("a message with the role tool has a tool and no text: %w", ErrInvalid)
		}
		if err := checkName("tool.title", m.Tool.Title, true); err != nil {
			return err
		}
		for name, value := range map[string]string{"tool.kind": m.Tool.Kind, "tool.status": m.Tool.Status} {
			if err := checkName(name, value, false); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("role must be user, agent, thought or tool: %w", ErrInvalid)
	}
	texts := map[string]string{"text": m.Text}
	if m.Tool != nil {
		texts["tool.input"], texts["tool.output"] = m.Tool.Input, m.Tool.Output
	}
	for name, text := range texts {
		if len(text) > MaxTextBytes || !utf8.ValidString(text) {
			return fmt.Errorf("%s must contain at most %d bytes of UTF-8: %w", name, MaxTextBytes, ErrInvalid)
		}
	}
	return nil
}

func checkName(field, value string, required bool) error {
	if required && strings.TrimSpace(value) == "" {
		return fmt.Errorf("%s must not be empty: %w", field, ErrInvalid)
	}
	if len(value) > maxNameBytes || !utf8.ValidString(value) || strings.ContainsFunc(value, unicode.IsControl) {
		return fmt.Errorf("%s must contain at most %d bytes of UTF-8 without control characters: %w", field, maxNameBytes, ErrInvalid)
	}
	return nil
}

// Name makes a title or an agent's name acceptable: on one line, and cut to the
// size of a name.
func Name(text string) string {
	text = strings.Join(strings.FieldsFunc(strings.ToValidUTF8(text, "\ufffd"), func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }), " ")
	return Cut(text, maxNameBytes)
}

// Cut shortens a text to at most limit bytes, between two characters.
func Cut(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit]
}

// Batch is what a worker sends of the conversation of one command. Sending
// messages again is harmless: their numbers tell which ones are new.
type Batch struct {
	Command    int       `json:"command" minimum:"0" doc:"Index of the command in the job."`
	Agent      string    `json:"agent,omitempty" doc:"Name and version the agent gave."`
	Title      string    `json:"title,omitempty" doc:"Latest title the agent gave."`
	First      int64     `json:"first" minimum:"1" doc:"Number of the first message. The first message of a conversation has the number 1."`
	Messages   []Message `json:"messages" nullable:"false"`
	StopReason string    `json:"stopReason,omitempty" doc:"Why the agent stopped, which ends the conversation."`
}

func (b Batch) Check() error {
	if b.Command < 0 || b.First < 1 {
		return fmt.Errorf("command must not be negative and first must be positive: %w", ErrInvalid)
	}
	for name, value := range map[string]string{"agent": b.Agent, "title": b.Title, "stopReason": b.StopReason} {
		if err := checkName(name, value, false); err != nil {
			return err
		}
	}
	return checkMessages(b.Messages)
}

func checkMessages(messages []Message) error {
	for at, message := range messages {
		if err := message.Check(); err != nil {
			return fmt.Errorf("messages[%d]: %w", at, err)
		}
	}
	return nil
}

// Source is how a conversation reached ordos.
type Source string

const (
	// ACP conversations come from a worker that instructs an agent through the
	// Agent Client Protocol.
	ACP    Source = "acp"
	Upload Source = "upload"
)

// Conversation describes a stored conversation without its messages.
type Conversation struct {
	ID          string    `json:"id"`
	Source      Source    `json:"source" enum:"acp,upload" doc:"acp was collected by a worker while the agent worked, upload was sent by a caller of the API."`
	Title       string    `json:"title,omitempty"`
	Agent       string    `json:"agent,omitempty" doc:"Name and version of the agent."`
	Author      string    `json:"author" doc:"Who added it, written as in a role assignment."`
	ElementType string    `json:"elementType"`
	ElementID   string    `json:"elementId"`
	RunID       string    `json:"runId,omitempty"`
	Workflow    string    `json:"workflow,omitempty"`
	Step        string    `json:"step,omitempty"`
	Job         string    `json:"job,omitempty"`
	JobRunID    string    `json:"jobRunId,omitempty"`
	Command     *int      `json:"command,omitempty" doc:"Index in the job of the command whose agent it is."`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt" doc:"When the last message arrived."`
	Messages    int64     `json:"messages" doc:"Number of messages."`
	Bytes       int64     `json:"bytes" doc:"Size of the texts of the messages."`
	Closed      bool      `json:"closed" doc:"Whether no message will follow."`
	StopReason  string    `json:"stopReason,omitempty" doc:"Why the agent stopped, such as end_turn or max_tokens. A closed one that a worker collected was interrupted when it has none."`
	Truncated   bool      `json:"truncated" doc:"Whether messages were left out because the conversation reached the size the project keeps."`
}

// CheckUpload validates what a caller sends.
func (c Conversation) CheckUpload(messages []Message) error {
	if err := checkName("title", c.Title, true); err != nil {
		return err
	}
	if err := checkName("agent", c.Agent, false); err != nil {
		return err
	}
	if len(messages) == 0 {
		return fmt.Errorf("messages must not be empty: %w", ErrInvalid)
	}
	return checkMessages(messages)
}
