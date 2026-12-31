// Package acp is the client side of one prompt turn over version 1 of the
// Agent Client Protocol: it opens a session, sends the prompt, grants what the
// agent asks and turns what it reports into messages. The caller moves the
// lines between the turn and the agent.
package acp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/conversations"
)

const (
	protocolVersion = 1
	// EndTurn is the stop reason of an agent that finished its work.
	EndTurn = "end_turn"

	jsonRPC        = "2.0"
	methodNotFound = -32601
)

// ErrUnanswered says that the agent ended before it answered the prompt.
var ErrUnanswered = errors.New("the agent ended before it answered the prompt")

// Options describe a turn. The functions are called in the order of the lines,
// from Start, Receive and End.
type Options struct {
	// Directory is the absolute path the agent works in.
	Directory string
	Prompt    string
	// Send takes a line for the agent, with its newline.
	Send func([]byte)
	// Say receives the agent's answer as it is written.
	Say func(string)
	// Message receives each message once it is complete.
	Message func(conversations.Message)
	// Agent and Title receive the names the agent gives itself and the session.
	Agent, Title func(string)
	// Mask hides the secrets in the text of messages, and MaskedBytes is the
	// size of the longest one.
	Mask        func(string) string
	MaskedBytes int
	// Tokens asks the agent for its token consumption.
	Tokens bool
}

// Turn is one prompt and all that the agent does until it answers it. Its
// methods must not be called at the same time.
type Turn struct {
	options  Options
	stage    stage
	session  string
	answered chan struct{}
	stop     string
	failure  error
	// open is the message the agent is writing.
	open *text
	// calls are the tool calls that have not ended, in the order they began.
	calls  []*call
	tokens tokens
}

// stage is the request whose answer the turn waits for. Its value is the ID of
// the request.
type stage int

const (
	initializing stage = iota + 1
	opening
	prompting
	over
)

// text is a message under construction.
type text struct {
	conversations.Message
	id      string
	content bounded
}

// call is what the agent said last of a tool call.
type call struct {
	at     time.Time
	id     string
	update toolUpdate
}

type envelope struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// Start sends the first request.
func Start(options Options) *Turn {
	t := &Turn{options: options, stage: initializing, answered: make(chan struct{}), tokens: tokens{calls: split{}, unnamed: split{}, models: split{}}}
	capabilities := map[string]any{}
	if options.Tokens {
		// An agent sends its tokens only to a client that says it takes them.
		capabilities["session"] = map[string]any{"tokenUsage": map[string]any{}}
	}
	t.message(conversations.Message{At: time.Now().UTC(), Role: conversations.User, Text: options.Prompt}, false)
	t.request("initialize", map[string]any{
		"protocolVersion":    protocolVersion,
		"clientCapabilities": capabilities,
		"clientInfo":         map[string]any{"name": "ordos", "title": "ordos", "version": "1"},
	})
	return t
}

// Answered is closed when the turn is over, whatever its result.
func (t *Turn) Answered() <-chan struct{} { return t.answered }

// Result returns why the agent stopped, or why the turn failed.
func (t *Turn) Result() (stopReason string, err error) {
	if t.stage != over {
		return "", ErrUnanswered
	}
	return t.stop, t.failure
}

// End completes the messages that were under way. A tool call that has not ended
// shows what the agent was doing when it stopped.
func (t *Turn) End() {
	t.closeText()
	for _, unfinished := range t.calls {
		t.emit(unfinished)
	}
	t.calls = nil
}

func (t *Turn) finish(stopReason string, err error) {
	if t.stage != over {
		t.stage, t.stop, t.failure = over, stopReason, err
		close(t.answered)
	}
}

func (t *Turn) request(method string, params any) {
	t.send(map[string]any{"jsonrpc": jsonRPC, "id": int(t.stage), "method": method, "params": params})
}

func (t *Turn) send(message any) {
	line, err := json.Marshal(message)
	if err != nil {
		t.finish("", fmt.Errorf("encode a message for the agent: %w", err))
		return
	}
	t.options.Send(append(line, '\n'))
}

// Receive handles a line of the agent. It returns false for one that is not a
// message of the protocol.
func (t *Turn) Receive(line []byte) bool {
	var received envelope
	if json.Unmarshal(line, &received) != nil || received.Method == "" && len(received.ID) == 0 {
		return false
	}
	switch {
	case received.Method == "":
		t.answer(received)
	case received.Method == "session/update":
		t.update(received.Params)
	case len(received.ID) > 0:
		t.serve(received)
	}
	return true
}

// answer advances the turn with the answer to the pending request.
func (t *Turn) answer(received envelope) {
	var id int
	if json.Unmarshal(received.ID, &id) != nil || t.stage == over || id != int(t.stage) {
		return
	}
	if received.Error != nil {
		t.finish("", fmt.Errorf("the agent refused: %s", t.errorText(received.Error)))
		return
	}
	var err error
	switch t.stage {
	case initializing:
		var result struct {
			ProtocolVersion int `json:"protocolVersion"`
			AgentInfo       struct {
				Name    string `json:"name"`
				Title   string `json:"title"`
				Version string `json:"version"`
			} `json:"agentInfo"`
		}
		if err = json.Unmarshal(received.Result, &result); err != nil {
			break
		}
		if result.ProtocolVersion != protocolVersion {
			t.finish("", fmt.Errorf("the agent uses version %d of the Agent Client Protocol, want version %d", result.ProtocolVersion, protocolVersion))
			return
		}
		name := result.AgentInfo.Title
		if name == "" {
			name = result.AgentInfo.Name
		}
		if name = t.name(name + " " + result.AgentInfo.Version); name != "" {
			t.options.Agent(name)
		}
		t.stage = opening
		t.request("session/new", map[string]any{"cwd": t.options.Directory, "mcpServers": []any{}})
	case opening:
		var result struct {
			SessionID string   `json:"sessionId"`
			Options   []option `json:"configOptions"`
		}
		if err = json.Unmarshal(received.Result, &result); err != nil {
			break
		}
		if t.session = result.SessionID; t.session == "" {
			t.finish("", errors.New("the agent opened a session without an ID"))
			return
		}
		t.selectModel(result.Options)
		t.stage = prompting
		t.request("session/prompt", map[string]any{"sessionId": t.session, "prompt": []any{map[string]any{"type": "text", "text": t.options.Prompt}}})
	case prompting:
		var result struct {
			StopReason string `json:"stopReason"`
		}
		if err = json.Unmarshal(received.Result, &result); err != nil {
			break
		}
		// Hiding a secret must not change how the turn ended.
		if result.StopReason == EndTurn {
			t.finish(EndTurn, nil)
			return
		}
		reason := t.name(result.StopReason)
		if reason == "" {
			t.finish("", errors.New("the agent stopped without a reason"))
			return
		}
		t.finish(reason, nil)
	}
	if err != nil {
		t.finish("", fmt.Errorf("read the agent's answer: %w", err))
	}
}

func (t *Turn) errorText(e *rpcError) string {
	message := e.Message
	if len(e.Data) > 0 && string(e.Data) != "null" {
		message += ": " + t.raw(e.Data, "")
	}
	return fmt.Sprintf("%s (code %d)", t.options.Mask(message), e.Code)
}

// serve answers a request of the agent. The job's container limits what the
// agent can do, so ordos grants every permission it asks for. It offers no
// other service.
func (t *Turn) serve(received envelope) {
	if received.Method != "session/request_permission" {
		t.send(map[string]any{"jsonrpc": jsonRPC, "id": received.ID, "error": rpcError{Code: methodNotFound, Message: "ordos does not offer " + received.Method}})
		return
	}
	var params struct {
		Options []struct {
			ID   string `json:"optionId"`
			Kind string `json:"kind"`
		} `json:"options"`
	}
	outcome := map[string]any{"outcome": "cancelled"}
	if json.Unmarshal(received.Params, &params) == nil {
	search:
		for _, kind := range []string{"allow_once", "allow_always"} {
			for _, option := range params.Options {
				if option.Kind == kind {
					outcome = map[string]any{"outcome": "selected", "optionId": option.ID}
					break search
				}
			}
		}
	}
	t.send(map[string]any{"jsonrpc": jsonRPC, "id": received.ID, "result": map[string]any{"outcome": outcome}})
}

type block struct {
	Type     string `json:"type"`
	Text     string `json:"text"`
	URI      string `json:"uri"`
	MimeType string `json:"mimeType"`
	Resource struct {
		URI  string `json:"uri"`
		Text string `json:"text"`
	} `json:"resource"`
}

func (b block) text() string {
	switch b.Type {
	case "text":
		return b.Text
	case "resource_link":
		return b.URI
	case "resource":
		if b.Resource.Text != "" {
			return b.Resource.Text
		}
		return b.Resource.URI
	}
	return "[" + strings.TrimSpace(b.Type+" "+b.MimeType) + "]"
}

// toolUpdate holds the fields of a tool call. A nil field was not sent.
type toolUpdate struct {
	Title     *string         `json:"title"`
	Kind      *string         `json:"kind"`
	Status    *string         `json:"status"`
	Content   *[]toolContent  `json:"content"`
	RawInput  json.RawMessage `json:"rawInput"`
	RawOutput json.RawMessage `json:"rawOutput"`
}

type toolContent struct {
	Type    string `json:"type"`
	Content block  `json:"content"`
	Path    string `json:"path"`
	OldText string `json:"oldText"`
	NewText string `json:"newText"`
}

func (t *Turn) update(params json.RawMessage) {
	var received struct {
		SessionID string          `json:"sessionId"`
		Update    json.RawMessage `json:"update"`
	}
	if json.Unmarshal(params, &received) != nil {
		return
	}
	var update struct {
		Kind      string `json:"sessionUpdate"`
		MessageID string `json:"messageId"`
		CallID    string `json:"toolCallId"`
	}
	if json.Unmarshal(received.Update, &update) != nil {
		return
	}
	// A subagent's calls come with its own session. The total of the session
	// already includes them.
	if update.Kind == "token_usage" {
		t.addCall(received.SessionID, received.Update)
	}
	if received.SessionID != t.session {
		return
	}
	switch update.Kind {
	case "usage_update":
		t.setTotal(received.Update)
	case "config_option_update":
		var settings struct {
			Options []option `json:"configOptions"`
		}
		if json.Unmarshal(received.Update, &settings) == nil {
			t.selectModel(settings.Options)
		}
	case "agent_message_chunk", "agent_thought_chunk":
		var chunk struct {
			Content block `json:"content"`
		}
		if json.Unmarshal(received.Update, &chunk) != nil {
			return
		}
		role := conversations.Agent
		if update.Kind == "agent_thought_chunk" {
			role = conversations.Thought
		}
		t.write(role, update.MessageID, chunk.Content.text())
	case "tool_call", "tool_call_update":
		var fields toolUpdate
		if json.Unmarshal(received.Update, &fields) == nil {
			t.closeText()
			t.track(update.CallID, fields)
		}
	case "session_info_update":
		var info struct {
			Title string `json:"title"`
		}
		if json.Unmarshal(received.Update, &info) == nil && strings.TrimSpace(info.Title) != "" {
			t.options.Title(t.name(info.Title))
		}
	}
}

// write adds a chunk to the open message, or to a new one when the role or the
// ID changes.
func (t *Turn) write(role conversations.Role, id, chunk string) {
	if chunk == "" {
		return
	}
	if t.open != nil && (t.open.Role != role || t.open.id != id) {
		t.closeText()
	}
	if t.open == nil {
		t.open = &text{Message: conversations.Message{At: time.Now().UTC(), Role: role}, id: id, content: bounded{limit: conversations.MaxTextBytes + t.options.MaskedBytes}}
	}
	t.open.content.add(chunk)
	if role == conversations.Agent {
		t.options.Say(chunk)
	}
}

func (t *Turn) closeText() {
	if t.open == nil {
		return
	}
	closed := t.open
	t.open = nil
	closed.Text = closed.content.text.String()
	if closed.Role == conversations.Agent {
		if !strings.HasSuffix(closed.Text, "\n") || closed.content.cut {
			t.options.Say("\n")
		}
	}
	t.message(closed.Message, closed.content.cut)
}

// bounded keeps the beginning of a text.
type bounded struct {
	text  strings.Builder
	limit int
	cut   bool
}

func (b *bounded) add(more string) {
	if b.cut {
		return
	}
	if room := b.limit - b.text.Len(); len(more) > room {
		more, b.cut = conversations.Cut(more, max(room, 0)), true
	}
	b.text.WriteString(more)
}

func ended(status string) bool { return status == "completed" || status == "failed" }

// track merges an update into its tool call, which becomes a message when it
// ends.
func (t *Turn) track(id string, fields toolUpdate) {
	at := slices.IndexFunc(t.calls, func(one *call) bool { return one.id == id })
	if at < 0 {
		t.calls = append(t.calls, &call{at: time.Now().UTC(), id: id})
		at = len(t.calls) - 1
	}
	current := t.calls[at]
	for _, field := range []struct{ to, from **string }{
		{&current.update.Title, &fields.Title}, {&current.update.Kind, &fields.Kind}, {&current.update.Status, &fields.Status},
	} {
		if *field.from != nil {
			*field.to = *field.from
		}
	}
	if fields.Content != nil {
		current.update.Content = fields.Content
	}
	if len(fields.RawInput) > 0 {
		current.update.RawInput = fields.RawInput
	}
	if len(fields.RawOutput) > 0 {
		current.update.RawOutput = fields.RawOutput
	}
	if current.update.Status != nil && ended(*current.update.Status) {
		t.calls = slices.Delete(t.calls, at, at+1)
		t.emit(current)
	}
}

func valueOf(field *string) string {
	if field == nil {
		return ""
	}
	return *field
}

func (t *Turn) emit(done *call) {
	tool := conversations.ToolCall{Title: t.name(valueOf(done.update.Title)), Kind: t.name(valueOf(done.update.Kind)), Status: t.name(valueOf(done.update.Status)), Input: t.raw(done.update.RawInput, "  ")}
	if tool.Title == "" {
		tool.Title = "tool call"
	}
	var contents []toolContent
	if done.update.Content != nil {
		contents = *done.update.Content
	}
	var parts []string
	for _, content := range contents {
		switch content.Type {
		case "content":
			parts = append(parts, content.Content.text())
		case "diff":
			parts = append(parts, difference(content.Path, content.OldText, content.NewText))
		}
	}
	if tool.Output = strings.Join(parts, "\n"); tool.Output == "" {
		tool.Output = t.raw(done.update.RawOutput, "  ")
	}
	t.message(conversations.Message{At: done.at, Role: conversations.Tool, Tool: &tool}, false)
}

// difference shows the lines a change replaced, without the ones that are the
// same before and after them.
func difference(path, before, after string) string {
	old, fresh := strings.Split(before, "\n"), strings.Split(after, "\n")
	for len(old) > 0 && len(fresh) > 0 && old[0] == fresh[0] {
		old, fresh = old[1:], fresh[1:]
	}
	for len(old) > 0 && len(fresh) > 0 && old[len(old)-1] == fresh[len(fresh)-1] {
		old, fresh = old[:len(old)-1], fresh[:len(fresh)-1]
	}
	var shown strings.Builder
	shown.WriteString(path)
	for _, line := range old {
		if before != "" {
			shown.WriteString("\n-" + line)
		}
	}
	for _, line := range fresh {
		shown.WriteString("\n+" + line)
	}
	return shown.String()
}

// raw shows a value: a string as it is, and anything else as JSON. Secrets are
// hidden before the encoding escapes them.
func (t *Turn) raw(value json.RawMessage, indent string) string {
	if len(value) == 0 {
		return ""
	}
	decoder := json.NewDecoder(bytes.NewReader(value))
	decoder.UseNumber()
	var decoded any
	if decoder.Decode(&decoded) != nil || decoded == nil {
		return ""
	}
	if text, ok := decoded.(string); ok {
		return text
	}
	var shown bytes.Buffer
	encoder := json.NewEncoder(&shown)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", indent)
	if encoder.Encode(t.masked(decoded)) != nil {
		return ""
	}
	return strings.TrimSuffix(shown.String(), "\n")
}

func (t *Turn) masked(value any) any {
	switch value := value.(type) {
	case string:
		return t.options.Mask(value)
	case []any:
		for at := range value {
			value[at] = t.masked(value[at])
		}
	case map[string]any:
		for _, name := range slices.Collect(maps.Keys(value)) {
			shown := t.masked(value[name])
			delete(value, name)
			value[t.options.Mask(name)] = shown
		}
	}
	return value
}

func (t *Turn) name(text string) string { return conversations.Name(t.options.Mask(text)) }

// message masks and bounds the texts of a message. cut says that its text
// already lost its end, which may have split a secret.
func (t *Turn) message(message conversations.Message, cut bool) {
	clean := func(text string, cut bool) string {
		text = strings.ToValidUTF8(t.options.Mask(text), "\ufffd")
		if cut {
			text = conversations.Cut(text, max(len(text)-t.options.MaskedBytes, 0))
		}
		shortened := conversations.Cut(text, conversations.MaxTextBytes)
		message.Truncated = message.Truncated || cut || len(shortened) < len(text)
		return shortened
	}
	message.Text = clean(message.Text, cut)
	if message.Tool != nil {
		message.Tool.Input, message.Tool.Output = clean(message.Tool.Input, false), clean(message.Tool.Output, false)
	} else if message.Text == "" {
		return
	}
	t.options.Message(message)
}
