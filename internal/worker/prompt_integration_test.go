//go:build integration

package worker

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/execution/protocol"
)

// Instructions are data, whichever way they arrive. A quotation mark, a dollar
// or a backtick in what somebody wrote is text the command reads, not shell
// source it runs.
func TestRun_APromptIsData(t *testing.T) {
	for _, mode := range []string{"stdin", "env"} {
		t.Run(mode, func(t *testing.T) {
			t.Chdir(t.TempDir())
			body := "spaces ' \" $(touch injected) `touch injected`\nsecond line\n"
			body += strings.Repeat("x", protocol.MaxPromptBytes-len(body))
			command := "cat"
			if mode == "env" {
				command = `sh -c 'printf "%s" "$1"' sh {{prompt}}`
			}
			manifest := protocol.Job{
				Name: "review", Attempt: 1, MaxRetryDelay: time.Second,
				Brief:    "Brief: ' $(touch injected) `touch injected`\n",
				Commands: []string{command},
				Prompts:  []protocol.Prompt{{Command: 0, Input: mode, Body: body}},
			}
			host := &testHost{}
			var out, errs bytes.Buffer
			if err := Run(t.Context(), manifest, IO{Out: &out, Errs: &errs}, host); err != nil {
				t.Fatal(err)
			}
			if status := commandStatus(t, host); status != 0 || out.String() != manifest.Brief+body {
				t.Fatalf("status=%d stdout length=%d stderr=%q", status, out.Len(), errs.String())
			}
			if _, err := os.Stat("injected"); !os.IsNotExist(err) {
				t.Fatalf("prompt evaluated as shell code: %v", err)
			}
			for _, batch := range host.logRequests() {
				if err := batch.Check(1); err != nil {
					t.Fatalf("prompt generated invalid log: %v", err)
				}
			}
			for _, r := range host.records() {
				if r.Type == protocol.JobRecord && strings.Contains(strings.Join(r.Commands, ""), body) {
					t.Fatal("prompt copied into command header")
				}
			}
		})
	}
}

// A job's commands each carry their own instructions after the job's brief, and
// a command given none runs with none: the one before it does not leak into it.
func TestRun_EachCommandReadsItsOwnPrompt(t *testing.T) {
	t.Chdir(t.TempDir())
	manifest := protocol.Job{
		Name: "review", Attempt: 1, MaxRetryDelay: time.Second, Brief: "it's a job\n",
		Commands: []string{
			"printf 'first:%s\\n' {{prompt}}",
			"printf 'plain:%s\\n' \"${ORDOS_PROMPT-none}\"",
			"printf 'third:'; cat",
		},
		Prompts: []protocol.Prompt{
			{Command: 0, Input: "env", Body: "one"},
			{Command: 2, Input: "stdin", Body: "three"},
		},
	}
	host := &testHost{}
	var out, errs bytes.Buffer
	if err := Run(t.Context(), manifest, IO{Out: &out, Errs: &errs}, host); err != nil {
		t.Fatal(err)
	}
	want := "first:it's a job\none\nplain:none\nthird:it's a job\nthree"
	if out.String() != want {
		t.Fatalf("stdout = %q, want %q (stderr %q)", out.String(), want, errs.String())
	}
}

// A manifest whose prompts do not fit its commands is refused before any work
// begins, rather than running the commands and dropping the instructions.
func TestRun_APromptMustFitTheCommands(t *testing.T) {
	manifest := protocol.Job{
		Name: "review", Attempt: 1, MaxRetryDelay: time.Second,
		Commands: []string{"true"},
		Prompts:  []protocol.Prompt{{Command: 3, Input: "stdin", Body: "nowhere"}},
	}
	var out, errs bytes.Buffer
	if err := Run(t.Context(), manifest, IO{Out: &out, Errs: &errs}, &testHost{}); err == nil {
		t.Fatal("ran a job whose prompt names no command of it")
	}
}
