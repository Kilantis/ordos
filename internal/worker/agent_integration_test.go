//go:build integration

package worker

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/conversations"
	"code.kilantis.com/ordos/internal/execution/protocol"
)

const testAgentVariable = "ORDOS_TEST_AGENT"

// The test binary is the agent when the variable names a behavior.
func init() {
	if behavior := os.Getenv(testAgentVariable); behavior != "" {
		runTestAgent(behavior)
		os.Exit(0)
	}
}

// testAgent is a command that starts the agent.
func testAgent(t *testing.T, behavior string) string {
	t.Helper()
	path, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	return testAgentVariable + "=" + behavior + " " + shellQuote(path)
}

// runTestAgent speaks the protocol as far as a behavior needs.
func runTestAgent(behavior string) {
	input := bufio.NewReader(os.Stdin)
	read := func() (message struct {
		ID     json.RawMessage
		Method string
		Params map[string]any
		Result map[string]any
	}) {
		line, err := input.ReadBytes('\n')
		if err != nil {
			os.Exit(3)
		}
		if err := json.Unmarshal(line, &message); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(4)
		}
		return message
	}
	send := func(message string) { fmt.Println(`{"jsonrpc":"2.0",` + message + `}`) }
	answer := func(id json.RawMessage, result string) { send(`"id":` + string(id) + `,"result":` + result) }
	update := func(update string) {
		send(`"method":"session/update","params":{"sessionId":"s1","update":` + update + `}`)
	}

	fmt.Println("starting the agent")
	if behavior == "crash" {
		os.Exit(7)
	}
	initialize := read()
	if behavior == "refuse" {
		send(`"id":` + string(initialize.ID) + `,"error":{"code":-32000,"message":"sign in with hidden-value first"}`)
		read()
	}
	answer(initialize.ID, `{"protocolVersion":1,"agentInfo":{"name":"test-agent","version":"2.1"}}`)
	session := read()
	answer(session.ID, `{"sessionId":"s1"}`)
	prompt := read()
	text := prompt.Params["prompt"].([]any)[0].(map[string]any)["text"].(string)
	switch behavior {
	case "many":
		for i := range 250 {
			update(fmt.Sprintf(`{"sessionUpdate":"agent_message_chunk","messageId":"%d","content":{"type":"text","text":"message %d"}}`, i, i))
		}
	case "tokens":
		update(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Half of"}}`)
		answer(prompt.ID, `{"stopReason":"max_tokens"}`)
		return
	default:
		update(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"I read hidden-"}}`)
		update(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"value in ` + session.Params["cwd"].(string) + `."}}`)
		send(`"id":"ask","method":"session/request_permission","params":{"sessionId":"s1","options":[{"optionId":"no","kind":"reject_once"},{"optionId":"yes","kind":"allow_once"}]}`)
		granted := read().Result["outcome"].(map[string]any)["optionId"]
		update(fmt.Sprintf(`{"sessionUpdate":"tool_call","toolCallId":"t1","title":"Read %s","kind":"read","status":"completed","rawOutput":%d}`, granted, len(text)))
	}
	answer(prompt.ID, `{"stopReason":"end_turn"}`)
	if behavior == "stay" {
		time.Sleep(time.Minute)
	}
}

func agentJob(commands ...string) protocol.Job {
	return protocol.Job{Name: "review", Attempt: 1, MaxRetryDelay: time.Second, Brief: "Brief.\n", Commands: commands, MaskValues: []string{"hidden-value"},
		Prompts: []protocol.Prompt{{Command: len(commands) - 1, Input: protocol.PromptOverACP, Body: "Review."}}}
}

func converse(t *testing.T, host *testHost, job protocol.Job) (stdout, stderr string) {
	t.Helper()
	var out, errs bytes.Buffer
	if err := Run(t.Context(), job, IO{Out: &out, Errs: &errs}, host); err != nil {
		t.Fatal(err)
	}
	return out.String(), errs.String()
}

func logText(host *testHost) string {
	var text strings.Builder
	for _, record := range host.records() {
		if record.Type == protocol.OutputRecord {
			text.WriteString(record.Text + "\n")
		}
	}
	return text.String()
}

// collected joins the batches, whose numbers must follow each other.
func collected(t *testing.T, host *testHost) (messages []conversations.Message, last conversations.Batch) {
	t.Helper()
	for _, batch := range host.conversation {
		if err := batch.Check(); err != nil {
			t.Fatal(err)
		}
		if batch.First != int64(len(messages)+1) {
			t.Fatalf("the batch starts at %d after %d messages", batch.First, len(messages))
		}
		messages, last = append(messages, batch.Messages...), batch
	}
	return messages, last
}

func TestRun_CollectsTheConversationOfAnAgent(t *testing.T) {
	directory := t.TempDir()
	t.Chdir(directory)
	job := agentJob("mkdir work && cd work", testAgent(t, "work"))
	job.Commands = append(job.Commands, "pwd; cat")
	host := &testHost{}
	out, _ := converse(t, host, job)
	if status := commandStatus(t, host); status != 0 {
		t.Fatalf("status = %d, log:\n%s", status, logText(host))
	}
	if !strings.HasSuffix(out, "/work\n") {
		t.Errorf("the next command did not run in the job's directory: %q", out)
	}
	messages, last := collected(t, host)
	if last.Command != 1 || last.Agent != "test-agent 2.1" || last.StopReason != "end_turn" {
		t.Errorf("batch = %+v", last)
	}
	work, err := filepath.EvalSymlinks(filepath.Join(directory, "work"))
	if err != nil {
		t.Fatal(err)
	}
	want := []conversations.Message{
		{Role: conversations.User, Text: "Brief.\nReview."},
		{Role: conversations.Agent, Text: "I read " + Redacted + " in " + work + "."},
		{Role: conversations.Tool, Tool: &conversations.ToolCall{Title: "Read yes", Kind: "read", Status: "completed", Output: "14"}},
	}
	if !slices.EqualFunc(messages, want, sameMessage) {
		t.Errorf("messages = %+v", messages)
	}
	log := logText(host)
	for _, line := range []string{"starting the agent\n", "I read " + Redacted + " in " + work + ".\n", "[tool] Read yes: completed\n"} {
		if !strings.Contains(log, line) {
			t.Errorf("the log misses %q:\n%s", line, log)
		}
	}
	if strings.Contains(log, "jsonrpc") {
		t.Errorf("the log shows the protocol:\n%s", log)
	}
}

func sameMessage(got, want conversations.Message) bool {
	got.At = time.Time{}
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(want)
	return bytes.Equal(a, b)
}

func TestRun_AnAgentThatDoesNotFinishFailsTheJob(t *testing.T) {
	for _, test := range []struct {
		behavior, log, reason string
		status                int
	}{
		{"tokens", "the agent stopped before the end of its work: max_tokens", "max_tokens", 1},
		{"refuse", "the agent refused: sign in with " + Redacted + " first (code -32000)", "", 1},
		{"crash", "the agent ended before it answered the prompt", "", 7},
	} {
		t.Run(test.behavior, func(t *testing.T) {
			t.Chdir(t.TempDir())
			host := &testHost{}
			job := agentJob(testAgent(t, test.behavior))
			job.Commands = append(job.Commands, "touch continued")
			converse(t, host, job)
			if status := commandStatus(t, host); status != test.status {
				t.Errorf("status = %d, want %d", status, test.status)
			}
			if log := logText(host); !strings.Contains(log, test.log+"\n") {
				t.Errorf("the log misses %q:\n%s", test.log, log)
			}
			if _, err := os.Stat("continued"); !os.IsNotExist(err) {
				t.Error("the next command ran")
			}
			if messages, last := collected(t, host); len(messages) == 0 || last.StopReason != test.reason {
				t.Errorf("messages = %+v, last batch = %+v", messages, last)
			}
		})
	}
}

func TestRun_StopsAnAgentThatStaysAfterItsAnswer(t *testing.T) {
	t.Chdir(t.TempDir())
	normal := agentExitGrace
	agentExitGrace = 500 * time.Millisecond
	t.Cleanup(func() { agentExitGrace = normal })
	host := &testHost{}
	job := agentJob("sleep 60 & echo $! > earlier", testAgent(t, "stay"))
	job.Commands = append(job.Commands, "kill $(cat earlier)")
	started := time.Now()
	converse(t, host, job)
	if status := commandStatus(t, host); status != 0 {
		t.Fatalf("status = %d, log:\n%s", status, logText(host))
	}
	if took := time.Since(started); took < agentExitGrace || took > 30*time.Second {
		t.Errorf("the job took %s", took)
	}
}

func TestRun_SendsALongConversationInBatches(t *testing.T) {
	t.Chdir(t.TempDir())
	host := &testHost{}
	converse(t, host, agentJob(testAgent(t, "many")))
	messages, last := collected(t, host)
	if len(messages) != 251 || messages[250].Text != "message 249" || last.StopReason != "end_turn" {
		t.Fatalf("%d messages, last batch = %+v", len(messages), last)
	}
	for _, batch := range host.conversation {
		if len(batch.Messages) > conversations.MaxBatchMessages {
			t.Errorf("a batch has %d messages", len(batch.Messages))
		}
	}
}

func TestRun_AJobOutlivesARefusedConversation(t *testing.T) {
	t.Chdir(t.TempDir())
	host := &testHost{conversationFailure: func() error { return ErrPermanentRejection }}
	_, errs := converse(t, host, agentJob(testAgent(t, "many")))
	if status := commandStatus(t, host); status != 0 {
		t.Errorf("status = %d", status)
	}
	if strings.Count(errs, "the conversation is no longer collected") != 1 {
		t.Errorf("stderr = %q", errs)
	}
}
