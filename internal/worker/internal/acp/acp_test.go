package acp

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/conversations"
)

// played is a turn with what it sent and reported.
type played struct {
	*testing.T
	*Turn
	sent         []map[string]any
	messages     []conversations.Message
	said         string
	agent, title string
}

const secret = "s3cret"

func play(t *testing.T) *played {
	p := &played{T: t}
	p.Turn = Start(Options{
		Directory: "/work", Prompt: "Do it.",
		Send: func(line []byte) {
			var message map[string]any
			if err := json.Unmarshal(line, &message); err != nil || !strings.HasSuffix(string(line), "\n") {
				t.Fatalf("sent %q: %v", line, err)
			}
			p.sent = append(p.sent, message)
		},
		Say:     func(text string) { p.said += text },
		Message: func(message conversations.Message) { p.messages = append(p.messages, message) },
		Agent:   func(name string) { p.agent = name },
		Title:   func(title string) { p.title = title },
		Mask:    func(text string) string { return strings.ReplaceAll(text, secret, "***") }, MaskedBytes: len(secret),
	})
	return p
}

func (p *played) receive(lines ...string) {
	p.Helper()
	for _, line := range lines {
		if !p.Receive([]byte(line)) {
			p.Fatalf("%s is not a message", line)
		}
	}
}

func (p *played) updates(updates ...string) {
	p.Helper()
	for _, update := range updates {
		p.receive(`{"method":"session/update","params":{"sessionId":"s","update":` + update + `}}`)
	}
}

// open plays the turn up to the prompt.
func open(t *testing.T) *played {
	p := play(t)
	p.receive(`{"id":1,"result":{"protocolVersion":1}}`, `{"id":2,"result":{"sessionId":"s"}}`)
	return p
}

func (p *played) over() bool {
	select {
	case <-p.Answered():
		return true
	default:
		return false
	}
}

func TestTurn(t *testing.T) {
	p := play(t)
	p.receive(`{"id":1,"result":{"protocolVersion":1,"agentInfo":{"name":"a","title":"Agent","version":"3"}}}`, `{"id":2,"result":{"sessionId":"s"}}`)
	var methods []any
	for _, request := range p.sent {
		methods = append(methods, request["method"])
	}
	if !slices.Equal(methods, []any{"initialize", "session/new", "session/prompt"}) {
		t.Fatalf("methods = %v", methods)
	}
	if cwd := p.sent[1]["params"].(map[string]any)["cwd"]; cwd != "/work" {
		t.Errorf("cwd = %v", cwd)
	}
	if _, err := p.Result(); !errors.Is(err, ErrUnanswered) || p.over() {
		t.Errorf("before the answer: %v", err)
	}
	p.receive(`{"id":3,"result":{"stopReason":"end_turn"}}`)
	if reason, err := p.Result(); reason != EndTurn || err != nil || !p.over() {
		t.Errorf("result = %q, %v", reason, err)
	}
	if p.agent != "Agent 3" {
		t.Errorf("agent = %q", p.agent)
	}
}

func TestTurn_Fails(t *testing.T) {
	for name, test := range map[string]struct {
		answers []string
		want    string
	}{
		"another version":     {[]string{`{"id":1,"result":{"protocolVersion":2}}`}, "the agent uses version 2 of the Agent Client Protocol, want version 1"},
		"refused session":     {[]string{`{"id":1,"result":{"protocolVersion":1}}`, `{"id":2,"error":{"code":-32000,"message":"no ` + secret + `","data":{"a":1}}}`}, `the agent refused: no ***: {"a":1} (code -32000)`},
		"session without ID":  {[]string{`{"id":1,"result":{"protocolVersion":1}}`, `{"id":2,"result":{}}`}, "the agent opened a session without an ID"},
		"stop without reason": {[]string{`{"id":1,"result":{"protocolVersion":1}}`, `{"id":2,"result":{"sessionId":"s"}}`, `{"id":3,"result":{}}`}, "the agent stopped without a reason"},
	} {
		t.Run(name, func(t *testing.T) {
			p := play(t)
			p.receive(test.answers...)
			if _, err := p.Result(); err == nil || err.Error() != test.want || !p.over() {
				t.Errorf("err = %v, want %s", err, test.want)
			}
		})
	}
}

func TestTurn_IgnoresOtherAnswersAndLines(t *testing.T) {
	p := play(t)
	p.receive(`{"id":9,"result":{}}`, `{"id":"1","result":{"protocolVersion":1}}`, `{"method":"notice"}`)
	if len(p.sent) != 1 {
		t.Errorf("sent = %v", p.sent)
	}
	for _, line := range []string{"npm notice", `{"level":"info"}`, `"text"`, "12"} {
		if p.Receive([]byte(line)) {
			t.Errorf("%s is taken for a message", line)
		}
	}
}

func TestTurn_GrantsWhatTheAgentAsks(t *testing.T) {
	for name, test := range map[string]struct{ options, want string }{
		"once":    {`[{"optionId":"a","kind":"allow_always"},{"optionId":"b","kind":"allow_once"}]`, `{"optionId":"b","outcome":"selected"}`},
		"always":  {`[{"optionId":"r","kind":"reject_once"},{"optionId":"a","kind":"allow_always"}]`, `{"optionId":"a","outcome":"selected"}`},
		"neither": {`[{"optionId":"r","kind":"reject_once"}]`, `{"outcome":"cancelled"}`},
	} {
		t.Run(name, func(t *testing.T) {
			p := open(t)
			p.receive(`{"id":"q","method":"session/request_permission","params":{"options":` + test.options + `}}`)
			last := p.sent[len(p.sent)-1]
			outcome, _ := json.Marshal(last["result"].(map[string]any)["outcome"])
			if last["id"] != "q" || string(outcome) != test.want {
				t.Errorf("answer = %v", last)
			}
		})
	}
	p := open(t)
	p.receive(`{"id":0,"method":"fs/read_text_file","params":{}}`)
	last := p.sent[len(p.sent)-1]
	if code := last["error"].(map[string]any)["code"]; code != float64(methodNotFound) || last["id"] != float64(0) {
		t.Errorf("answer = %v", last)
	}
}

func same(got []conversations.Message, want ...conversations.Message) bool {
	return slices.EqualFunc(got, want, func(a, b conversations.Message) bool {
		a.At = time.Time{}
		x, _ := json.Marshal(a)
		y, _ := json.Marshal(b)
		return string(x) == string(y)
	})
}

func TestTurn_JoinsChunksIntoMessages(t *testing.T) {
	p := open(t)
	p.updates(
		`{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"Let me "}}`,
		`{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"see."}}`,
		`{"sessionUpdate":"agent_message_chunk","messageId":"1","content":{"type":"text","text":"It is s3c"}}`,
		`{"sessionUpdate":"agent_message_chunk","messageId":"1","content":{"type":"text","text":"ret."}}`,
		`{"sessionUpdate":"agent_message_chunk","messageId":"2","content":{"type":"image","mimeType":"image/png","data":"AAAA"}}`,
		`{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"Do it."}}`,
		`{"sessionUpdate":"plan","entries":[]}`,
		`{"sessionUpdate":"session_info_update","title":"Fix\nthe bug"}`,
	)
	p.receive(`{"method":"session/update","params":{"sessionId":"other","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"not ours"}}}}`)
	if len(p.messages) != 3 {
		t.Errorf("the open message was reported: %+v", p.messages)
	}
	p.End()
	if !same(p.messages,
		conversations.Message{Role: conversations.User, Text: "Do it."},
		conversations.Message{Role: conversations.Thought, Text: "Let me see."},
		conversations.Message{Role: conversations.Agent, Text: "It is ***."},
		conversations.Message{Role: conversations.Agent, Text: "[image image/png]"},
	) {
		t.Errorf("messages = %+v", p.messages)
	}
	if p.said != "It is s3cret.\n[image image/png]\n" || p.title != "Fix the bug" {
		t.Errorf("said %q, title %q", p.said, p.title)
	}
}

func TestTurn_ReportsToolCallsWhenTheyEnd(t *testing.T) {
	p := open(t)
	p.updates(
		`{"sessionUpdate":"tool_call","toolCallId":"1","title":"Edit","kind":"edit","status":"pending","rawInput":{"path":"a.txt","token":"s3cret","n":12345678901234567890}}`,
		`{"sessionUpdate":"tool_call","toolCallId":"2","title":"Run","kind":"execute","rawInput":"make test"}`,
		`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Meanwhile."}}`,
		`{"sessionUpdate":"tool_call_update","toolCallId":"1","title":null,"status":"completed","content":[{"type":"diff","path":"/work/a.txt","oldText":"one\ntwo\nthree","newText":"one\n2\nthree"},{"type":"content","content":{"type":"text","text":"done"}},{"type":"terminal","terminalId":"x"}],"rawOutput":{"ignored":true}}`,
		`{"sessionUpdate":"tool_call_update","toolCallId":"3","status":"failed","rawOutput":"no such file"}`,
	)
	p.End()
	if !same(p.messages[1:],
		conversations.Message{Role: conversations.Agent, Text: "Meanwhile."},
		conversations.Message{Role: conversations.Tool, Tool: &conversations.ToolCall{Title: "Edit", Kind: "edit", Status: "completed",
			Input: "{\n  \"n\": 12345678901234567890,\n  \"path\": \"a.txt\",\n  \"token\": \"***\"\n}", Output: "/work/a.txt\n-two\n+2\ndone"}},
		conversations.Message{Role: conversations.Tool, Tool: &conversations.ToolCall{Title: "tool call", Status: "failed", Output: "no such file"}},
		conversations.Message{Role: conversations.Tool, Tool: &conversations.ToolCall{Title: "Run", Kind: "execute", Input: "make test"}},
	) {
		t.Errorf("messages = %+v", p.messages[1:])
	}
}

// A cut can leave the beginning of a secret, which no longer looks like one.
func TestTurn_CutsLongTexts(t *testing.T) {
	p := open(t)
	filler := strings.Repeat("a", conversations.MaxTextBytes+len(secret)-3)
	for _, chunk := range []string{filler, secret, "more"} {
		p.updates(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"` + chunk + `"}}`)
	}
	p.updates(`{"sessionUpdate":"tool_call","toolCallId":"1","title":"Read","status":"completed","rawOutput":"` + filler + filler + `"}`)
	p.End()
	text, tool := p.messages[1], p.messages[2]
	if !text.Truncated || len(text.Text) != conversations.MaxTextBytes || strings.Trim(text.Text, "a") != "" {
		t.Errorf("text has %d bytes and ends with %q, truncated = %v", len(text.Text), text.Text[len(text.Text)-8:], text.Truncated)
	}
	if !tool.Truncated || len(tool.Tool.Output) != conversations.MaxTextBytes {
		t.Errorf("output has %d bytes, truncated = %v", len(tool.Tool.Output), tool.Truncated)
	}
	for _, message := range p.messages {
		if err := message.Check(); err != nil {
			t.Error(err)
		}
	}
}

func TestDifference(t *testing.T) {
	for name, test := range map[string]struct{ before, after, want string }{
		"new file":                    {"", "a\nb", "f\n+a\n+b"},
		"empty a file":                {"a\nb", "", "f\n-a\n-b"},
		"new file with leading blank": {"", "\na\n", "f\n+\n+a"},
		"delete only blank line":      {"\n", "", "f\n-"},
		"removed":                     {"a\nb\nc", "a\nc", "f\n-b"},
		"same":                        {"a", "a", "f"},
	} {
		if got := difference("f", test.before, test.after); got != test.want {
			t.Errorf("%s: %q, want %q", name, got, test.want)
		}
	}
}

func TestTurn_MaskingKeepsHowItEnded(t *testing.T) {
	p := open(t)
	p.options.Mask = func(string) string { return "***" }
	p.receive(`{"id":3,"result":{"stopReason":"end_turn"}}`)
	if reason, err := p.Result(); err != nil || reason != EndTurn {
		t.Fatalf("reason %q: %v", reason, err)
	}
}

func TestTurn_MasksEscapedErrorData(t *testing.T) {
	p := play(t)
	p.receive(`{"id":1,"error":{"message":"failed","data":{"token":"s3cr\u0065t"}}}`)
	if _, err := p.Result(); err == nil || !strings.Contains(err.Error(), `"token":"***"`) {
		t.Fatalf("error %v", err)
	}
}

func TestBoundedKeepsOnlyAPrefix(t *testing.T) {
	b := bounded{limit: 4}
	b.add("abc界")
	b.add("z")
	if !b.cut || b.text.String() != "abc" {
		t.Errorf("prefix = %q", b.text.String())
	}
}
