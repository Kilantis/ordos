//go:build integration

package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	accessstore "code.kilantis.com/ordos/internal/access/store"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/hooks"
	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

func attachVault(t *testing.T, s *server) {
	t.Helper()
	name, schema, err := accessstore.Schema("test_")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.database.Migrate(t.Context(), name, schema); err != nil {
		t.Fatal(err)
	}
	s.identities, err = accessstore.New(s.database, "test_")
	if err != nil {
		t.Fatal(err)
	}
	s.vault, err = accessstore.NewVault(s.database, "test_", []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	s.vault.SetSecretDeleteCheck(s.checkSecretDelete)
	s.vault.SetParameterDeleteCheck(s.checkParameterDelete)
}

func putTestSecrets(t *testing.T, s *server, values map[string]string) {
	t.Helper()
	if s.vault == nil {
		attachVault(t, s)
	}
	for name, value := range values {
		if err := s.vault.PutSecret(t.Context(), name, value, "test-operator", true); err != nil {
			t.Fatal(err)
		}
	}
}

func captureTestAttemptSecrets(t *testing.T, l *launcher, database *db.Database, id string, values map[string]string) {
	t.Helper()
	s := &server{database: database}
	putTestSecrets(t, s, values)
	l.vault = s.vault
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	if _, err := l.vault.CaptureAttemptValues(t.Context(), id, names, nil); err != nil {
		t.Fatal(err)
	}
}

func TestSecrets_DeletePreservesUnfinishedRunSnapshot(t *testing.T) {
	s := definitionServer(t)
	attachVault(t, s)
	if err := s.vault.PutSecret(t.Context(), "build-key", "private-value", "operator", true); err != nil {
		t.Fatal(err)
	}
	draft := createDraft(t, s)
	draft.Definitions.Workflows["build"] = api.WorkflowSpec{Steps: []api.WorkflowStep{{Name: "compile", Before: "prepare"}}, Jobs: map[string]api.WorkflowJob{"prepare": {Image: "alpine", Commands: []definitions.Command{{Run: new("true")}}, Env: map[string]api.WorkflowValue{"TOKEN": {Secret: new("build-key")}}}}}
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusOK)
	original, err := s.engine.GetWorkflow(t.Context(), "build")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.vault.DeleteSecret(t.Context(), "build-key", "operator"); !errors.Is(err, access.ErrSecretInUse) {
		t.Fatalf("published secret deleted: %v", err)
	}
	run, err := s.engine.CreateRun(t.Context(), workflow.RunRequest{WorkflowID: "build", Element: workflow.Element{Type: "repo", ID: "one"}})
	if err != nil {
		t.Fatal(err)
	}
	draft = createDraft(t, s)
	job := draft.Definitions.Workflows["build"].Jobs["prepare"]
	job.Env = nil
	draft.Definitions.Workflows["build"].Jobs["prepare"] = job
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusOK)
	if err := s.vault.DeleteSecret(t.Context(), "build-key", "operator"); !errors.Is(err, access.ErrSecretInUse) || !strings.Contains(err.Error(), run.ID) {
		t.Fatalf("run snapshot not protected: %v", err)
	}
	if err := s.engine.CancelRun(t.Context(), run.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.vault.DeleteSecret(t.Context(), "build-key", "operator"); err != nil {
		t.Fatalf("completed run retained dependency: %v", err)
	}
	// A request that read the old definition before publication/deletion must
	// not introduce a fresh dependency after deletion has committed.
	repository, err := workflowstore.New[definitions.Job](s.database, workflowTablePrefix, workflow.QueuePolicy{})
	if err != nil {
		t.Fatal(err)
	}
	repository.SetRunInitializer(s.checkRunReferencesTx)
	stale := run
	stale.ID = "stale-request"
	if err := repository.CreateRun(t.Context(), stale, original.Spec); err == nil {
		t.Fatal("stale admission accepted a deleted secret")
	}
	if _, err := repository.GetRun(t.Context(), stale.ID); !errors.Is(err, workflow.ErrNoRun) {
		t.Fatalf("failed admission left run: %v", err)
	}
}

func TestSecrets_WebhookUsesRotatedValueWithoutRestart(t *testing.T) {
	s := definitionServer(t)
	attachVault(t, s)
	if err := s.vault.PutSecret(t.Context(), "hook-key", "old-value", "operator", true); err != nil {
		t.Fatal(err)
	}
	draft := createDraft(t, s)
	draft.Definitions.Workflows["build"] = api.WorkflowSpec{Steps: []api.WorkflowStep{{Name: "compile"}}}
	draft.Definitions.Triggers["source"] = definitions.EndpointDeclaration{Path: "/api/v1/hooks/source", Proof: definitions.ProofDeclaration{Type: hooks.ProofToken, Header: "X-Proof", SecretRef: "hook-key"}, Triggers: map[string]hooks.Trigger{"push": {When: "false", Identifier: `"repo/one"`}}}
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusOK)
	deliver := func(value string, want int) {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, "/api/v1/hooks/source", strings.NewReader(`{"event":"ignored"}`))
		request.Header.Set("X-Proof", value)
		response := httptest.NewRecorder()
		s.receive(response, request)
		if response.Code != want {
			t.Fatalf("delivery=%d want%d %s", response.Code, want, response.Body)
		}
	}
	deliver("old-value", http.StatusAccepted)
	if err := s.vault.PutSecret(t.Context(), "hook-key", "new-value", "operator", false); err != nil {
		t.Fatal(err)
	}
	deliver("old-value", http.StatusForbidden)
	deliver("new-value", http.StatusAccepted)
	if err := s.vault.DeleteSecret(t.Context(), "hook-key", "operator"); !errors.Is(err, access.ErrSecretInUse) {
		t.Fatalf("published hook key deleted: %v", err)
	}
}

func TestSecrets_UnusedJobRetainsSecretDependency(t *testing.T) {
	s := definitionServer(t)
	putTestSecrets(t, s, map[string]string{"unused-key": "private-value"})
	draft := createDraft(t, s)
	draft.Definitions.Workflows["build"] = api.WorkflowSpec{
		Steps: []api.WorkflowStep{{Name: "work"}},
		Jobs: map[string]api.WorkflowJob{"unused": {
			Image: "alpine", Commands: []definitions.Command{{Run: new("true")}},
			Files: map[string]api.WorkflowFile{"/tmp/key": {WorkflowValue: api.WorkflowValue{Secret: new("unused-key")}}},
		}},
	}
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusOK)
	if err := s.vault.DeleteSecret(t.Context(), "unused-key", "operator"); !errors.Is(err, access.ErrSecretInUse) {
		t.Fatalf("unused job secret was deletable: %v", err)
	}
	draft = createDraft(t, s)
	delete(draft.Definitions.Workflows["build"].Jobs, "unused")
	draft = saveDraft(t, s, draft)
	draftAction(t, s, draft, "publish", http.StatusOK)
	if err := s.vault.DeleteSecret(t.Context(), "unused-key", "operator"); err != nil {
		t.Fatalf("removed job retained dependency: %v", err)
	}
}
