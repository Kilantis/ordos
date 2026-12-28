//go:build integration

package ordoscli

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/conversations"
)

const conversationBody = `{"id":"c1","source":"acp","title":"Fix the build","agent":"coder 1.0","author":"wf:build:code","elementType":"ticket","elementId":"T-1","runId":"r1","job":"code","createdAt":"2026-01-02T03:04:05Z","messages":2,"closed":true,"stopReason":"end_turn","truncated":true}`

func TestConversationsList(t *testing.T) {
	transport, out, err := callOrdos(t, []answer{{status: 200, body: `{"items":[` + conversationBody + `],"nextPageToken":"more"}`}},
		"conversations", "list", "--element", "ticket", "--id", "T-1", "--text", "the build", "--limit", "5", "--cursor", "previous")
	if err != nil {
		t.Fatal(err)
	}
	if got := transport.requests[0].URL.RequestURI(); got != "/api/v1/conversations?elementId=T-1&elementType=ticket&pageSize=5&pageToken=previous&q=the+build" {
		t.Errorf("requested %s", got)
	}
	for _, part := range []string{"c1", "Fix the build", "ticket/T-1", "end_turn", "continue with --element ticket --id T-1 --text 'the build' --cursor more"} {
		if !strings.Contains(out, part) {
			t.Errorf("%q is missing from %s", part, out)
		}
	}
	if _, _, err := callOrdos(t, nil, "conversations", "list", "--id", "T-1"); err == nil {
		t.Error("listed an element without its type")
	}
}

func TestConversationsRead(t *testing.T) {
	pages := []answer{
		{status: 200, body: `{"items":[{"number":1,"role":"user","text":"Fix <it>.\u001b[2J","at":"2026-01-02T03:04:05Z"}],"next":1,"closed":true}`},
		{status: 200, body: `{"items":[{"number":2,"role":"tool","tool":{"title":"Read main.go","status":"completed","input":"{}","output":"package main\nfunc main() {}\n"}}],"next":2,"closed":true}`},
		{status: 200, body: `{"items":[],"next":2,"closed":true}`},
	}
	transport, out, err := callOrdos(t, append([]answer{{status: 200, body: conversationBody}}, pages...), "conversations", "read", "c1")
	if err != nil {
		t.Fatal(err)
	}
	const messages = "\n# user  2026-01-02T03:04:05Z\nFix <it>.\\x1b[2J\n" +
		"\n# tool: Read main.go (completed)\ninput:\n{}\noutput:\npackage main\nfunc main() {}\n" +
		"\n! messages were left out"
	if !strings.Contains(out, messages) || !strings.Contains(out, "wf:build:code") {
		t.Errorf("printed %q", out)
	}
	if got := transport.requests[2].URL.RequestURI(); got != "/api/v1/conversations/c1/messages?after=1" {
		t.Errorf("requested %s", got)
	}

	_, out, err = callOrdos(t, append([]answer{{status: 200, body: conversationBody}}, pages...), "conversations", "read", "c1", "--json")
	if err != nil {
		t.Fatal(err)
	}
	read, err := parseMessages([]byte(out))
	if err != nil || len(read) != 2 || read[0].Text != "Fix <it>.\x1b[2J" || read[1].Tool.Title != "Read main.go" || strings.Count(out, "\n") != 2 {
		t.Errorf("printed %q, read %+v, %v", out, read, err)
	}
}

func TestConversationsUpload(t *testing.T) {
	message := conversations.Message{Role: conversations.Agent, Text: "Done."}
	long := strings.Repeat("a", conversations.MaxTextBytes-1) + "é"
	for name, test := range map[string]struct {
		file, content string
		args          []string
		want          []conversations.Message
	}{
		"lines":  {"a.jsonl", `{"role":"agent","text":"Done."}` + "\n" + `{"role":"agent","text":"Done."}` + "\n", nil, []conversations.Message{message, message}},
		"list":   {"a.json", `[{"role":"agent","text":"Done."}]`, nil, []conversations.Message{message}},
		"object": {"a.json", `{"title":"Other","messages":[{"role":"agent","text":"Done."}]}`, nil, []conversations.Message{message}},
		"text":   {"a.md", "Done.", nil, []conversations.Message{message}},
		"long":   {"a.txt", long, nil, []conversations.Message{{Role: conversations.Agent, Text: long[:len(long)-2]}, {Role: conversations.Agent, Text: "é"}}},
		"format": {"transcript", `[{"role":"agent","text":"Done."}]`, []string{"--format", "messages"}, []conversations.Message{message}},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), test.file)
			if err := os.WriteFile(path, []byte(test.content), 0o600); err != nil {
				t.Fatal(err)
			}
			args := append([]string{"conversations", "upload", path, "--title", "By hand", "--agent", "coder", "--element", "ticket", "--id", "T-1"}, test.args...)
			transport, _, err := callOrdos(t, []answer{{status: 201, body: conversationBody}}, args...)
			if err != nil {
				t.Fatal(err)
			}
			var sent api.NewConversation
			if err := json.Unmarshal([]byte(transport.bodies[0]), &sent); err != nil {
				t.Fatal(err)
			}
			want := api.NewConversation{Title: "By hand", Agent: "coder", ElementType: "ticket", ElementID: "T-1", Messages: test.want}
			if !reflect.DeepEqual(sent, want) || transport.requests[0].Method != http.MethodPost {
				t.Errorf("sent %+v", sent)
			}
		})
	}
	for name, test := range map[string][]string{
		"unknown field": {"a.json", `[{"role":"agent","content":"Done."}]`},
		"broken":        {"a.jsonl", `{"role":"agent"`},
		"empty":         {"a.md", ""},
		"binary":        {"a.md", "\xff"},
	} {
		path := filepath.Join(t.TempDir(), test[0])
		if err := os.WriteFile(path, []byte(test[1]), 0o600); err != nil {
			t.Fatal(err)
		}
		if transport, _, err := callOrdos(t, nil, "conversations", "upload", path, "--title", "a", "--run", "r"); err == nil || len(transport.requests) != 0 {
			t.Errorf("%s: sent %d requests, %v", name, len(transport.requests), err)
		}
	}
}

func TestWriteMessage_KeepsTheTimeOptional(t *testing.T) {
	out := &strings.Builder{}
	for _, at := range []time.Time{{}, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)} {
		if err := writeMessage(out, conversations.Message{Role: conversations.Thought, Text: "Hm", At: at, Truncated: true}); err != nil {
			t.Fatal(err)
		}
	}
	const cut = "Hm\n! the end of this message was left out\n"
	if got := out.String(); got != "\n# thought\n"+cut+"\n# thought  2026-01-02T03:04:05Z\n"+cut {
		t.Errorf("printed %q", got)
	}
}
