//go:build integration

package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/blobstore"
	configurationstore "code.kilantis.com/ordos/internal/configuration/store"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/definitions"
	definitionsstore "code.kilantis.com/ordos/internal/definitions/store"
	elementstore "code.kilantis.com/ordos/internal/elements/store"
	"code.kilantis.com/ordos/internal/execution/protocol"
	executionstore "code.kilantis.com/ordos/internal/execution/store"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

func TestWorkerArtifacts_CompletedAttemptRejectsUnexpiredToken(t *testing.T) {
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	for _, schema := range []schema{workflowSchema, elementsSchema, executionSchema} {
		name, files, err := schema()
		if err != nil {
			t.Fatal(err)
		}
		if err := database.Migrate(t.Context(), name, files); err != nil {
			t.Fatal(err)
		}
	}
	disk, err := blobstore.OnDisk(blobstore.Disk{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = disk.Close() })
	store, err := workflowstore.New[definitions.Job](database, workflowTablePrefix, workflow.QueuePolicy{})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	element := workflow.Element{Type: "branch", ID: "main"}
	attempt := workflow.JobRun[definitions.Job]{
		ID: "attempt-1",
		Spec: workflow.JobRunSpec[definitions.Job]{
			RunID: "run-1", WorkflowID: "build", StepName: "test", StepEntry: 1,
			JobName: "compile", Attempt: 1, Element: element,
			Job: definitions.Job{Access: objects.Access{Write: objects.WriteAccess{Files: true}}, Commands: []definitions.Command{{Run: new("true")}}, Env: map[string]string{"BUILD_MODE": "release"}},
		},
		Status: workflow.JobRunStatus{State: workflow.JobRunRunning, StateSince: now, StartedAt: now},
	}
	definition := workflow.Spec[definitions.Job]{Steps: []workflow.Step[definitions.Job]{{Name: "test", Jobs: []workflow.Job[definitions.Job]{{Name: "compile", Spec: attempt.Spec.Job}}}}}
	if err := store.CreateWorkflow(t.Context(), "build", definition); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateRun(t.Context(), workflow.Run{ID: "run-1", Spec: workflow.RunSpec{WorkflowID: "build", Element: element},
		Status: workflow.RunStatus{State: workflow.RunRunning, Step: "test", StepEntry: 1, CreationTime: now, StartTime: now, StepSince: now}}, definition); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateJobRuns(t.Context(), []workflow.JobRun[definitions.Job]{attempt}); err != nil {
		t.Fatal(err)
	}
	signer, err := access.NewSigner(access.HS256, []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	token, err := signer.Issue(access.Job{
		Execution: attempt.ID, Run: "run-1", Element: "branch/main",
		Step: "test", Name: "compile",
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	// Completion must deny access while the short-lived token remains valid.
	if _, err := signer.Parse(token, now.Add(time.Minute)); err != nil {
		t.Fatalf("valid access token: %v", err)
	}
	guard, err := access.NewGuard("http://project.example")
	if err != nil {
		t.Fatal(err)
	}
	executions, err := executionstore.New(database, executionTablePrefix)
	if err != nil {
		t.Fatal(err)
	}
	if err = database.Write(t.Context(), func(tx *sql.Tx) error {
		return executions.CaptureRunContextTx(t.Context(), tx, "run-1", corpus.DefaultLanguages())
	}); err != nil {
		t.Fatal(err)
	}
	s := &server{
		executions: executions,
		database:   database,
		workflows:  store,
		log:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		engine:     workflow.New[definitions.Job](nil, store, workflow.Config{}),
		launcher:   &launcher{files: disk.Files()},
	}
	s.elementRecords, err = elementstore.New(database, workflowTablePrefix)
	if err != nil {
		t.Fatal(err)
	}
	migrateContext(t, database)
	s.openContext(disk.Files())
	handler, err := api.New(api.Options{
		Settings: &configurationstore.Store{},
		Corpus:   &corpusPort{server: s},
		Guard:    guard, Signer: signer, Authenticator: testOperatorAuthenticator{},
		Engine:              &enginePort{server: s},
		WorkflowDefinitions: &workflowDefinitionsPort{server: s},
		DefinitionsDrafts:   &definitionsPort{server: s},
		DefinitionsTriggers: &definitionsstore.Store{},
		Project:             &projectPort{server: s},
		Logs:                &logsPort{server: s},
		TriggerCalls:        &triggerCallsPort{},
		Health:              &healthPort{server: s},
		Selftest:            &selftestPort{server: s},
		Jobs:                &jobsPort{server: s},
		Files:               &filesPort{server: s},
		Layers:              s.layers,
		Activity:            s.activity,
		Conversations:       &conversationsPort{Store: s.conversations, server: s},
		Usage:               &usagePort{server: s},
		Workers:             &workers{},
		MaxArtifactBytes:    64 << 20,
		Log:                 s.log,
	})
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, media string, body []byte, status int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, path, bytes.NewReader(body))
		if method == http.MethodPut {
			r.Header.Set("If-None-Match", "*")
		}
		r.Header.Set("Authorization", "Bearer "+token)
		if media != "" {
			r.Header.Set("Content-Type", media)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: status %d, want %d: %s", method, path, w.Code, status, w.Body.String())
		}
		if status == http.StatusForbidden {
			var failure api.Failure
			if err := json.Unmarshal(w.Body.Bytes(), &failure); err != nil {
				t.Fatalf("decode artifact refusal: %v", err)
			}
			if failure.ErrorCode != api.Forbidden {
				t.Fatalf("artifact refusal code = %s, want FORBIDDEN", failure.ErrorCode)
			}
		}
		return w.Body.Bytes()
	}
	// Invalid reports are rejected using the stored attempt, before recording
	// worker contact or writing logs. No manifest request precedes these calls.
	for _, test := range []struct{ field, body string }{
		{"stream", `{"attempt":1,"number":2,"records":[{"type":"output","stream":"syslog","text":"hello"}]}`},
		{"command", `{"attempt":1,"number":2,"records":[{"type":"output","command":4,"stream":"stdout","text":"hello"}]}`},
		{"text", `{"attempt":1,"number":2,"records":[{"type":"output","stream":"stdout","text":"one\ntwo"}]}`},
		{"attempt", `{"attempt":2,"number":2,"records":[{"type":"output","stream":"stdout","text":"hello"}]}`},
	} {
		t.Run(test.field, func(t *testing.T) {
			body := request(http.MethodPost, "/api/v1/jobRuns/attempt-1/records", "application/json", []byte(test.body), http.StatusBadRequest)
			var failure api.Failure
			if err := json.Unmarshal(body, &failure); err != nil {
				t.Fatal(err)
			}
			if failure.ErrorCode != api.InvalidArgument || !strings.Contains(failure.Message, test.field) {
				t.Fatalf("record refusal = %+v, want invalid %s", failure, test.field)
			}
		})
	}
	before, err := executions.Log(attempt.ID).Progress(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !before.FirstContactAt.IsZero() {
		t.Fatalf("invalid reports recorded contact: %+v", before)
	}
	invalidRecords, err := executions.Log(attempt.ID).Records(t.Context())
	if err != nil || len(invalidRecords) != 0 {
		t.Fatalf("invalid reports stored records: %+v, %v", invalidRecords, err)
	}

	path := "/api/v1/jobRuns/attempt-1/files/" + key64("built")
	request(http.MethodPut, path, "application/octet-stream", []byte("original"), http.StatusCreated)
	if got := request(http.MethodGet, path, "", nil, http.StatusOK); string(got) != "original" {
		t.Fatal("stored bytes changed")
	}

	ended := workflow.JobRunSucceeded
	if err := store.UpdateJobRun(t.Context(), attempt.ID, workflow.JobRunRunning, workflow.JobRunUpdate{State: &ended, StateSince: &now, EndedAt: &now}); err != nil {
		t.Fatal(err)
	}
	request(http.MethodPut, path, "application/octet-stream", []byte("replacement"), http.StatusForbidden)
	request(http.MethodGet, path, "", nil, http.StatusForbidden)
	// Read through the catalogue as a later attempt sharing this element, not through the denied token.
	content, _, err := s.objects.Open(t.Context(), objects.Address{Namespace: objects.Layer("branch/main"), Key: "built"}, "", objects.Range{Length: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer content.Close()
	got, err := io.ReadAll(content)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "original" {
		t.Fatal("completed attempt overwrote the element artifact")
	}
	if _, err := signer.Parse(token, time.Now()); err != nil {
		t.Fatalf("token expired instead of lifecycle denial: %v", err)
	}
	manifestBody := request(http.MethodGet, "/api/v1/jobRuns/attempt-1/manifest", "", nil, http.StatusOK)
	var manifest protocol.Job
	if err := json.Unmarshal(manifestBody, &manifest); err != nil {
		t.Fatal(err)
	}
	if len(manifest.Environment) != 1 || manifest.Environment[0] != "BUILD_MODE" {
		t.Fatalf("manifest environment = %v, want BUILD_MODE", manifest.Environment)
	}
	batch := []byte(`{"attempt":1,"number":1,"records":[
		{"type":"job","attempt":1,"started":"2026-09-07T10:00:00Z","commands":["true"]},
		{"type":"output","command":0,"stream":"stdout","text":"final output"}
	]}`)
	request(http.MethodPost, "/api/v1/jobRuns/attempt-1/records", "application/json", batch, http.StatusOK)
	request(http.MethodPost, "/api/v1/jobRuns/attempt-1/outcome", "application/json", []byte(`{"status":0}`), http.StatusOK)
	duplicate := request(http.MethodPost, "/api/v1/jobRuns/attempt-1/outcome", "application/json", []byte(`{"status":1}`), http.StatusBadRequest)
	if !bytes.Contains(duplicate, []byte("outcome already recorded")) {
		t.Fatalf("duplicate outcome refusal = %s", duplicate)
	}
	progress, err := executions.Log(attempt.ID).Progress(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if progress.Outcome == nil || progress.Outcome.Status == nil || *progress.Outcome.Status != 0 {
		t.Fatalf("want first late outcome preserved, got %+v", progress.Outcome)
	}
	storedRecords, err := executions.Log(attempt.ID).Records(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(storedRecords) != 2 || storedRecords[1].Text != "final output" {
		t.Fatalf("late records = %+v", storedRecords)
	}

	if err := executions.Log(attempt.ID).Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	request(http.MethodGet, "/api/v1/jobRuns/attempt-1/manifest", "", nil, http.StatusForbidden)
}
