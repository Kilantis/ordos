//go:build integration

package worker

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/execution/protocol"
)

// Cancellation after Wait must not signal the old process group: its ID may
// have been reused. A surviving descendant makes an unwanted signal observable.
func TestStopper_CommandAlreadyWaitedFor(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "descendant.pid")
	requestFile := filepath.Join(dir, "request")
	responseFile := filepath.Join(dir, "response")
	// The shell exits while its child waits for a request in the same group.
	cmd := exec.Command("sh", "-c", fmt.Sprintf(`sh -c 'for i in $(seq 1 1000); do if [ -f "$1" ]; then echo alive > "$2"; exit; fi; sleep 0.01; done' sh %q %q & echo $! > %q`, requestFile, responseFile, pidFile))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Run(); err != nil {
		t.Fatalf("starting descendant and waiting for shell: %v", err)
	}
	pidText, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("reading descendant PID file: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidText)))
	if err != nil {
		t.Fatalf("parsing descendant PID: %v", err)
	}
	t.Cleanup(func() { syscall.Kill(pid, syscall.SIGKILL) })

	err = stopper(cmd)()

	if !errors.Is(err, os.ErrProcessDone) {
		t.Errorf("stop after Wait: got %v, want %v", err, os.ErrProcessDone)
	}
	if err := os.WriteFile(requestFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// A zombie still has a PID, so require the descendant to answer a new request.
	deadline := time.After(5 * time.Second)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if content, err := os.ReadFile(responseFile); err == nil && string(content) == "alive\n" {
			break
		}
		select {
		case <-deadline:
			t.Fatal("descendant did not answer after stopping a reaped command")
		case <-ticker.C:
		}
	}
}

// A full pipe alone is not evidence of a surviving writer. The extra read must
// observe EOF and avoid a false warning about discarded descendant output.
func TestDrainBuffered_FullPipeWithoutWriters(t *testing.T) {
	recorder := newRecorder(t.Context(), job{Job: protocol.Job{Attempt: 1}}, &batchCountingHost{})
	var output bytes.Buffer
	pipe, err := openCommandFIFO(filepath.Join(t.TempDir(), "out"), recorder.streamFor(&output, 0, protocol.Out))
	if err != nil {
		t.Fatalf("opening command output pipe: %v", err)
	}
	t.Cleanup(func() { pipe.from.Close() })
	// Fill to exact capacity to exercise the extra-byte EOF probe.
	content := bytes.Repeat([]byte("x"), pipe.capacity)
	if _, err := pipe.file.Write(content); err != nil {
		t.Fatalf("filling pipe with %d bytes: %v", len(content), err)
	}
	// Closing the sole writer models a command with no surviving descendants.
	pipe.file.Close()

	writerOpen := pipe.drainBuffered()

	if writerOpen {
		t.Errorf("draining %d buffered bytes reported an open writer after the sole writer closed",
			len(content))
	}
	if output.Len() != len(content) {
		t.Errorf("drained %d bytes, want %d", output.Len(), len(content))
	}
}
