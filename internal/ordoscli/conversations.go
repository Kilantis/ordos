package ordoscli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/conversations"
)

func listConversations(ctx context.Context, c *client, out io.Writer, p *parser) error {
	filters := []struct{ flag, parameter, usage string }{
		{"element", "elementType", "type of the element the agent worked on"},
		{"id", "elementId", "identifier of that element (requires --element)"},
		{"run", "run", "run it belongs to"},
		{"job-run", "jobRun", "job run it belongs to"},
		{"source", "source", "acp or upload"},
		{"text", "q", "part of the title, the agent, the step or the job"},
		{"from", "createdAfter", "RFC3339 time to start from, included"},
		{"to", "createdBefore", "RFC3339 time to stop at, excluded"},
	}
	values := make([]*string, len(filters))
	for at, filter := range filters {
		values[at] = p.flags.String(filter.flag, "", filter.usage)
	}
	limit := p.flags.Int("limit", 50, "maximum conversations per page")
	cursor := p.flags.String("cursor", "", "continuation cursor from the previous page")
	if _, err := p.read(0); err != nil {
		return err
	}
	query, repeated := url.Values{"pageSize": {strconv.Itoa(*limit)}}, []string{}
	for at, filter := range filters {
		if *values[at] != "" {
			query.Set(filter.parameter, *values[at])
			repeated = append(repeated, showFlag(filter.flag, *values[at]))
		}
	}
	if query.Has("elementId") && !query.Has("elementType") {
		return &mistyped{err: errors.New("--id requires --element")}
	}
	setQueryValue(query, "pageToken", *cursor)
	var page struct {
		Items         []conversations.Conversation `json:"items"`
		NextPageToken string                       `json:"nextPageToken"`
	}
	if err := c.call(ctx, http.MethodGet, []string{"conversations"}, query, nil, &page); err != nil {
		return err
	}
	rows := make([][]string, 0, len(page.Items))
	for _, item := range page.Items {
		rows = append(rows, []string{item.ID, item.Title, showElement(api.Element{Type: item.ElementType, ID: item.ElementID}), item.Agent, item.RunID, item.Job,
			strconv.FormatInt(item.Messages, 10), showEnd(item), showTime(item.CreatedAt)})
	}
	if err := writeTable(out, []string{"ID", "TITLE", "ELEMENT", "AGENT", "RUN", "JOB", "MESSAGES", "STATE", "CREATED"}, rows); err != nil {
		return err
	}
	return writeNext(out, strings.Join(repeated, " "), page.NextPageToken)
}

// showEnd tells whether a conversation goes on and why it stopped.
func showEnd(c conversations.Conversation) string {
	switch {
	case !c.Closed:
		return "open"
	case c.StopReason != "":
		return c.StopReason
	case c.Source == conversations.ACP:
		return "interrupted"
	}
	return "closed"
}

func readConversation(ctx context.Context, c *client, out io.Writer, p *parser) error {
	follow := p.flags.Bool("follow", false, "wait for new messages until the conversation ends")
	asJSON := p.flags.Bool("json", false, "print one message per line as JSON, which upload accepts")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	at := []string{"conversations", named[0]}
	var about conversations.Conversation
	if err := c.call(ctx, http.MethodGet, at, nil, nil, &about); err != nil {
		return err
	}
	if !*asJSON {
		if err := writeConversation(out, about); err != nil {
			return err
		}
	}
	lines := json.NewEncoder(out)
	lines.SetEscapeHTML(false)
	for after := int64(0); ; {
		var page struct {
			Items  []conversations.Numbered `json:"items"`
			Next   int64                    `json:"next"`
			Closed bool                     `json:"closed"`
		}
		if err := c.call(ctx, http.MethodGet, append(at, "messages"), url.Values{"after": {strconv.FormatInt(after, 10)}}, nil, &page); err != nil {
			return err
		}
		for _, message := range page.Items {
			if *asJSON {
				err = lines.Encode(message.Message)
			} else {
				err = writeMessage(out, message.Message)
			}
			if err != nil {
				return err
			}
		}
		if len(page.Items) > 0 {
			after = page.Next
			continue
		}
		if page.Closed || !*follow {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(logPollInterval):
		}
	}
	if *asJSON {
		return nil
	}
	if *follow {
		if err := c.call(ctx, http.MethodGet, at, nil, nil, &about); err != nil {
			return err
		}
	}
	if about.Truncated {
		return writeLine(out, "\n! messages were left out: the conversation reached the size the project keeps")
	}
	return nil
}

func writeConversation(out io.Writer, about conversations.Conversation) error {
	return writeFields(out, []field{
		{"conversation", about.ID},
		{"title", about.Title},
		{"agent", about.Agent},
		{"author", about.Author},
		{"element", showElement(api.Element{Type: about.ElementType, ID: about.ElementID})},
		{"run", about.RunID},
		{"workflow", about.Workflow},
		{"step", about.Step},
		{"job", about.Job},
		{"job run", about.JobRunID},
		{"state", showEnd(about)},
		{"created", showTime(about.CreatedAt)},
		{"messages", strconv.FormatInt(about.Messages, 10)},
	})
}

func writeMessage(out io.Writer, message conversations.Message) error {
	heading, text := string(message.Role), message.Text
	if tool := message.Tool; tool != nil {
		heading += ": " + tool.Title
		if tool.Status != "" {
			heading += " (" + tool.Status + ")"
		}
		var parts []string
		for _, part := range []struct{ name, text string }{{"input", tool.Input}, {"output", tool.Output}} {
			if part.text != "" {
				parts = append(parts, part.name+":\n"+part.text)
			}
		}
		text = strings.Join(parts, "\n")
	}
	heading = "\n# " + oneLine(heading)
	if !message.At.IsZero() {
		heading += "  " + showTime(message.At)
	}
	if text != "" {
		heading += "\n" + printable(strings.TrimRight(text, "\n"))
	}
	if message.Truncated {
		heading += "\n! the end of this message was left out"
	}
	return writeLine(out, heading)
}

// printable renders terminal control bytes visibly, except the ends of lines
// and tabs.
func printable(text string) string {
	var shown strings.Builder
	for _, char := range strings.ReplaceAll(text, "\r\n", "\n") {
		if unicode.IsControl(char) && char != '\n' && char != '\t' {
			quoted := strconv.QuoteRune(char)
			shown.WriteString(quoted[1 : len(quoted)-1])
		} else {
			shown.WriteRune(char)
		}
	}
	return shown.String()
}

// maxConversationBytes bounds the file read. The server has its own limit.
const maxConversationBytes = 100 << 20

func uploadConversation(ctx context.Context, c *client, out io.Writer, p *parser) error {
	var request api.NewConversation
	p.flags.StringVar(&request.Title, "title", "", "title of the conversation (required)")
	p.flags.StringVar(&request.Agent, "agent", "", "name and version of the agent")
	p.flags.StringVar(&request.RunID, "run", "", "run to attach it to; a job uses its own run by default")
	p.flags.StringVar(&request.ElementType, "element", "", "type of the element to attach it to")
	p.flags.StringVar(&request.ElementID, "id", "", "identifier of that element")
	format := p.flags.String("format", "", "messages or text, instead of what the name of the file says")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	if request.Title == "" {
		return &mistyped{err: errors.New("--title is required")}
	}
	if *format == "" {
		switch strings.ToLower(filepath.Ext(named[0])) {
		case ".json", ".jsonl", ".ndjson":
			*format = "messages"
		default:
			*format = "text"
		}
	}
	var content []byte
	if named[0] == "-" {
		content, err = readAtMost(os.Stdin, "standard input", maxConversationBytes)
	} else {
		content, err = readLimited(named[0], maxConversationBytes)
	}
	if err != nil {
		return err
	}
	switch *format {
	case "messages":
		if request.Messages, err = parseMessages(content); err != nil {
			return fmt.Errorf("messages of %s: %w", named[0], err)
		}
	case "text":
		if !utf8.Valid(content) {
			return fmt.Errorf("%s is not UTF-8 text", named[0])
		}
		request.Messages = textMessages(string(content))
	default:
		return &mistyped{err: errors.New("--format must be messages or text")}
	}
	if len(request.Messages) == 0 {
		return fmt.Errorf("%s holds no message", named[0])
	}
	var stored conversations.Conversation
	if err := c.call(ctx, http.MethodPost, []string{"conversations"}, nil, request, &stored); err != nil {
		return err
	}
	return writeConversation(out, stored)
}

// parseMessages reads messages, lists of messages and objects with messages,
// one after the other.
func parseMessages(content []byte) ([]conversations.Message, error) {
	var messages []conversations.Message
	values := json.NewDecoder(bytes.NewReader(content))
	for {
		var value json.RawMessage
		if err := values.Decode(&value); errors.Is(err, io.EOF) {
			return messages, nil
		} else if err != nil {
			return nil, err
		}
		read, err := parseValue(value)
		if err != nil {
			return nil, fmt.Errorf("after message %d: %w", len(messages), err)
		}
		messages = append(messages, read...)
	}
}

func parseValue(value json.RawMessage) ([]conversations.Message, error) {
	if value[0] != '[' {
		var whole struct{ Messages json.RawMessage }
		if err := json.Unmarshal(value, &whole); err != nil {
			return nil, err
		}
		if whole.Messages == nil {
			value = slices.Concat([]byte("["), value, []byte("]"))
		} else {
			value = whole.Messages
		}
	}
	var messages []conversations.Message
	decoder := json.NewDecoder(bytes.NewReader(value))
	decoder.DisallowUnknownFields()
	return messages, decoder.Decode(&messages)
}

// textMessages makes messages of the agent from a text, as few as their size
// allows.
func textMessages(text string) []conversations.Message {
	var messages []conversations.Message
	for text != "" {
		part := conversations.Cut(text, conversations.MaxTextBytes)
		messages = append(messages, conversations.Message{Role: conversations.Agent, Text: part})
		text = text[len(part):]
	}
	return messages
}
