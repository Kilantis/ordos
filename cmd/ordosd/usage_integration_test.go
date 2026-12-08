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

func TestUsage_WorkerReportsPersistAndReplayAfterCompletion(t *testing.T) {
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
	runs, err := workflowstore.New[definitions.Job](s.database, workflowTablePrefix, workflow.QueuePolicy{})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	attempt := workflow.JobRun[definitions.Job]{ID: "usage-attempt", Spec: workflow.JobRunSpec[definitions.Job]{RunID: "run", WorkflowID: "build", StepName: "test", StepEntry: 1, JobName: "compile", Attempt: 1}, Status: workflow.JobRunStatus{State: workflow.JobRunRunning, StateSince: now, StartedAt: now}}
	definition := workflow.Spec[definitions.Job]{Steps: []workflow.Step[definitions.Job]{{Name: "test", Jobs: []workflow.Job[definitions.Job]{{Name: "compile"}}}}}
	if err := runs.CreateWorkflow(t.Context(), "build", definition); err != nil {
		t.Fatal(err)
	}
	if err := runs.CreateRun(t.Context(), workflow.Run{ID: "run", Spec: workflow.RunSpec{WorkflowID: "build"},
		Status: workflow.RunStatus{State: workflow.RunRunning, Step: "test", StepEntry: 1, CreationTime: now, StartTime: now, StepSince: now}}, definition); err != nil {
		t.Fatal(err)
	}
	if err := runs.CreateJobRuns(t.Context(), []workflow.JobRun[definitions.Job]{attempt}); err != nil {
		t.Fatal(err)
	}
	signer, err := access.NewSigner(access.HS256, []byte("test-signing-key"))
	if err != nil {
		t.Fatal(err)
	}
	token, err := signer.Issue(access.Job{Execution: attempt.ID}, now)
	if err != nil {
		t.Fatal(err)
	}
	first := protocol.UsageReport{ID: strings.Repeat("a", 32), Usage: protocol.Usage{Tokens: &protocol.TokenUsage{Model: "model-a", Counts: map[string]int64{"input": 123, "output": 7}}}}
	send := func(report protocol.UsageReport, status int) {
		t.Helper()
		encoded, err := json.Marshal(report)
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(http.MethodPost, "/api/v1/jobRuns/"+attempt.ID+"/usage", bytes.NewReader(encoded))
		request.Header.Set("Authorization", "Bearer "+token)
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		s.api.ServeHTTP(response, request)
		if response.Code != status {
			t.Fatalf("report usage=%d want%d: %s", response.Code, status, response.Body.String())
		}
	}
	send(first, http.StatusOK)
	second := protocol.UsageReport{ID: strings.Repeat("b", 32), Usage: protocol.Usage{Counts: map[string]float64{"seconds": 1.25}}}
	send(second, http.StatusOK)
	ambiguous := second
	ambiguous.ID = strings.Repeat("e", 32)
	ambiguous.Tokens = first.Tokens
	send(ambiguous, http.StatusBadRequest)
	if err := s.executions.Log(attempt.ID).Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	ended := workflow.JobRunSucceeded
	if err := runs.UpdateJobRun(t.Context(), attempt.ID, workflow.JobRunRunning, workflow.JobRunUpdate{State: &ended, StateSince: &now, EndedAt: &now}); err != nil {
		t.Fatal(err)
	}
	s.executions, err = executionstore.New(s.database, executionTablePrefix)
	if err != nil {
		t.Fatal(err)
	}
	send(first, http.StatusOK)
	changed := protocol.UsageReport{ID: first.ID, Usage: protocol.Usage{Counts: map[string]float64{"seconds": 999}}}
	send(changed, http.StatusConflict)
	second.ID = strings.Repeat("c", 32)
	send(second, http.StatusConflict)
	invalid := protocol.UsageReport{ID: strings.Repeat("d", 32), Usage: protocol.Usage{Tokens: &protocol.TokenUsage{Model: "model-a", Counts: map[string]int64{"input": -1}}}}
	send(invalid, http.StatusBadRequest)
	var page struct {
		Items []protocol.UsageReport
		Next  int64
	}
	data := definitionRequest(t, s, http.MethodGet, "/api/v1/runs/run/jobs/"+attempt.ID+"/usage?limit=1", nil, http.StatusOK)
	if err := json.Unmarshal(data, &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].ID != first.ID || page.Items[0].Tokens == nil || page.Items[0].Tokens.Counts["input"] != 123 {
		t.Fatalf("first usage page=%+v", page)
	}
	reports, next, err := s.executions.ListUsage(t.Context(), attempt.ID, page.Next, 200)
	if err != nil || len(reports) != 1 || reports[0].Counts["seconds"] != 1.25 || reports[0].Tokens != nil || next <= page.Next {
		t.Fatalf("remaining usage=%+v next=%d err=%v", reports, next, err)
	}
	for _, path := range []string{"/api/v1/runs/run/jobs/" + attempt.ID + "/usage", "/api/v1/jobRuns/another/usage"} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		if strings.Contains(path, "jobRuns") {
			request.Method = http.MethodPost
		}
		request.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		s.api.ServeHTTP(response, request)
		if response.Code != http.StatusForbidden {
			t.Fatalf("worker escaped execution authority: %d %s", response.Code, response.Body.String())
		}
	}
}
