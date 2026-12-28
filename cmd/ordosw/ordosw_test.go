//go:build integration

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/objects/cli"
	"code.kilantis.com/ordos/internal/worker"
)

// These integration tests run job subprocesses and exercise worker reporting.

func TestRunJob_CommandFailure(t *testing.T) {
	// Report command failure while exiting zero; a nonzero worker exit would
	// retry the container and repeat the failed job.
	job := protocol.Job{
		Name:          "build",
		Attempt:       1,
		Started:       time.Now().UTC(),
		Commands:      []string{"echo one", "exit 3", "echo never"},
		MaxRetryDelay: time.Second,
	}
	to, server := serving(t, func(request call) *http.Response {
		if strings.HasSuffix(request.path, "/manifest") {
			return jsonResponse(http.StatusOK, manifestOf(t, job))
		}
		return jsonResponse(http.StatusOK, "{}")
	})
	errs := &bytes.Buffer{}
	if status := runJob(context.Background(), to, errs); status != 0 {
		t.Fatalf("worker exit = %d after command failure, want 0: %s", status, errs)
	}
	outcome := outcomeSent(t, server)
	if outcome.Status == nil || *outcome.Status != 3 {
		t.Fatalf("reported status = %v, want command exit code 3", outcome.Status)
	}
	if outcome.Failed != "" {
		t.Errorf("outcome includes failure %q alongside command status", outcome.Failed)
	}
	// Stop after the first failure and preserve output from commands that ran.
	written := logSent(t, server)
	if !strings.Contains(written, "one") {
		t.Errorf("log omits first command output: %q", written)
	}
	if strings.Contains(written, "never") {
		t.Errorf("log includes output from command after failure: %q", written)
	}
}

func TestRunJob_WorkerOnPath(t *testing.T) {
	// The worker adds its directory to PATH for commands such as `ordosw output action`.
	// Here the running executable is the test binary, so look it up by basename.
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("locate test executable: %v", err)
	}
	job := protocol.Job{
		Name:          "build",
		Attempt:       1,
		Started:       time.Now().UTC(),
		Commands:      []string{"command -v " + filepath.Base(self)},
		MaxRetryDelay: time.Second,
	}
	to, server := serving(t, func(request call) *http.Response {
		if strings.HasSuffix(request.path, "/manifest") {
			return jsonResponse(http.StatusOK, manifestOf(t, job))
		}
		return jsonResponse(http.StatusOK, "{}")
	})
	errs := &bytes.Buffer{}
	if status := runJob(context.Background(), to, errs); status != 0 {
		t.Fatalf("worker exit = %d, want 0: %s", status, errs)
	}
	outcome := outcomeSent(t, server)
	switch {
	case outcome.Status == nil:
		t.Fatalf("missing command status; failure = %q", outcome.Failed)
	case *outcome.Status != 0:
		t.Fatalf("executable lookup exited with %d, want 0", *outcome.Status)
	}
}

func outcomeSent(t *testing.T, server *project) protocol.Outcome {
	t.Helper()
	for _, request := range server.calls() {
		if strings.HasSuffix(request.path, "/outcome") {
			var outcome protocol.Outcome
			if err := json.Unmarshal([]byte(request.body), &outcome); err != nil {
				t.Fatalf("decode outcome request: %v", err)
			}
			return outcome
		}
	}
	t.Fatal("worker did not report a job outcome")
	return protocol.Outcome{}
}

// logSent returns everything the job's commands wrote, as it reached the host.
func logSent(t *testing.T, server *project) string {
	t.Helper()
	log := &strings.Builder{}
	for _, request := range server.calls() {
		if !strings.HasSuffix(request.path, "/records") {
			continue
		}
		var batch protocol.Batch
		if err := json.Unmarshal([]byte(request.body), &batch); err != nil {
			t.Fatalf("decode log batch: %v", err)
		}
		for _, record := range batch.Records {
			log.WriteString(record.Text + "\n")
		}
	}
	return log.String()
}

// Printing the inherited token must not expose a live credential to log readers.
func TestRunJob_MaskWorkerToken(t *testing.T) {
	t.Setenv(tokenVariable, "the-token")
	job := protocol.Job{
		Name:          "build",
		Attempt:       1,
		Started:       time.Now().UTC(),
		Commands:      []string{"printenv " + tokenVariable},
		MaxRetryDelay: time.Second,
	}
	to, server := serving(t, func(request call) *http.Response {
		if strings.HasSuffix(request.path, "/manifest") {
			return jsonResponse(http.StatusOK, manifestOf(t, job))
		}
		return jsonResponse(http.StatusOK, "{}")
	})
	errs := &bytes.Buffer{}

	if status := runJob(context.Background(), to, errs); status != 0 {
		t.Fatalf("worker exit = %d while printing token, want 0: %s", status, errs)
	}

	written := logSent(t, server)
	if strings.Contains(written, "the-token") {
		t.Error("stored output exposes the worker token")
	}
	if !strings.Contains(written, worker.Redacted) {
		t.Errorf("output %q omits redaction marker %s", written, worker.Redacted)
	}
}

// A stalled response body must return an error so the caller can retry.
func TestHost_BodyIdleTimeout(t *testing.T) {
	quiet := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer quiet.Close()
	to, err := newHost(environment{server: quiet.URL, token: "the-token", execution: "e-1"})
	if err != nil {
		t.Fatal(err)
	}
	to.idleTimeout = 50 * time.Millisecond

	response, err := to.sendFiles(context.Background(), cli.Request{Method: http.MethodGet, Path: []string{"files", "key"}})
	if err != nil {
		t.Fatalf("request a file: %v", err)
	}
	body := response.Body
	defer body.Close()
	read := make(chan error, 1)
	go func() {
		_, err := io.ReadAll(body)
		read <- err
	}()
	select {
	case err := <-read:
		if err == nil {
			t.Fatal("stalled body read returned success, want timeout")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("stalled body read did not time out within 10 seconds")
	}
}
