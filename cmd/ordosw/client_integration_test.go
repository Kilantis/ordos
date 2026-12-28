//go:build integration

package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/execution/protocol"
)

// The test binary stands for the worker when a job calls it as ordos.
func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == clientName {
		main()
		return
	}
	os.Exit(m.Run())
}

func TestRunJob_StandardAPICommand(t *testing.T) {
	asked := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.URL.Path == "/api/v1/jobRuns/e-1/token" {
			_ = json.NewEncoder(w).Encode(protocol.JobToken{Token: "renewed", ExpiresAt: time.Now().Add(time.Hour)})
			return
		}
		asked <- r.Method + " " + r.URL.Path + " " + r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"wf:nightly:import","roles":[{"role":"viewer"}],"permissions":[],"proof":"job-token"}`))
	}))
	defer server.Close()
	t.Setenv(serverVariable, server.URL)
	t.Setenv(tokenVariable, "the-token")
	t.Setenv(refreshTokenVariable, "renew")
	t.Setenv(executionVariable, "e-1")
	job := protocol.Job{Name: "build", Attempt: 1, Started: time.Now().UTC(), Commands: []string{"ordos --version", "ordos whoami"}, MaxRetryDelay: time.Second}
	to, project := serving(t, func(request call) *http.Response {
		if strings.HasSuffix(request.path, "/manifest") {
			return jsonResponse(http.StatusOK, manifestOf(t, job))
		}
		return jsonResponse(http.StatusOK, "{}")
	})
	errs := &bytes.Buffer{}
	if status := runJob(t.Context(), to, errs); status != 0 {
		t.Fatalf("worker exit %d: %s", status, errs)
	}
	written := logSent(t, project)
	select {
	case got := <-asked:
		if got != "GET /api/v1/auth/me Bearer renewed" {
			t.Errorf("asked %s", got)
		}
	default:
		t.Fatalf("no request: %s", written)
	}
	if !strings.Contains(written, "ordos "+version) || !strings.Contains(written, "wf:nightly:import") {
		t.Errorf("log %q", written)
	}
}
