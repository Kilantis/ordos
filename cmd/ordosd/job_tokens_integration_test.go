//go:build integration

package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/execution/protocol"
	executionstore "code.kilantis.com/ordos/internal/execution/store"
	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

func TestJobToken_RenewalUsesCapturedIdentityAndEndsWithLogClosure(t *testing.T) {
	s := definitionServer(t)
	name, schema, err := executionSchema()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.database.Migrate(t.Context(), name, schema); err != nil {
		t.Fatal(err)
	}
	s.executions, err = executionstore.New(s.database, executionTablePrefix)
	if err != nil {
		t.Fatal(err)
	}
	s.launcher.signer, err = access.NewSigner(access.HS256, []byte("test-signing-key"))
	if err != nil {
		t.Fatal(err)
	}
	job := definitions.Job{Image: "alpine", Commands: []definitions.Command{{Run: new("true")}}}
	if err := s.engine.AddWorkflow(t.Context(), "build", workflow.Spec[definitions.Job]{Steps: []workflow.Step[definitions.Job]{{Name: "compile", Jobs: []workflow.Job[definitions.Job]{{Name: "job", Spec: job}}}}}); err != nil {
		t.Fatal(err)
	}
	run, err := s.engine.CreateRun(t.Context(), workflow.RunRequest{WorkflowID: "build", Element: workflow.Element{Type: "repo", ID: "one"}})
	if err != nil {
		t.Fatal(err)
	}
	store, err := workflowstore.New[definitions.Job](s.database, workflowTablePrefix, workflow.QueuePolicy{})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	attempt := workflow.JobRun[definitions.Job]{ID: "renew-attempt", Spec: workflow.JobRunSpec[definitions.Job]{RunID: run.ID, WorkflowID: "build", StepName: "compile", JobName: "job", StepEntry: 1, Attempt: 1, Element: workflow.Element{Type: "repo", ID: "one"}, Job: job}, Status: workflow.JobRunStatus{State: workflow.JobRunRunning, StateSince: at, StartedAt: at}}
	if err := store.CreateJobRuns(t.Context(), []workflow.JobRun[definitions.Job]{attempt}); err != nil {
		t.Fatal(err)
	}
	refresh, err := s.executions.IssueRefresh(t.Context(), attempt.ID, at)
	if err != nil {
		t.Fatal(err)
	}
	request := func(id, credential string, status int) protocol.JobToken {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"refreshToken": credential})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/jobRuns/"+id+"/token", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		s.api.ServeHTTP(response, req)
		if response.Code != status {
			t.Fatalf("renewal status %d: %s", response.Code, response.Body.String())
		}
		if status != http.StatusOK {
			if strings.Contains(response.Body.String(), credential) {
				t.Fatal("refusal exposes credential")
			}
			return protocol.JobToken{}
		}
		if response.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("renewal response cacheable")
		}
		var result protocol.JobToken
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	request("another-attempt", refresh, http.StatusForbidden)
	request(attempt.ID, strings.Repeat("x", 43), http.StatusForbidden)
	issued := request(attempt.ID, refresh, http.StatusOK)
	claims, err := s.launcher.signer.Parse(issued.Token, at)
	if err != nil || claims.Execution != attempt.ID || claims.Run != run.ID || claims.Element != "repo/one" {
		t.Fatalf("renewed identity: %+v, %v", claims, err)
	}
	if _, err := s.launcher.signer.Parse(issued.Token, at.Add(16*time.Minute)); err == nil {
		t.Fatal("renewed token has no short expiration")
	}
	status := workflow.JobRunSucceeded
	if err := store.UpdateJobRun(t.Context(), attempt.ID, workflow.JobRunRunning, workflow.JobRunUpdate{State: &status, StateSince: &at, EndedAt: &at}); err != nil {
		t.Fatal(err)
	}
	request(attempt.ID, refresh, http.StatusOK)
	if err := s.executions.Log(attempt.ID).Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	request(attempt.ID, refresh, http.StatusForbidden)
}
