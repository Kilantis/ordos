//go:build integration

package worker

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/execution/protocol"
)

func TestRun_CommandEnvironmentAndShellState(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("IMAGE_SECRET", "must-not-leak")
	t.Setenv("SHARED", "parent")
	t.Setenv("DECLARED", "from-definition")
	t.Setenv("DECLARED_SECRET", "from-secret")
	t.Setenv("ORDOS_TOKEN", "job-token")
	t.Setenv("ORDOS_CA_FILE", "/custom/ca.pem")
	t.Setenv("ORDOS_CA_PEM", "public-ca")
	t.Setenv("ORDOS_SERVER", "https://ordos.example")
	for name, value := range map[string]string{
		"ORDOS_ELEMENT_TYPE": "intent", "ORDOS_ELEMENT_ID": "42", "ORDOS_RUN_ID": "run-1", "ORDOS_WORKFLOW": "review",
		"ORDOS_STEP": "build", "ORDOS_JOB": "compile", "ORDOS_ATTEMPT": "2",
	} {
		t.Setenv(name, value)
	}
	job := testJob(
		`set -e
test "${IMAGE_SECRET-unset}" = unset
test "$DECLARED" = from-definition
test "$DECLARED_SECRET" = from-secret
test "$ORDOS_TOKEN" = job-token
test "$ORDOS_CA_FILE" = /custom/ca.pem
test "$ORDOS_CA_PEM" = public-ca
test "$ORDOS_SERVER" = https://ordos.example
test "$ORDOS_ELEMENT_TYPE/$ORDOS_ELEMENT_ID/$ORDOS_RUN_ID/$ORDOS_WORKFLOW/$ORDOS_STEP/$ORDOS_JOB/$ORDOS_ATTEMPT" = intent/42/run-1/review/build/compile/2
test -n "$PATH"
LOCAL='spaces and
newlines'
export SHARED=kept
unset DECLARED
greet() { printf '%s:%s' "$LOCAL" "$SHARED"; }
mkdir sub
cd sub`,
		`test "${DECLARED-unset}" = unset
test "${PWD##*/}" = sub
test "$SHARED" = kept
greet
sh -c 'test "$SHARED" = kept && test "${LOCAL-unset}" = unset'`,
	)
	job.Environment = []string{"DECLARED", "DECLARED_SECRET"}
	var out bytes.Buffer
	job.Out = &out
	host := &testHost{}
	if err := runFixture(t.Context(), job, host); err != nil {
		t.Fatal(err)
	}
	if code := commandStatus(t, host); code != 0 || out.String() != "spaces and\nnewlines:kept" {
		t.Fatalf("status %d, output %q", code, out.String())
	}
	if os.Getenv("DECLARED") != "from-definition" || os.Getenv("SHARED") != "parent" {
		t.Fatal("commands changed the worker environment")
	}
}

func TestRun_ExitEndsTheJobShell(t *testing.T) {
	for _, command := range []string{"printf done; exit 0", "exec printf done"} {
		t.Run(command, func(t *testing.T) {
			job := testJob(command, "echo must-not-run")
			var out bytes.Buffer
			job.Out = &out
			host := &testHost{}
			if err := runFixture(t.Context(), job, host); err != nil {
				t.Fatal(err)
			}
			if commandStatus(t, host) != 0 || out.String() != "done" {
				t.Fatalf("unexpected output %q", out.String())
			}
			for _, record := range host.records() {
				if record.Type == protocol.CommandRecord && record.Command > 0 {
					t.Fatal("command after exit was started")
				}
			}
		})
	}
}

func TestRun_ShellOptionsPersist(t *testing.T) {
	job := testJob("set -eu", "false; echo must-not-run", "echo also-must-not-run")
	var out bytes.Buffer
	job.Out = &out
	host := &testHost{}
	if err := runFixture(t.Context(), job, host); err != nil {
		t.Fatal(err)
	}
	if commandStatus(t, host) == 0 || strings.Contains(out.String(), "must-not-run") {
		t.Fatalf("shell options were lost: output %q", out.String())
	}
}

func TestRun_ExitTrapOutputBelongsToLastCommand(t *testing.T) {
	job := testJob("trap 'printf cleanup' EXIT", "printf work")
	var out bytes.Buffer
	job.Out = &out
	host := &testHost{}
	if err := runFixture(t.Context(), job, host); err != nil {
		t.Fatal(err)
	}
	if commandStatus(t, host) != 0 || out.String() != "workcleanup" {
		t.Fatalf("exit trap output = %q", out.String())
	}
	for _, record := range host.records() {
		if record.Type == protocol.OutputRecord && strings.Contains(record.Text, "cleanup") && record.Command != 1 {
			t.Fatal("exit trap output assigned to the wrong command")
		}
	}
}

func TestRun_ObjectStateSurvivesDirectoryChanges(t *testing.T) {
	workdir := t.TempDir()
	t.Chdir(workdir)
	t.Setenv("ORDOS_OBJECTS_STATE", "/host/untrusted")
	host := &testHost{}
	job := testJob(`printf '%s\n' "$ORDOS_OBJECTS_STATE"`, `mkdir child; cd child; printf '%s\n' "$ORDOS_OBJECTS_STATE"`)
	job.Environment = []string{"ORDOS_OBJECTS_STATE"}
	var out bytes.Buffer
	job.Out = &out
	if err := runFixture(t.Context(), job, host); err != nil {
		t.Fatal(err)
	}
	expected := filepath.Join(workdir, ".ordos", "objects") + "\n"
	if out.String() != expected+expected {
		t.Fatalf("object state path changed or inherited host value: %q", out.String())
	}
}
