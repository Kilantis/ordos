//go:build integration

package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/configuration"
	"code.kilantis.com/ordos/internal/conversations"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/lifecycle"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

type conversationPage struct {
	Items         []conversations.Conversation
	NextPageToken string
}

func listConversations(t *testing.T, s *server, query string) []conversations.Conversation {
	t.Helper()
	return decode[conversationPage](t, call(t, s, "operator", "GET", "/api/v1/conversations"+query, nil, http.StatusOK)).Items
}

func onlyConversation(t *testing.T, s *server, query string) conversations.Conversation {
	t.Helper()
	items := listConversations(t, s, query)
	if len(items) != 1 {
		t.Fatalf("conversations of %q: %+v", query, items)
	}
	return items[0]
}

func readMessages(t *testing.T, s *server, id, query string) (texts []string, next int64, closed bool) {
	t.Helper()
	page := decode[struct {
		Items  []conversations.Numbered
		Next   int64
		Closed bool
	}](t, call(t, s, "operator", "GET", "/api/v1/conversations/"+id+"/messages"+query, nil, http.StatusOK))
	for _, message := range page.Items {
		texts = append(texts, message.Text)
	}
	return texts, page.Next, page.Closed
}

const turn = `{"command":0,"agent":"coder 1.0","first":1,"messages":[{"role":"user","text":"Fix it."},{"role":"agent","text":"Done."}]}`

func agentAttempt(t *testing.T, s *server, run workflow.Run, step, name string) contextJob {
	t.Helper()
	attachExecutions(t, s, run.ID)
	return startJob(t, s, run, step, 1, name, definitions.Job{Image: "agent", Commands: []definitions.Command{{Agent: new("agent"), Input: "acp", Prompt: definitions.Text("Fix it.")}, {Run: new("true")}}})
}

func TestConversations_WorkerAppendsToItsJobConversation(t *testing.T) {
	s := lifecycleServer(t, func(o *api.Options) { o.Authenticator = roleCallers{} })
	job := agentAttempt(t, s, startRun(t, s, "build", "one"), "work", "code")
	for range 2 {
		job.want(http.StatusOK, "POST", "/conversations", turn)
	}
	job.want(http.StatusBadRequest, "POST", "/conversations", `{"command":2,"first":1,"messages":[]}`)
	job.want(http.StatusBadRequest, "POST", "/conversations", `{"command":1,"first":1,"messages":[]}`)
	job.want(http.StatusBadRequest, "POST", "/conversations", `{"command":0,"first":9,"messages":[{"role":"agent","text":"late"}]}`)

	found := onlyConversation(t, s, "?run="+job.attempt.Spec.RunID)
	if found.Author != "wf:build:code" || found.ElementType != "ticket" || found.ElementID != "one" || found.Step != "work" || found.JobRunID != job.attempt.ID ||
		found.Source != conversations.ACP || found.Closed || found.Messages != 2 {
		t.Fatalf("conversation %+v", found)
	}
	texts, next, closed := readMessages(t, s, found.ID, "?limit=1")
	if !slices.Equal(texts, []string{"Fix it."}) || next != 1 || closed {
		t.Fatalf("first page %q next=%d closed=%t", texts, next, closed)
	}

	// A failed close must leave both streams writable for recovery.
	failed := errors.New("close failed")
	err := s.executions.Log(job.attempt.ID).CloseWith(t.Context(), func(ctx context.Context, tx *sql.Tx, id string) error {
		if err := s.conversations.CloseTx(ctx, tx, id); err != nil {
			return err
		}
		return failed
	})
	if !errors.Is(err, failed) || onlyConversation(t, s, "").Closed {
		t.Fatalf("failed close: %v", err)
	}
	job.want(http.StatusOK, "POST", "/conversations", turn)
	// Closing the execution log also closes any open conversations.
	s.launcher = &launcher{lifetime: t.Context(), engine: s.engine, executions: s.executions, files: s.launcher.files, conversations: s.conversations,
		maxRunLogBytes: 1 << 20, log: s.log, wake: func() {}}
	s.launcher.closeLog(job.attempt.ID)
	job.want(http.StatusConflict, "POST", "/conversations", `{"command":0,"first":3,"messages":[{"role":"agent","text":"late"}]}`)
	job.want(http.StatusConflict, "POST", "/conversations", `{"command":0,"first":1,"messages":[]}`)
	s.archiveConversations(t.Context())
	if texts, _, closed := readMessages(t, s, found.ID, "?after=1"); !slices.Equal(texts, []string{"Done."}) || !closed {
		t.Fatalf("after the job %q closed=%t", texts, closed)
	}
}

func TestConversations_UploadsBelongToARunOrAnElement(t *testing.T) {
	s, draft := rolesServer(t, viewers, nil)
	publishAs(t, s, "operator", draft, http.StatusOK)
	run := startRun(t, s, "nightly", "one")
	send := func(token, place string, status int) []byte {
		t.Helper()
		return rawRequestAs(t, s, token, "POST", "/api/v1/conversations", "application/json", []byte(`{"title":"By hand",`+place+`"messages":[{"role":"agent","text":"Done."}]}`), status)
	}
	upload := decode[conversations.Conversation](t, send("user", `"runId":"`+run.ID+`",`, http.StatusCreated))
	rawRequestAs(t, s, "viewer", "GET", "/api/v1/conversations/"+upload.ID+"/messages", "", nil, http.StatusOK)
	if upload.Author != "sa:user" || upload.ElementID != "one" || upload.Workflow != "nightly" || upload.RunID != run.ID || !upload.Closed || upload.Source != conversations.Upload {
		t.Errorf("attached to a run: %+v", upload)
	}
	upload = decode[conversations.Conversation](t, send("user", `"elementType":"ticket","elementId":"one",`, http.StatusCreated))
	if upload.ElementID != "one" || upload.RunID != "" {
		t.Errorf("attached to an element: %+v", upload)
	}
	send("user", `"runId":"none",`, http.StatusNotFound)
	send("user", `"elementType":"ticket","elementId":"none",`, http.StatusNotFound)
	send("user", `"elementType":"ticket",`, http.StatusBadRequest)
	send("user", `"runId":"`+run.ID+`","elementType":"ticket","elementId":"one",`, http.StatusBadRequest)
	send("user", "", http.StatusBadRequest)
	send("viewer", `"runId":"`+run.ID+`",`, http.StatusForbidden)

	// A job adds to its own run, with the roles of the job.
	job := startAttempt(t, s, run, "work", 1, "import", objects.Access{})
	send(job.token, "", http.StatusForbidden)
	writer := access.CustomRole{Name: "archivist", Permissions: []access.Permission{access.ConversationsCreate, access.ConversationsList, access.ConversationsGet}}
	if err := s.identities.PutRole(t.Context(), writer, true); err != nil {
		t.Fatal(err)
	}
	grant := func(elementType string) {
		t.Helper()
		roles := []access.Binding{{Principal: "wf:nightly", Roles: []access.Assignment{{Role: "archivist", Condition: access.Condition{ElementType: elementType}}}}}
		if err := s.identities.EditBindingSet(t.Context(), access.BindingScope{Principal: "wf:nightly"}, access.BindingEdit{Replace: &roles}, access.Caller{ID: "operator", Roles: access.Everywhere(access.RoleOperator)}); err != nil {
			t.Fatal(err)
		}
	}
	grant("ticket")
	upload = decode[conversations.Conversation](t, send(job.token, "", http.StatusCreated))
	if upload.Author != "wf:nightly:import" || upload.Job != "import" || upload.Step != "work" || upload.JobRunID != job.attempt.ID {
		t.Errorf("added by a job: %+v", upload)
	}
	read := func(path string, status int) {
		t.Helper()
		rawRequestAs(t, s, job.token, "GET", "/api/v1/conversations"+path, "", nil, status)
	}
	read("?elementType=ticket", http.StatusOK)
	read("", http.StatusForbidden)
	read("/"+upload.ID, http.StatusOK)
	grant("branch")
	send(job.token, "", http.StatusForbidden)
	read("/"+upload.ID, http.StatusForbidden)
	read("/"+upload.ID+"/messages", http.StatusForbidden)
	read("/none", http.StatusNotFound)

	if got := len(listConversations(t, s, "?elementType=ticket&elementId=one&source=upload")); got != 3 {
		t.Errorf("%d conversations uploaded", got)
	}
	setSettings(s, func(settings *configuration.Settings) { settings.Lifecycle.Limits.Conversations.ConversationMiB = 1 })
	large := `{"title":"Large","runId":"` + run.ID + `","messages":[` + strings.TrimSuffix(strings.Repeat(`{"role":"agent","text":"`+strings.Repeat("a", 100<<10)+`"},`, 11), ",") + `]}`
	rawRequestAs(t, s, "user", "POST", "/api/v1/conversations", "application/json", []byte(large), http.StatusRequestEntityTooLarge)
}

func TestConversations_FollowTheLifecycle(t *testing.T) {
	s := lifecycleServer(t, func(o *api.Options) { o.Authenticator = roleCallers{} })
	job := agentAttempt(t, s, startRun(t, s, "build", "one"), "work", "code")
	rule := lifecycle.Rule{Kind: lifecycle.Conversations, EntryUnchangedFor: new(lifecycle.Age(24 * time.Hour))}
	job.want(http.StatusOK, "POST", "/conversations", turn)
	if removed := after(t, s, 48*time.Hour, rule); removed != 0 {
		t.Fatalf("deleted %d open conversations", removed)
	}
	if err := s.executions.Log(job.attempt.ID).CloseWith(t.Context(), s.conversations.CloseTx); err != nil {
		t.Fatal(err)
	}
	if removed := after(t, s, 48*time.Hour, rule); removed != 0 {
		t.Fatalf("deleted %d conversations of a running run", removed)
	}
	job.finish()
	s.archiveConversations(t.Context())

	// Deleting the run leaves its conversations.
	if removed := after(t, s, 48*time.Hour, lifecycle.Rule{Kind: lifecycle.Runs, RunEndedFor: new(lifecycle.Age(24 * time.Hour))}); removed != 1 {
		t.Fatalf("deleted %d runs", removed)
	}
	found := onlyConversation(t, s, "?elementType=ticket&elementId=one")
	if texts, _, _ := readMessages(t, s, found.ID, ""); len(texts) != 2 {
		t.Fatalf("messages after the run was deleted: %q", texts)
	}
	if removed := after(t, s, 12*time.Hour, rule); removed != 0 {
		t.Fatalf("deleted %d recent conversations", removed)
	}
	if removed := after(t, s, 48*time.Hour, rule); removed != 1 {
		t.Fatalf("deleted %d old conversations", removed)
	}
	call(t, s, "operator", "GET", "/api/v1/conversations/"+found.ID, nil, http.StatusNotFound)
}

func TestConversations_DeletingATrialDeletesItsConversations(t *testing.T) {
	s, draft := trialServer(t)
	trial := try(t, s, draft, nil)
	run, err := s.engine.GetRun(t.Context(), trial.ID)
	if err != nil {
		t.Fatal(err)
	}
	job := agentAttempt(t, s, run, "plan", "setup")
	job.want(http.StatusOK, "POST", "/conversations", turn)
	if items := listConversations(t, s, ""); len(items) != 0 {
		t.Fatalf("a trial's conversation is listed with the others: %+v", items)
	}
	found := onlyConversation(t, s, "?run="+trial.ID)
	if found.Author != "wf:team/build:setup" || found.ElementType != workflow.TrialElementType {
		t.Fatalf("conversation of a trial: %+v", found)
	}
	uploaded := decode[conversations.Conversation](t, call(t, s, "operator", "POST", "/api/v1/conversations", api.NewConversation{Title: "Trial notes", ElementType: "trial", ElementID: trial.ID, Messages: []conversations.Message{{Role: conversations.Agent, Text: "Done."}}}, http.StatusCreated))
	job.finish()
	if removed := after(t, s, 48*time.Hour, lifecycle.Rule{Kind: lifecycle.Trials, RunEndedFor: new(lifecycle.Age(24 * time.Hour))}); removed != 1 {
		t.Fatalf("deleted %d trials", removed)
	}
	call(t, s, "operator", "GET", "/api/v1/conversations/"+uploaded.ID, nil, http.StatusNotFound)
	call(t, s, "operator", "GET", "/api/v1/conversations/"+found.ID, nil, http.StatusNotFound)
}

func TestConversations_UseTheTrialPrincipalForDraftRoles(t *testing.T) {
	s, _ := trialServer(t)
	draft := editTrialDraft(t, s, func(d *api.Definitions) {
		spec := d.Workflows["team/build"]
		spec.Roles = viewers
		setup := spec.Jobs["setup"]
		setup.Commands = []definitions.Command{{Agent: new("agent"), Input: "acp", Prompt: definitions.Text("Fix it.")}}
		spec.Jobs["setup"] = setup
		d.Workflows["team/build"] = spec
	})
	trial := try(t, s, draft, nil)
	attachExecutions(t, s, trial.ID)
	job := trialJob(t, s, trial, "plan", 1, "setup")
	job.want(http.StatusOK, "POST", "/conversations", turn)
	found := onlyConversation(t, s, "?run="+trial.ID)
	if found.Author != access.TrialPrincipal(trial.ID, "setup") {
		t.Fatalf("author %q", found.Author)
	}
}
