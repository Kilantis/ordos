package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/corpus"
	corpusstore "code.kilantis.com/ordos/internal/corpus/store"
	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/layers"
	"code.kilantis.com/ordos/internal/selftest"
	"code.kilantis.com/ordos/internal/workflow"
)

// Fixed time makes token expiration deterministic.
var testTime = time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)

// testOrigin is ordos origin used by authentication checks.
const testOrigin = "https://ordos.example"

// testProject implements API ports with configurable fixtures and recorded calls.
type testProject struct {
	runtimeSettings api.Settings
	authentication  api.Authentication
	api.Usage
	api.DefinitionsDrafts
	api.DefinitionsTriggers
	api.WorkflowDefinitions
	runs           map[string]workflow.Run
	query          workflow.RunQuery
	attempts       []api.JobRun
	attemptQueries []workflow.JobRunQuery
	attemptNext    string
	logID          string
	logQuery       api.LogQuery
	logPage        *api.LogPage
	// history contains engine events in append order.
	history []workflow.HistoryEntry
	created workflow.RunRequest
	acted   []string
	// grace records the requested duration before the runtime applies its minimum.
	stopped bool
	grace   *time.Duration

	resumeFails error
	pauseFails  error

	parameters     []access.Parameter
	parameterActor string

	// jobRoles are the running job's; without them the job has ended.
	jobRoles  []access.Role
	jobCalls  []activity.Call
	resources string
	manifest  protocol.Job
	logged    []protocol.Batch
	ended     []protocol.Outcome

	triggerCalls []api.TriggerCall
	health       []api.Component
	// workers maps architectures to binary bytes; arch records the last lookup.
	workers map[string][]byte
	arch    string

	panics bool
	roles  []access.Role
	// permissions, when set, is the caller's resolved permission set and
	// replaces the roles' grants, the way a custom role does.
	permissions []access.Permission
	// condition limits every role and permission.
	condition     access.Condition
	callerID      string
	proof         access.Proof
	authenticated bool
	// authErr overrides authentication with a configured error.
	authErr   error
	serverLog *bytes.Buffer
}

func (f *testProject) CreateRun(_ context.Context, request workflow.RunRequest) (workflow.Run, error) {
	f.created = request
	spec := workflow.RunSpec{
		WorkflowID: request.WorkflowID,
		StartStep:  request.StartStep,
		Element:    request.Element,
		Events:     request.Events,
	}
	if request.Priority != nil {
		spec.Priority = *request.Priority
	}
	return workflow.Run{ID: "r-1", Spec: spec, Status: workflow.RunStatus{State: workflow.RunQueued, CreationTime: testTime}}, nil
}

func (f *testProject) GetRun(_ context.Context, id string) (workflow.Run, error) {
	if f.panics {
		panic("store read failed")
	}
	run, found := f.runs[id]
	if !found {
		return workflow.Run{}, workflow.ErrNoRun
	}
	return run, nil
}

func (f *testProject) ListRuns(_ context.Context, q workflow.RunQuery) (workflow.Page[workflow.Run], error) {
	f.query = q
	page := workflow.Page[workflow.Run]{}
	for _, run := range f.runs {
		page.Items = append(page.Items, run)
	}
	if q.Cursor == "" {
		page.Next = "row-7"
	}
	return page, nil
}

// ListUsage answers an empty page: the usage route's own behavior under test is
// its run scoping, not the reports themselves.
func (f *testProject) ListUsage(context.Context, string, int64, int) ([]protocol.UsageReport, int64, error) {
	return nil, 0, nil
}

func (f *testProject) CancelRun(context.Context, string) error { return nil }
func (f *testProject) ResumeRun(context.Context, string) error { return f.resumeFails }

func (f *testProject) PauseRun(context.Context, string) error { return f.pauseFails }

// ListAttempts honors the ID filter so run-scoped job lookups behave as the
// store does: a job belongs to one run, and naming it under another finds
// nothing.
func (f *testProject) ListAttempts(_ context.Context, q workflow.JobRunQuery) (workflow.Page[api.JobRun], error) {
	f.attemptQueries = append(f.attemptQueries, q)
	if len(q.IDs) > 0 || q.StepEntry > 0 {
		var found []api.JobRun
		for _, attempt := range f.attempts {
			if (len(q.IDs) == 0 || slices.Contains(q.IDs, attempt.ID)) && (attempt.RunID == "" || attempt.RunID == q.RunID) && (q.StepEntry == 0 || attempt.StepEntry == q.StepEntry) {
				found = append(found, attempt)
			}
		}
		return workflow.Page[api.JobRun]{Items: found}, nil
	}
	if q.Cursor != "" {
		return workflow.Page[api.JobRun]{}, nil
	}
	return workflow.Page[api.JobRun]{Items: f.attempts, Next: f.attemptNext}, nil
}

// ListRunHistory supplies a first-page cursor to test continuation and rejection
// of cursors reused on another run.
func (f *testProject) ListRunHistory(_ context.Context, _ string, q workflow.HistoryQuery) (workflow.Page[workflow.HistoryEntry], error) {
	page := workflow.Page[workflow.HistoryEntry]{Items: f.history}
	if q.Cursor == "" {
		page.Next = "row-4"
	}
	return page, nil
}

func (f *testProject) StopStep(_ context.Context, _, _ string, grace *time.Duration) error {
	f.stopped = true
	f.grace = grace
	return nil
}

func (f *testProject) PauseWorkflow(context.Context, string) error      { return nil }
func (f *testProject) ResumeWorkflow(context.Context, string) error     { return nil }
func (f *testProject) CancelWorkflowRuns(context.Context, string) error { return nil }

func (f *testProject) GetStatus(context.Context) (workflow.EngineStatus, error) {
	return workflow.EngineStatus{Paused: true, Capacity: 4}, nil
}

func (f *testProject) Standby(context.Context, bool) error { return nil }
func (f *testProject) Resume(context.Context) error        { return nil }

func (f *testProject) ReadLog(_ context.Context, executionID string, q api.LogQuery) (api.LogPage, error) {
	f.logID, f.logQuery = executionID, q
	if f.logPage != nil {
		return *f.logPage, nil
	}
	return api.LogPage{Records: []protocol.Record{{Type: protocol.OutputRecord, Command: 0, Stream: protocol.Out, Text: "hello"}}, Next: 3}, nil
}

func (f *testProject) ListTriggerCalls(context.Context, api.TriggerCallQuery) (api.TriggerCallPage, error) {
	return api.TriggerCallPage{Items: f.triggerCalls}, nil
}

func (f *testProject) GetTriggerCall(_ context.Context, id string) (api.TriggerCall, error) {
	for _, call := range f.triggerCalls {
		if call.ID == id {
			return call, nil
		}
	}
	return api.TriggerCall{}, api.Refuse(api.NotFound, "trigger call not found")
}

func (f *testProject) Components(context.Context) []api.Component { return f.health }

// Start and Latest satisfy the installation-check port. Routes are exercised by
// the checks' own tests; these keep the shared server construction valid.
func (f *testProject) Start(context.Context) (selftest.Report, error) {
	return selftest.NewReport("check", selftest.DefaultImage, testTime), nil
}

func (f *testProject) Latest(context.Context) (selftest.Report, error) {
	return selftest.Report{}, api.ErrNoReport
}

func (f *testProject) ReadWorker(_ context.Context, arch string) ([]byte, error) {
	f.arch = arch
	binary, found := f.workers[arch]
	if !found {
		message := "unsupported worker architecture " + arch + "; available: amd64"
		return nil, api.Refuse(api.InvalidArgument, message,
			api.WithFieldViolations(api.FieldViolation{Field: "arch", Description: message}))
	}
	return binary, nil
}

func (f *testProject) IdentifyJob(_ context.Context, job access.Job) (access.Caller, error) {
	if f.jobRoles == nil {
		return access.Caller{}, api.Refuse(api.Forbidden, "the job has ended")
	}
	caller := access.Caller{ID: access.WorkflowPrincipal(job.Workflow, job.Name), Proof: access.ByJobToken, Job: job}
	for _, role := range f.jobRoles {
		caller.Roles = append(caller.Roles, access.Assignment{Role: role})
	}
	return caller, nil
}

func (f *testProject) RecordCall(_ context.Context, _ access.Job, call activity.Call) error {
	f.jobCalls = append(f.jobCalls, call)
	return nil
}

func (f *testProject) Manifest(context.Context, string) (protocol.Job, error) {
	return f.manifest, nil
}

func (f *testProject) Resources(context.Context, string) (func(io.Writer) error, error) {
	return func(out io.Writer) error {
		_, err := io.WriteString(out, f.resources)
		return err
	}, nil
}

func (f *testProject) AcceptRecords(_ context.Context, _ string, batch protocol.Batch) error {
	f.logged = append(f.logged, batch)
	return nil
}

func (f *testProject) SetAction(_ context.Context, _ string, action api.Action) error {
	f.acted = append(f.acted, action.Name)
	return nil
}

func (f *testProject) RecordOutcome(_ context.Context, _ string, outcome protocol.Outcome) error {
	f.ended = append(f.ended, outcome)
	return nil
}

// Identify returns the configured error or authenticates the fixture credential.
func (f *testProject) Identify(_ context.Context, presented, origin string) (access.Caller, error) {
	if f.authErr != nil {
		return access.Caller{}, f.authErr
	}
	if !f.authenticated || presented != "the-key" {
		return access.Caller{}, api.Refuse(api.Forbidden, "invalid credentials")
	}
	caller := access.Caller{ID: f.callerID, Proof: f.proof, Origin: origin}
	for _, role := range f.roles {
		caller.Roles = append(caller.Roles, access.Assignment{Role: role, Condition: f.condition})
	}
	if f.permissions != nil {
		caller.Grants = []access.Grant{{Assignment: access.Assignment{Condition: f.condition}, Permissions: f.permissions}}
	}
	return caller, nil
}

func (f *testProject) Entries(access.Caller) *corpusstore.Store { return nil }

func (f *testProject) JobEntries(context.Context, access.Job) (*corpusstore.Store, corpus.JobContext, error) {
	return nil, corpus.JobContext{}, errors.New("this fixture has no memory and no knowledge")
}

func (f *testProject) MaxEntryBytes(corpus.Collection) int { return 1 << 10 }

// newTestServer creates a server and signer using the fixture ports and fixed clock.
func newTestServer(t *testing.T, f *testProject, configure ...func(*api.Options)) (*api.Server, *access.Signer) {
	t.Helper()
	guard, err := access.NewGuard(testOrigin)
	if err != nil {
		t.Fatalf("create guard for %s: %v", testOrigin, err)
	}
	signer, err := access.NewSigner(access.HS256, []byte("a signing key"))
	if err != nil {
		t.Fatalf("create signer: %v", err)
	}
	if f.proof == "" {
		f.proof = access.ByServiceToken
	}
	f.serverLog = &bytes.Buffer{}
	opts := api.Options{
		Guard:               guard,
		Signer:              signer,
		Authenticator:       f,
		Authentication:      f.authentication,
		Roles:               func() api.Roles { value, _ := f.authentication.(api.Roles); return value }(),
		CLIAccess:           func() api.CLIAccess { value, _ := f.authentication.(api.CLIAccess); return value }(),
		APIURL:              testOrigin,
		Engine:              f,
		Project:             f,
		Logs:                f,
		Usage:               f,
		TriggerCalls:        f,
		DefinitionsTriggers: f,
		Settings:            f,
		Corpus:              f,
		Layers:              layers.New(nil, nil),
		Activity:            activity.New(nil),
		WorkflowDefinitions: f,
		DefinitionsDrafts:   f,
		Health:              f,
		Selftest:            f,
		Jobs:                f,
		Parameters:          f,
		Workers:             f,
		MaxArtifactBytes:    1 << 20,
		Now:                 func() time.Time { return testTime },
		Log:                 slog.New(slog.NewTextHandler(f.serverLog, nil)),
	}
	for _, change := range configure {
		change(&opts)
	}
	server, err := api.New(opts)
	if err != nil {
		t.Fatalf("create server: %v", err)
	}
	return server, signer
}

// requestJSON sends a request and decodes a JSON object response.
func requestJSON(t *testing.T, s *api.Server, method, target, body string, headers map[string]string) (int, map[string]any) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	request := httptest.NewRequest(method, target, reader)
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	answer := httptest.NewRecorder()
	s.ServeHTTP(answer, request)
	bodyFields := map[string]any{}
	if answer.Body.Len() > 0 {
		if err := json.Unmarshal(answer.Body.Bytes(), &bodyFields); err != nil {
			t.Fatalf("%s %s: status %d, invalid JSON response: %q", method, target, answer.Code, answer.Body.String())
		}
	}
	return answer.Code, bodyFields
}

// operatorHeaders supplies the fixture credential and allowed origin.
func operatorHeaders() map[string]string {
	return map[string]string{"Authorization": "Bearer the-key", "Origin": testOrigin}
}

func TestNew_MissingPort(t *testing.T) {
	// Missing dependencies fail at startup instead of on the first request.
	guard, _ := access.NewGuard(testOrigin)
	signer, _ := access.NewSigner(access.HS256, []byte("k"))
	_, err := api.New(api.Options{Guard: guard, Signer: signer, MaxArtifactBytes: 1})
	if err == nil {
		t.Fatal("New: want an error for missing dependencies")
	}
	if !strings.Contains(err.Error(), "Authenticator") {
		t.Errorf("error %q does not identify the missing Authenticator", err)
	}
}

func TestNew_RequiresPositiveArtifactLimit(t *testing.T) {
	guard, _ := access.NewGuard(testOrigin)
	signer, _ := access.NewSigner(access.HS256, []byte("k"))
	f := &testProject{}
	for _, limit := range []int64{-1, 0} {
		_, err := api.New(api.Options{
			Guard: guard, Signer: signer, Authenticator: f, Engine: f, Project: f,
			Logs: f, Usage: f, TriggerCalls: f, DefinitionsTriggers: f, WorkflowDefinitions: f, DefinitionsDrafts: f, Health: f, Selftest: f, Jobs: f, Workers: f, Settings: f, Corpus: f, Layers: layers.New(nil, nil), Activity: activity.New(nil),
			MaxArtifactBytes: limit,
		})
		if err == nil || !strings.Contains(err.Error(), "MaxArtifactBytes") {
			t.Fatalf("New with limit %d: got %v, want an error naming MaxArtifactBytes", limit, err)
		}
	}
}

func TestHealth_PublicResponse(t *testing.T) {
	// Monitors can read health without credentials.
	f := &testProject{health: []api.Component{{Name: "db", Up: true}, {Name: "storage", Up: false}}}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodGet, "/api/v1/health", "", nil)
	if status != http.StatusOK {
		t.Fatalf("unauthenticated health request: status %d, want 200", status)
	}
	if body["up"] != false {
		t.Errorf("health with unavailable storage: up=%v, want false", body["up"])
	}
	components, _ := body["components"].([]any)
	if len(components) != 2 {
		t.Fatalf("health component count: got %d, want 2", len(components))
	}
	// Public component data contains no backend location details.
	first, _ := components[0].(map[string]any)
	if len(first) != 2 {
		t.Errorf("component fields: got %v, want only name and up", first)
	}
}

func TestGuard_MissingPermission(t *testing.T) {
	// Permission args let clients explain the denied operation precisely.
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleViewer}}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodPost, "/api/v1/runs",
		`{"workflow":"w","element":{"type":"repo","id":"one"}}`, operatorHeaders())
	if status != http.StatusForbidden {
		t.Fatalf("viewer creating a run: status %d, want 403", status)
	}
	if body["errorCode"] != string(api.InsufficientPermission) {
		t.Errorf("error code: got %v, want %s", body["errorCode"], api.InsufficientPermission)
	}
	args, _ := body["args"].(map[string]any)
	if args["permission"] != string(access.RunsCreate) {
		t.Errorf("permission: got %v, want %s", args["permission"], access.RunsCreate)
	}
}

func TestGuard_JobActsWithItsRoles(t *testing.T) {
	// The operator's roles do not reach the job.
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleOperator}, jobRoles: []access.Role{access.RoleViewer}, runs: map[string]workflow.Run{}}
	server, signer := newTestServer(t, f)
	token, err := signer.Issue(access.Job{Execution: "e-1", Run: "r-1", Workflow: "nightly", Step: "build", Name: "compile"}, testTime)
	if err != nil {
		t.Fatalf("issue job token: %v", err)
	}
	headers := map[string]string{"Authorization": "Bearer " + token}
	for _, request := range []struct {
		method, path, body string
		status             int
		code               api.Code
		recorded           []activity.Call
	}{
		{method: "GET", path: "/runs", status: http.StatusOK,
			recorded: []activity.Call{{Resource: activity.StandardAPI, Operation: activity.Read, Key: "GET /runs", Outcome: activity.Retained}}},
		{method: "POST", path: "/runs", body: `{"workflow":"w","element":{"type":"repo","id":"one"}}`, status: http.StatusForbidden, code: api.InsufficientPermission,
			recorded: []activity.Call{{Resource: activity.StandardAPI, Operation: activity.Write, Key: "POST /runs", Outcome: activity.Refused}}},
		// The failure had no effect.
		{method: "GET", path: "/runs/none", status: http.StatusNotFound, code: api.NotFound},
	} {
		f.jobCalls = nil
		status, body := requestJSON(t, server, request.method, "/api/v1"+request.path, request.body, headers)
		if status != request.status || request.code != "" && body["errorCode"] != string(request.code) {
			t.Errorf("%s %s: %d %v, want %d %s", request.method, request.path, status, body, request.status, request.code)
		}
		if !reflect.DeepEqual(f.jobCalls, request.recorded) {
			t.Errorf("%s %s recorded %+v, want %+v", request.method, request.path, f.jobCalls, request.recorded)
		}
	}

	f.jobRoles, f.jobCalls = nil, nil
	if status, body := requestJSON(t, server, "GET", "/api/v1/runs", "", headers); status != http.StatusForbidden || body["errorCode"] != string(api.Forbidden) || f.jobCalls != nil {
		t.Errorf("an ended job: %d %v, recorded %v", status, body, f.jobCalls)
	}
}

func TestGuard_UnauthenticatedCaller(t *testing.T) {
	// Authentication failure must not become a missing-permission response.
	f := &testProject{authenticated: false}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodGet, "/api/v1/runs", "", map[string]string{"Authorization": "Bearer nobody"})
	if status != http.StatusForbidden {
		t.Fatalf("unauthenticated run request: status %d, want 403", status)
	}
	if body["errorCode"] != string(api.Forbidden) {
		t.Errorf("error code: got %v, want %s", body["errorCode"], api.Forbidden)
	}
}

func TestGuard_AuthenticationBackendFailure(t *testing.T) {
	// Backend failure is 500, not denied credentials. Sanitize private addresses
	// and secrets from the response while retaining the cause in operator logs.
	f := &testProject{authErr: errors.New(
		"reading the session at postgres://ordos:hunter2@10.0.0.5:5432/ordos: dial tcp 10.0.0.5:5432: connection refused")}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodGet, "/api/v1/runs", "", operatorHeaders())
	if status != http.StatusInternalServerError {
		t.Fatalf("authentication backend failure: status %d, want 500", status)
	}
	if body["errorCode"] != string(api.Internal) {
		t.Errorf("error code: got %v, want %s", body["errorCode"], api.Internal)
	}
	message, _ := body["message"].(string)
	for _, sensitiveValue := range []string{"hunter2", "10.0.0.5", "postgres"} {
		if strings.Contains(message, sensitiveValue) {
			t.Errorf("response %q exposes %q", message, sensitiveValue)
		}
	}
	if !strings.Contains(f.serverLog.String(), "hunter2") {
		t.Errorf("server log %q omits the underlying error", f.serverLog.String())
	}
}

func TestGuard_PreservesExplicitFailure(t *testing.T) {
	// Existing Failure values retain their category and retry metadata.
	f := &testProject{authErr: api.Refuse(api.RateLimited,
		"retry after 30s", api.WithRetryAfter(30))}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodGet, "/api/v1/runs", "", operatorHeaders())
	if status != http.StatusTooManyRequests {
		t.Fatalf("rate-limited request: status %d, want 429", status)
	}
	if body["errorCode"] != string(api.RateLimited) {
		t.Fatalf("error code: got %v, want %s", body["errorCode"], api.RateLimited)
	}
	details, _ := body["details"].([]any)
	if len(details) != 1 {
		t.Fatalf("error details: got %v, want one retry detail", body["details"])
	}
	detail, _ := details[0].(map[string]any)
	if detail["type"] != api.OfRetryInfo || detail["retryAfterSeconds"] != float64(30) {
		t.Errorf("retry detail: got %v, want a 30-second delay", detail)
	}
}

func TestGuard_LogsInvalidProofConfiguration(t *testing.T) {
	// Unknown proof types are internal configuration errors. A sanitized 500
	// must have a corresponding diagnostic in the server log.
	f := &testProject{authenticated: true, proof: access.Proof("unsupported-proof"),
		roles: []access.Role{access.RoleOperator}}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodGet, "/api/v1/runs", "", operatorHeaders())
	if status != http.StatusInternalServerError {
		t.Fatalf("unsupported proof type: status %d, want 500", status)
	}
	if body["errorCode"] != string(api.Internal) {
		t.Errorf("error code: got %v, want %s", body["errorCode"], api.Internal)
	}
	if !strings.Contains(f.serverLog.String(), "unsupported-proof") {
		t.Errorf("server log %q omits the unsupported proof type", f.serverLog.String())
	}
}

func TestGuard_SessionOriginChecks(t *testing.T) {
	// Mutation requests using session credentials require the interface origin.
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleOperator}, proof: access.BySession}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodPost, "/api/v1/runs",
		`{"workflow":"w","element":{"type":"repo","id":"one"}}`,
		map[string]string{"Authorization": "Bearer the-key", "Origin": "https://somewhere.else"})
	if status != http.StatusForbidden {
		t.Fatalf("cross-origin session mutation: status %d, want 403", status)
	}
	if body["errorCode"] != string(api.Forbidden) {
		t.Errorf("error code: got %v, want %s", body["errorCode"], api.Forbidden)
	}
	// Read-only session requests allow other origins.
	if status, _ := requestJSON(t, server, http.MethodGet, "/api/v1/runs", "",
		map[string]string{"Authorization": "Bearer the-key", "Origin": "https://somewhere.else"}); status != http.StatusOK {
		t.Errorf("cross-origin session read: status %d, want 200", status)
	}
}

func TestErrors_SchemaFailureFormat(t *testing.T) {
	// Schema errors use the same errorCode contract as handler failures,
	// without Huma's default problem-document fields.
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleOperator}}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodPost, "/api/v1/runs", `{"element":{"type":"repo","id":"one"}}`, operatorHeaders())
	if status < 400 || status >= 500 {
		t.Fatalf("missing required field: status %d, want 4xx", status)
	}
	if _, found := body["errorCode"]; !found {
		t.Fatalf("error response lacks errorCode: %v", body)
	}
	for _, field := range []string{"title", "detail", "status", "type"} {
		if _, found := body[field]; found {
			t.Errorf("unexpected framework field %q in response: %v", field, body)
		}
	}
	details, _ := body["details"].([]any)
	if len(details) == 0 {
		t.Fatalf("error response lacks field violation details: %v", body)
	}
	first, _ := details[0].(map[string]any)
	if first["type"] != "field_violations" {
		t.Errorf("detail type: got %v, want field_violations", first["type"])
	}
}

func TestErrors_CommonResponseFields(t *testing.T) {
	// Framework, router and guard errors expose only the declared failure fields.
	declared := map[string]bool{"errorCode": true, "message": true, "args": true, "details": true}
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleOperator}}
	server, _ := newTestServer(t, f)
	for _, test := range []struct {
		name           string
		method, target string
		body           string
		headers        map[string]string
	}{
		{"schema validation", http.MethodPost, "/api/v1/runs", `{"element":{"type":"repo","id":"one"}}`, operatorHeaders()},
		{"unknown route", http.MethodGet, "/api/v1/unknown", "", nil},
		{"unsupported method", http.MethodDelete, "/api/v1/health", "", nil},
		{"invalid credentials", http.MethodGet, "/api/v1/runs", "", map[string]string{"Authorization": "Bearer nobody"}},
	} {
		status, answer := requestJSON(t, server, test.method, test.target, test.body, test.headers)
		if status < 400 {
			t.Fatalf("%s: status %d, want an error", test.name, status)
		}
		for field := range answer {
			if !declared[field] {
				t.Errorf("%s: undeclared error field %q in %v", test.name, field, answer)
			}
		}
	}
}

func TestErrors_UnknownRoute(t *testing.T) {
	// Router-generated 404 responses also use the API failure format.
	f := &testProject{}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodGet, "/api/v1/nothing-of-the-kind", "", nil)
	if status != http.StatusNotFound {
		t.Fatalf("unknown route: status %d, want 404", status)
	}
	if body["errorCode"] != string(api.NotFound) {
		t.Errorf("error code: got %v, want %s", body["errorCode"], api.NotFound)
	}
}

func TestRecover_SanitizesPanicResponse(t *testing.T) {
	// Recovery supplies a structured 500 without disclosing the panic value.
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleOperator}, panics: true}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodGet, "/api/v1/runs/r-1", "", operatorHeaders())
	if status != http.StatusInternalServerError {
		t.Fatalf("handler panic: status %d, want 500", status)
	}
	if body["errorCode"] != string(api.Internal) {
		t.Fatalf("error code: got %v, want %s", body["errorCode"], api.Internal)
	}
	if message, _ := body["message"].(string); strings.Contains(message, "store read failed") {
		t.Errorf("response exposes the panic value: %q", message)
	}
}

func TestRunJobs_JobIdentity(t *testing.T) {
	// Job names can repeat across steps, so attempt addresses require both fields.
	f := &testProject{
		authenticated: true,
		roles:         []access.Role{access.RoleOperator},
		runs: map[string]workflow.Run{"r-1": {
			ID:     "r-1",
			Spec:   workflow.RunSpec{WorkflowID: "release", Element: workflow.Element{Type: "repo", ID: "one"}},
			Status: workflow.RunStatus{State: workflow.RunRunning, Step: "build", CreationTime: testTime},
		}},
		attempts: []api.JobRun{
			{ID: "j-1", StepName: "build", JobName: "compile", Number: 1, Status: workflow.JobRunStatus{State: workflow.JobRunFailed}},
			{ID: "j-2", StepName: "test", JobName: "compile", Number: 1, Status: workflow.JobRunStatus{State: workflow.JobRunRunning}},
		},
	}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodGet, "/api/v1/runs/r-1/jobs", "", operatorHeaders())
	if status != http.StatusOK {
		t.Fatalf("read run: status %d, want 200", status)
	}
	attempts, _ := body["jobs"].([]any)
	if len(attempts) != 2 {
		t.Fatalf("attempt count: got %d, want 2", len(attempts))
	}
	for _, item := range attempts {
		attempt, _ := item.(map[string]any)
		if attempt["step"] == "" || attempt["job"] == "" {
			t.Errorf("attempt %v lacks its step or job", attempt)
		}
	}
}

func TestRuns_DistinguishesStepEntries(t *testing.T) {
	// Re-entering a step restarts attempt numbering; entry IDs distinguish visits.
	f := &testProject{
		authenticated: true,
		roles:         []access.Role{access.RoleOperator},
		runs: map[string]workflow.Run{"r-1": {
			ID:     "r-1",
			Spec:   workflow.RunSpec{WorkflowID: "release", Element: workflow.Element{Type: "repo", ID: "one"}},
			Status: workflow.RunStatus{State: workflow.RunRunning, Step: "build", StepEntry: 3, CreationTime: testTime},
		}},
		attempts: []api.JobRun{
			{ID: "j-1", StepName: "build", StepEntry: 1, JobName: "compile", Number: 1, Status: workflow.JobRunStatus{State: workflow.JobRunSucceeded}},
			{ID: "j-2", StepName: "build", StepEntry: 3, JobName: "compile", Number: 1, Status: workflow.JobRunStatus{State: workflow.JobRunRunning}},
		},
	}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodGet, "/api/v1/runs/r-1", "", operatorHeaders())
	if status != http.StatusOK {
		t.Fatalf("read run: status %d, want 200", status)
	}
	// Current run state identifies the active entry independently of attempts.
	if body["stepEntry"] != float64(3) {
		t.Errorf("current step entry: got %v, want 3", body["stepEntry"])
	}
	// Run detail summarizes its steps but never carries the jobs list itself.
	if _, present := body["attempts"]; present {
		t.Fatal("run detail returned the jobs list")
	}
	if _, present := body["jobs"]; present {
		t.Fatal("run detail returned the jobs list")
	}
	f.attemptQueries = nil
	status, body = requestJSON(t, server, http.MethodGet, "/api/v1/runs/r-1/jobs", "", operatorHeaders())
	if status != http.StatusOK {
		t.Fatalf("list attempts: %d", status)
	}
	attempts, _ := body["jobs"].([]any)
	if len(attempts) != 2 {
		t.Fatalf("attempt count: got %d, want 2", len(attempts))
	}
	want := []float64{1, 3}
	for i, item := range attempts {
		attempt, _ := item.(map[string]any)
		if attempt["stepEntry"] != want[i] {
			t.Errorf("attempt %v: entry %v, want %v", attempt["id"], attempt["stepEntry"], want[i])
		}
	}
}

func TestRuns_NotFound(t *testing.T) {
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleOperator}, runs: map[string]workflow.Run{}}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodGet, "/api/v1/runs/r-9", "", operatorHeaders())
	if status != http.StatusNotFound {
		t.Fatalf("missing run: status %d, want 404", status)
	}
	if body["errorCode"] != string(api.NotFound) {
		t.Errorf("error code: got %v, want %s", body["errorCode"], api.NotFound)
	}
}

func TestRuns_RejectsPartialElementFilter(t *testing.T) {
	// Exact element filtering requires both type and ID; type-only is unsupported.
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleOperator}}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodGet, "/api/v1/runs?element=repo", "", operatorHeaders())
	if status != http.StatusBadRequest {
		t.Fatalf("partial element filter: status %d, want 400", status)
	}
	if body["errorCode"] != string(api.InvalidArgument) {
		t.Errorf("error code: got %v, want %s", body["errorCode"], api.InvalidArgument)
	}
}

func TestRuns_RepeatedStateParameter(t *testing.T) {
	// Preserve all exploded state values rather than silently narrowing the query.
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleViewer}}
	server, _ := newTestServer(t, f)
	status, _ := requestJSON(t, server, http.MethodGet, "/api/v1/runs?state=running&state=queued", "", operatorHeaders())
	if status != http.StatusOK {
		t.Fatalf("query with two states: status %d, want 200", status)
	}
	if len(f.query.States) != 2 {
		t.Fatalf("state filters: got %v, want two values", f.query.States)
	}
	if f.query.States[0] != workflow.RunRunning || f.query.States[1] != workflow.RunQueued {
		t.Errorf("state filters: got %v, want running and queued", f.query.States)
	}
}

func TestRuns_EndTimeBounds(t *testing.T) {
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleViewer}}
	server, _ := newTestServer(t, f)
	status, _ := requestJSON(t, server, http.MethodGet, "/api/v1/runs?endedFrom=2026-10-05T00:00:00Z&endedTo=2026-10-12T00:00:00Z", "", operatorHeaders())
	if status != http.StatusOK {
		t.Fatalf("end time bounds: status %d, want 200", status)
	}
	if want := time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC); !f.query.EndedFrom.Equal(want) || !f.query.EndedTo.Equal(want.AddDate(0, 0, 7)) {
		t.Fatalf("end time bounds: got %v to %v", f.query.EndedFrom, f.query.EndedTo)
	}
	status, _ = requestJSON(t, server, http.MethodGet, "/api/v1/runs?endedFrom=2026-10-12T00:00:00Z&endedTo=2026-10-05T00:00:00Z", "", operatorHeaders())
	if status != http.StatusBadRequest {
		t.Fatalf("inverted bounds: status %d, want 400", status)
	}
}

func TestRunEvents_StoppedStep(t *testing.T) {
	// Step-stop history distinguishes an operator's targeted stop from whole-run
	// cancellation, which produces the same canceled attempt states.
	f := &testProject{
		authenticated: true,
		roles:         []access.Role{access.RoleViewer},
		runs:          map[string]workflow.Run{"r-1": {ID: "r-1", Status: workflow.RunStatus{CreationTime: testTime}}},
		history: []workflow.HistoryEntry{
			{At: testTime, Kind: workflow.HistoryStepEntered, Step: "test"},
			{At: testTime, Kind: workflow.HistoryJobRunEnded, Step: "test", JobRunID: "a-1", Detail: "cancelled"},
			{At: testTime, Kind: workflow.HistoryStepStopped, Step: "test"},
		},
	}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodGet, "/api/v1/runs/r-1/events", "", operatorHeaders())
	if status != http.StatusOK {
		t.Fatalf("read history: status %d, want 200", status)
	}
	entries, _ := body["entries"].([]any)
	if len(entries) != 3 {
		t.Fatalf("history entry count: got %d, want 3", len(entries))
	}
	stopped, _ := entries[2].(map[string]any)
	if stopped["kind"] != string(workflow.HistoryStepStopped) || stopped["step"] != "test" {
		t.Errorf("stop event: got %v, want %s for step test", stopped, workflow.HistoryStepStopped)
	}
	// Attempt IDs disambiguate ended events for different jobs with the same state.
	ended, _ := entries[1].(map[string]any)
	if ended["attempt"] != "a-1" {
		t.Errorf("ended attempt: got %v, want a-1", ended["attempt"])
	}
	if ended["detail"] != "cancelled" {
		t.Errorf("attempt outcome: got %v, want cancelled", ended["detail"])
	}
}

func TestRunEvents_RepeatedStepEntries(t *testing.T) {
	// Entry IDs distinguish repeated step-entered events naming the same step.
	f := &testProject{
		authenticated: true,
		roles:         []access.Role{access.RoleViewer},
		runs:          map[string]workflow.Run{"r-1": {ID: "r-1", Status: workflow.RunStatus{CreationTime: testTime}}},
		history: []workflow.HistoryEntry{
			{At: testTime, Kind: workflow.HistoryRunCreated, Step: "test"},
			{At: testTime, Kind: workflow.HistoryStepEntered, Step: "test", StepEntry: 1},
			{At: testTime, Kind: workflow.HistoryStepEntered, Step: "test", StepEntry: 2},
		},
	}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodGet, "/api/v1/runs/r-1/events", "", operatorHeaders())
	if status != http.StatusOK {
		t.Fatalf("read history: status %d, want 200", status)
	}
	entries, _ := body["entries"].([]any)
	if len(entries) != 3 {
		t.Fatalf("history entry count: got %d, want 3", len(entries))
	}
	first, _ := entries[1].(map[string]any)
	second, _ := entries[2].(map[string]any)
	if first["stepEntry"] != float64(1) || second["stepEntry"] != float64(2) {
		t.Errorf("step entries: got %v and %v, want 1 and 2",
			first["stepEntry"], second["stepEntry"])
	}
	// Events before step entry omit the field instead of reporting entry zero.
	created, _ := entries[0].(map[string]any)
	if _, found := created["stepEntry"]; found {
		t.Errorf("run creation event has unexpected stepEntry: %v", created["stepEntry"])
	}
}

func TestRunEvents_RejectsCursorFromAnotherRun(t *testing.T) {
	// Both runs exist, isolating cursor/run matching from missing-run validation.
	// Their histories share backend storage but must not share continuation positions.
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleViewer}, runs: map[string]workflow.Run{
		"r-1": {ID: "r-1", Status: workflow.RunStatus{CreationTime: testTime}},
		"r-2": {ID: "r-2", Status: workflow.RunStatus{CreationTime: testTime}},
	}}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodGet, "/api/v1/runs/r-1/events", "", operatorHeaders())
	if status != http.StatusOK {
		t.Fatalf("read history: status %d, want 200", status)
	}
	// Empty pages still encode arrays, not null.
	if _, isArray := body["entries"].([]any); !isArray {
		t.Errorf("empty history: got %v, want an array", body["entries"])
	}
	next, _ := body["next"].(string)
	if next == "" {
		t.Fatal("history response lacks a continuation cursor")
	}
	if status, _ := requestJSON(t, server, http.MethodGet, "/api/v1/runs/r-1/events?cursor="+next, "", operatorHeaders()); status != http.StatusOK {
		t.Errorf("cursor for the same run: status %d, want 200", status)
	}
	status, body = requestJSON(t, server, http.MethodGet, "/api/v1/runs/r-2/events?cursor="+next, "", operatorHeaders())
	if status != http.StatusBadRequest {
		t.Fatalf("cursor from another run: status %d, want 400", status)
	}
	if body["errorCode"] != string(api.InvalidArgument) {
		t.Errorf("error code: got %v, want %s", body["errorCode"], api.InvalidArgument)
	}
}

func TestRunEvents_MissingRun(t *testing.T) {
	// Missing runs return 404 rather than resembling a new run with empty history.
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleViewer}, runs: map[string]workflow.Run{}}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodGet, "/api/v1/runs/r-9/events", "", operatorHeaders())
	if status != http.StatusNotFound {
		t.Fatalf("history of missing run: status %d, want 404", status)
	}
	if body["errorCode"] != string(api.NotFound) {
		t.Errorf("error code: got %v, want %s", body["errorCode"], api.NotFound)
	}
}

func TestCursor_RejectsChangedQuery(t *testing.T) {
	// Changing filters can move a cursor position and skip or repeat rows.
	f := &testProject{
		authenticated: true,
		roles:         []access.Role{access.RoleOperator},
		runs:          map[string]workflow.Run{"r-1": {ID: "r-1", Status: workflow.RunStatus{CreationTime: testTime}}},
	}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodGet, "/api/v1/runs?workflow=release", "", operatorHeaders())
	if status != http.StatusOK {
		t.Fatalf("list runs: status %d, want 200", status)
	}
	next, _ := body["next"].(string)
	if next == "" {
		t.Fatal("run listing lacks a continuation cursor")
	}
	// Matching queries accept their own continuation cursor.
	if status, _ := requestJSON(t, server, http.MethodGet, "/api/v1/runs?workflow=release&cursor="+next, "", operatorHeaders()); status != http.StatusOK {
		t.Errorf("cursor with unchanged filters: status %d, want 200", status)
	}
	// A different workflow filter must reject that cursor.
	status, body = requestJSON(t, server, http.MethodGet, "/api/v1/runs?workflow=other&cursor="+next, "", operatorHeaders())
	if status != http.StatusBadRequest {
		t.Fatalf("cursor with changed workflow filter: status %d, want 400", status)
	}
	if body["errorCode"] != string(api.InvalidArgument) {
		t.Errorf("error code: got %v, want %s", body["errorCode"], api.InvalidArgument)
	}
}

func TestCursor_QueryFieldBoundaries(t *testing.T) {
	// Joining type a / ID b/c and type a/b / ID c both produces a/b/c. Structured
	// query encoding must distinguish them to prevent cross-query continuation.
	f := &testProject{
		authenticated: true,
		roles:         []access.Role{access.RoleViewer},
		runs:          map[string]workflow.Run{"r-1": {ID: "r-1", Status: workflow.RunStatus{CreationTime: testTime}}},
	}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodGet, "/api/v1/runs?element=a&id=b%2Fc", "", operatorHeaders())
	if status != http.StatusOK {
		t.Fatalf("query for element a, ID b/c: status %d, want 200", status)
	}
	next, _ := body["next"].(string)
	if next == "" {
		t.Fatal("run listing lacks a continuation cursor")
	}
	status, body = requestJSON(t, server, http.MethodGet, "/api/v1/runs?element=a%2Fb&id=c&cursor="+next, "", operatorHeaders())
	if status != http.StatusBadRequest {
		t.Fatalf("cursor with changed element filter: status %d, want 400", status)
	}
	if body["errorCode"] != string(api.InvalidArgument) {
		t.Errorf("error code: got %v, want %s", body["errorCode"], api.InvalidArgument)
	}
}

func TestCursor_MalformedEncoding(t *testing.T) {
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleOperator}}
	server, _ := newTestServer(t, f)
	status, _ := requestJSON(t, server, http.MethodGet, "/api/v1/runs?cursor=not-a-cursor", "", operatorHeaders())
	if status != http.StatusBadRequest {
		t.Fatalf("invalid cursor encoding: status %d, want 400", status)
	}
}

func TestResumeRun_ConcurrentChangeReturnsConflict(t *testing.T) {
	f := &testProject{
		authenticated: true,
		roles:         []access.Role{access.RoleOperator},
		resumeFails:   workflow.ErrRunMoved,
	}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodPost, "/api/v1/runs/run:resume", "", operatorHeaders())
	if status != http.StatusConflict || body["errorCode"] != string(api.Conflict) {
		t.Fatalf("concurrent resume: status %d, body %v; want 409 CONFLICT", status, body)
	}
}

func TestPauseRun_OperatorOnly(t *testing.T) {
	for _, test := range []struct {
		role   access.Role
		fail   error
		status int
	}{
		{access.RoleOperator, nil, http.StatusOK},
		{access.RoleOperator, workflow.ErrRunMoved, http.StatusConflict},
		{access.RoleViewer, nil, http.StatusForbidden},
	} {
		f := &testProject{authenticated: true, roles: []access.Role{test.role}, pauseFails: test.fail}
		server, _ := newTestServer(t, f)
		status, body := requestJSON(t, server, http.MethodPost, "/api/v1/runs/run:pause", "", operatorHeaders())
		if status != test.status {
			t.Fatalf("pause as %s: %d, %v; want %d", test.role, status, body, test.status)
		}
	}
}

func TestWorker_RejectsAnotherExecution(t *testing.T) {
	// Changing the path cannot authorize a worker to write another execution's log.
	f := &testProject{manifest: protocol.Job{Attempt: 1, Commands: []string{"make"}}}
	server, signer := newTestServer(t, f)
	token, _ := signer.Issue(access.Job{Execution: "e-1"}, testTime)
	status, body := requestJSON(t, server, http.MethodPost, "/api/v1/jobRuns/e-2/records",
		`{"attempt":1,"number":1,"records":[{"type":"job","attempt":1,"started":"2026-03-04T10:00:00Z","commands":["make"]}]}`,
		map[string]string{"Authorization": "Bearer " + token})
	if status != http.StatusForbidden {
		t.Fatalf("token for another execution: status %d, want 403", status)
	}
	if body["errorCode"] != string(api.Forbidden) {
		t.Errorf("error code: got %v, want %s", body["errorCode"], api.Forbidden)
	}
	if len(f.logged) != 0 {
		t.Error("rejected batch reached the log store")
	}
}

func TestWorker_ExpiredToken(t *testing.T) {
	f := &testProject{manifest: protocol.Job{Attempt: 1, Commands: []string{"make"}}}
	server, signer := newTestServer(t, f)
	token, _ := signer.Issue(access.Job{Execution: "e-1"}, testTime.Add(-time.Hour))
	status, _ := requestJSON(t, server, http.MethodGet, "/api/v1/jobRuns/e-1/manifest", "",
		map[string]string{"Authorization": "Bearer " + token})
	if status != http.StatusForbidden {
		t.Fatalf("expired token: status %d, want 403", status)
	}
}

// recordBatch wraps record JSON in a valid numbered batch.
func recordBatch(records string) string {
	return `{"attempt":1,"number":2,"records":[` + records + `]}`
}

func TestRecords_PreservesValidBatch(t *testing.T) {
	// Validation must preserve valid batch content.
	f := &testProject{manifest: protocol.Job{Attempt: 1, Commands: []string{"make"}}}
	server, signer := newTestServer(t, f)
	token, _ := signer.Issue(access.Job{Execution: "e-1"}, testTime)
	status, _ := requestJSON(t, server, http.MethodPost, "/api/v1/jobRuns/e-1/records",
		recordBatch(`{"type":"output","stream":"stdout","text":"hello"}`),
		map[string]string{"Authorization": "Bearer " + token})
	if status != http.StatusOK {
		t.Fatalf("valid record batch: status %d, want 200", status)
	}
	if len(f.logged) != 1 || len(f.logged[0].Records) != 1 {
		t.Fatalf("stored batches: got %v, want one batch with one record", f.logged)
	}
	if f.logged[0].Records[0].Text != "hello" {
		t.Errorf("stored record text: got %q, want hello", f.logged[0].Records[0].Text)
	}
}

func TestOutcome_RequiresStatusOrFault(t *testing.T) {
	// Exactly one outcome variant must identify how execution ended.
	for _, test := range []struct {
		name string
		body string
	}{
		{"both status and failure", `{"status":0,"failed":"artifact upload failed"}`},
		{"neither status nor failure", `{}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := &testProject{manifest: protocol.Job{Attempt: 1}}
			server, signer := newTestServer(t, f)
			token, _ := signer.Issue(access.Job{Execution: "e-1"}, testTime)
			status, body := requestJSON(t, server, http.MethodPost, "/api/v1/jobRuns/e-1/outcome", test.body,
				map[string]string{"Authorization": "Bearer " + token})
			if status != http.StatusBadRequest {
				t.Fatalf("invalid outcome: status %d, want 400", status)
			}
			if message, _ := body["message"].(string); !strings.Contains(message, "outcome") {
				t.Errorf("error %q does not identify the invalid outcome", message)
			}
			if len(f.ended) != 0 {
				t.Error("rejected outcome reached the job service")
			}
		})
	}
}

func TestOutcome_ZeroStatus(t *testing.T) {
	// Zero means success and must remain distinct from a missing status.
	f := &testProject{manifest: protocol.Job{Attempt: 1}}
	server, signer := newTestServer(t, f)
	token, _ := signer.Issue(access.Job{Execution: "e-1"}, testTime)
	status, _ := requestJSON(t, server, http.MethodPost, "/api/v1/jobRuns/e-1/outcome",
		`{"status":0}`,
		map[string]string{"Authorization": "Bearer " + token})
	if status != http.StatusOK {
		t.Fatalf("zero exit status: HTTP status %d, want 200", status)
	}
	if len(f.ended) != 1 {
		t.Fatalf("recorded outcomes: got %v, want one", f.ended)
	}
	if f.ended[0].Status == nil || *f.ended[0].Status != 0 {
		t.Errorf("recorded status: got %v, want a pointer to zero", f.ended[0].Status)
	}
}

func TestOutcome_RejectsAnotherExecution(t *testing.T) {
	// A worker can report an outcome only for the execution in its token.
	f := &testProject{manifest: protocol.Job{Attempt: 1}}
	server, signer := newTestServer(t, f)
	token, _ := signer.Issue(access.Job{Execution: "e-2"}, testTime)
	status, _ := requestJSON(t, server, http.MethodPost, "/api/v1/jobRuns/e-1/outcome", `{"status":0}`,
		map[string]string{"Authorization": "Bearer " + token})
	if status != http.StatusForbidden {
		t.Fatalf("token for another execution: status %d, want 403", status)
	}
	if len(f.ended) != 0 {
		t.Error("rejected outcome reached the job service")
	}
}

func TestContract_IncludesRegisteredRoutes(t *testing.T) {
	// Generate from registrations instead of maintaining a separate contract file.
	f := &testProject{}
	server, _ := newTestServer(t, f)
	written, err := server.OpenAPI()
	if err != nil {
		t.Fatalf("generate OpenAPI: %v", err)
	}
	for _, route := range []string{
		"/api/v1/definitions/drafts",
		"/api/v1/definitions/drafts/{id}",
		"/api/v1/definitions/drafts/{id}:validate",
		"/api/v1/definitions/drafts/{id}:publish",
		"/api/v1/runs",
		"/api/v1/runs/{run}/jobs",
		"/api/v1/runs/{run}/steps/{step}:stop",
		"/api/v1/runs/{run}/jobs/{job}/logs",
		"/api/v1/workflows/{workflow}:pause",
		"/api/v1/project:standby",
		"/api/v1/project:resume",
		"/api/v1/health",
		"/api/v1/workers/{arch}",
		"/api/v1/jobRuns/{jobRun}/manifest",
		"/api/v1/jobRuns/{jobRun}/records",
		"/api/v1/jobRuns/{jobRun}/output/action",
		"/api/v1/jobRuns/{jobRun}/outcome",
	} {
		if !strings.Contains(string(written), route) {
			t.Errorf("OpenAPI lacks route %s", route)
		}
	}
	// Error schemas must match the common runtime response format.
	if !strings.Contains(string(written), "errorCode") {
		t.Error("OpenAPI lacks the errorCode response field")
	}
}

func TestOpenAPIRoutesAreNotServed(t *testing.T) {
	server, _ := newTestServer(t, &testProject{authenticated: true, roles: []access.Role{access.RoleViewer}})
	for _, path := range []string{
		"/api/v1/openapi.json", "/api/v1/openapi.yaml", "/api/v1/schemas/RunList.json",
		"/openapi.json", "/openapi.yaml", "/schemas/RunList.json", "/docs",
	} {
		for _, headers := range []map[string]string{nil, operatorHeaders()} {
			if answer := getResponse(server, path, headers); answer.Code != http.StatusNotFound {
				t.Errorf("GET %s: status %d, want 404", path, answer.Code)
			}
		}
	}
}

// contractJSON reads route metadata directly, without making an HTTP request.
func contractJSON(t *testing.T, server *api.Server) []byte {
	t.Helper()
	encoded, err := server.OpenAPI()
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

// getResponse captures GET responses, including non-JSON bodies.
func getResponse(s *api.Server, target string, headers map[string]string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, target, nil)
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	answer := httptest.NewRecorder()
	s.ServeHTTP(answer, request)
	return answer
}

func TestMount_RecoversExternalHandlerPanic(t *testing.T) {
	// External hook handlers use router recovery outside API authentication guards.
	f := &testProject{}
	server, _ := newTestServer(t, f)
	server.Mount("/hooks", http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("invalid hook payload")
	}))
	request := httptest.NewRequest(http.MethodPost, "/hooks/example", nil)
	answer := httptest.NewRecorder()
	server.ServeHTTP(answer, request)
	if answer.Code != http.StatusInternalServerError {
		t.Fatalf("hook handler panic: status %d, want 500", answer.Code)
	}
}

func TestRuns_ConvertsStartRequest(t *testing.T) {
	// Public request fields must reach the corresponding engine fields.
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleUser}}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodPost, "/api/v1/runs",
		`{"workflow":"release","element":{"type":"repo","id":"one"},"priority":3,"event":{"name":"pushed","content":"{}"}}`,
		operatorHeaders())
	if status != http.StatusCreated {
		t.Fatalf("create run: status %d, want 201", status)
	}
	if f.created.WorkflowID != "release" || f.created.Priority == nil || *f.created.Priority != 3 {
		t.Errorf("run request: got %+v, want workflow release and priority 3", f.created)
	}
	if f.created.Element != (workflow.Element{Type: "repo", ID: "one"}) {
		t.Errorf("run element: got %+v, want repo/one", f.created.Element)
	}
	if len(f.created.Events) != 1 || f.created.Events[0].Name != "pushed" {
		t.Errorf("run events: got %+v, want one pushed event", f.created.Events)
	}
	if body["id"] != "r-1" {
		t.Errorf("created run ID: got %v, want r-1", body["id"])
	}
	if body["priority"] != float64(3) {
		t.Errorf("response priority = %v, want integer 3", body["priority"])
	}
}

func TestRuns_OptionalPriority(t *testing.T) {
	for _, test := range []struct {
		name     string
		body     string
		explicit bool
	}{
		{name: "omitted", body: `{"workflow":"release","element":{"type":"repo","id":"one"}}`},
		{name: "zero", body: `{"workflow":"release","element":{"type":"repo","id":"one"},"priority":0}`, explicit: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := &testProject{authenticated: true, roles: []access.Role{access.RoleUser}}
			server, _ := newTestServer(t, f)
			status, _ := requestJSON(t, server, http.MethodPost, "/api/v1/runs", test.body, operatorHeaders())
			if status != http.StatusCreated {
				t.Fatalf("create run: status %d, want 201", status)
			}
			if (f.created.Priority != nil) != test.explicit {
				t.Fatalf("priority = %v, want explicit: %v", f.created.Priority, test.explicit)
			}
			if f.created.Priority != nil && *f.created.Priority != 0 {
				t.Errorf("priority = %d, want zero", *f.created.Priority)
			}
		})
	}
}

func TestWorker_SubmitsAction(t *testing.T) {
	f := &testProject{manifest: protocol.Job{Attempt: 1}}
	server, signer := newTestServer(t, f)
	token, _ := signer.Issue(access.Job{Execution: "e-1"}, testTime)
	status, _ := requestJSON(t, server, http.MethodPost, "/api/v1/jobRuns/e-1/output/action",
		`{"action":"needs-review","id":"two","body":"review details"}`,
		map[string]string{"Authorization": "Bearer " + token})
	if status != http.StatusOK {
		t.Fatalf("submit action: status %d, want 200", status)
	}
	if len(f.acted) != 1 || f.acted[0] != "needs-review" {
		t.Errorf("recorded actions: got %v, want [needs-review]", f.acted)
	}
}

func TestTriggerCalls_ReturnsPage(t *testing.T) {
	// Return the port's page without embedding the full call history.
	f := &testProject{
		authenticated: true,
		roles:         []access.Role{access.RoleViewer},
		triggerCalls: []api.TriggerCall{{ID: "h-1", At: testTime, Endpoint: "/api/v1/hooks/gitlab", Path: "/api/v1/hooks/gitlab/push", Triggered: []api.TriggerOutcome{
			{Workflow: "release", Matched: true, Run: "r-1", Fault: "input write failed"},
			{Workflow: "build", Matched: false},
		}}},
	}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodGet, "/api/v1/triggers/calls", "", operatorHeaders())
	if status != http.StatusOK {
		t.Fatalf("list trigger calls: status %d, want 200", status)
	}
	hooks, _ := body["calls"].([]any)
	if len(hooks) != 1 {
		t.Fatalf("call count: got %d, want 1", len(hooks))
	}
	hook, _ := hooks[0].(map[string]any)
	if hook["path"] != "/api/v1/hooks/gitlab/push" || hook["endpoint"] != "/api/v1/hooks/gitlab" {
		t.Errorf("call %v lacks the expected request and endpoint paths", hook)
	}
	results, _ := hook["triggered"].([]any)
	if len(results) != 2 {
		t.Fatalf("trigger results = %v, want two results", results)
	}
	first, _ := results[0].(map[string]any)
	if first["workflow"] != "release" || first["matched"] != true || first["run"] != "r-1" || first["fault"] != "input write failed" {
		t.Errorf("first trigger result lost run or fault: %v", first)
	}
	second, _ := results[1].(map[string]any)
	if second["workflow"] != "build" || second["matched"] != false {
		t.Errorf("nonmatching trigger result = %v", second)
	}
}

func TestLog_ReturnsContinuation(t *testing.T) {
	// Live polling resumes at the returned record offset.
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleViewer},
		runs: map[string]workflow.Run{"r-1": {ID: "r-1"}}, attempts: []api.JobRun{{ID: "j-1", RunID: "r-1"}}}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodGet,
		"/api/v1/runs/r-1/jobs/j-1/logs?after=2", "", operatorHeaders())
	if status != http.StatusOK {
		t.Fatalf("read job log: status %d, want 200", status)
	}
	if body["next"] != float64(3) {
		t.Errorf("next record offset: got %v, want 3", body["next"])
	}
	if body["archived"] != false {
		t.Errorf("unarchived log: archived=%v, want false", body["archived"])
	}
}

func TestProject_StandbyReturnsStatus(t *testing.T) {
	// Return resulting status without requiring a second client request.
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleOperator}}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodPost, "/api/v1/project:standby", `{"force":true}`, operatorHeaders())
	if status != http.StatusOK {
		t.Fatalf("standby: status %d, want 200", status)
	}
	if body["paused"] != true || body["capacity"] != float64(4) {
		t.Errorf("project status: got %v, want paused=true and capacity=4", body)
	}
}

func TestProject_StandbyWithoutBody(t *testing.T) {
	// Standby accepts an omitted body and uses default options.
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleOperator}}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodPost, "/api/v1/project:standby", "", operatorHeaders())
	if status != http.StatusOK {
		t.Fatalf("standby without body: status %d, want 200", status)
	}
	if body["paused"] != true {
		t.Errorf("project status: got %v, want paused=true", body)
	}
}

func TestSteps_StopWithoutGrace(t *testing.T) {
	// An omitted body preserves nil grace for the project default.
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleOperator}}
	server, _ := newTestServer(t, f)
	status, _ := requestJSON(t, server, http.MethodPost, "/api/v1/runs/r-1/steps/build:stop", "", operatorHeaders())
	if status != http.StatusOK {
		t.Fatalf("stop step without body: status %d, want 200", status)
	}
	if !f.stopped || f.grace != nil {
		t.Errorf("stop request: called=%t, grace=%v, want called=true and nil grace", f.stopped, f.grace)
	}
}

func TestSteps_ZeroGrace(t *testing.T) {
	// Preserve an explicit zero; the runtime applies its minimum grace period.
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleOperator}}
	server, _ := newTestServer(t, f)
	status, _ := requestJSON(t, server, http.MethodPost, "/api/v1/runs/r-1/steps/build:stop", `{"grace":"0s"}`, operatorHeaders())
	if status != http.StatusOK {
		t.Fatalf("stop step with zero grace: status %d, want 200", status)
	}
	if f.grace == nil {
		t.Fatal("grace is nil, want an explicit zero duration")
	}
	if *f.grace != 0 {
		t.Errorf("grace: got %s, want 0s", *f.grace)
	}
}

func TestRoutes_MethodNotAllowed(t *testing.T) {
	// Replace chi's plain-text response with a structured API failure.
	f := &testProject{}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodDelete, "/api/v1/health", "", nil)
	if status != http.StatusMethodNotAllowed {
		t.Fatalf("unsupported method: status %d, want 405", status)
	}
	// Method errors have a distinct category and must appear in the contract
	// so generated clients can handle the response.
	if body["errorCode"] != string(api.MethodNotAllowed) {
		t.Errorf("error code: got %v, want %s", body["errorCode"], api.MethodNotAllowed)
	}
	written, err := server.OpenAPI()
	if err != nil {
		t.Fatalf("generate OpenAPI: %v", err)
	}
	if !strings.Contains(string(written), "\"405\"") {
		t.Error("OpenAPI lacks the 405 response")
	}
}

func TestRoutes_UnknownQueryParameter(t *testing.T) {
	// Silently ignored filters would return broader results than requested.
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleViewer}}
	server, _ := newTestServer(t, f)
	status, _ := requestJSON(t, server, http.MethodGet, "/api/v1/runs?since=yesterday", "", operatorHeaders())
	if status < 400 || status >= 500 {
		t.Fatalf("unknown query parameter: status %d, want 4xx", status)
	}
}

func TestRoutes_OversizedPage(t *testing.T) {
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleViewer}}
	server, _ := newTestServer(t, f)
	status, _ := requestJSON(t, server, http.MethodGet, "/api/v1/runs?limit=5000", "", operatorHeaders())
	if status < 400 || status >= 500 {
		t.Fatalf("page limit 5000: status %d, want 4xx", status)
	}
}

func TestAction_RejectsOversizedBody(t *testing.T) {
	// Enforce the action-specific body limit before invoking the Jobs port.
	f := &testProject{manifest: protocol.Job{Attempt: 1}}
	server, signer := newTestServer(t, f)
	token, _ := signer.Issue(access.Job{Execution: "e-1"}, testTime)
	body := `{"action":"deploy","body":"` + strings.Repeat("x", 128<<10) + `"}`

	status, _ := requestJSON(t, server, http.MethodPost, "/api/v1/jobRuns/e-1/output/action", body,
		map[string]string{"Authorization": "Bearer " + token})

	if status < 400 {
		t.Fatalf("action body of %d bytes: status %d, want an error", len(body), status)
	}
	if len(f.acted) != 0 {
		t.Errorf("recorded actions: got %d, want none for an oversized body", len(f.acted))
	}
}

func TestWorkerBinary_PublicDownload(t *testing.T) {
	// Container bootstrap downloads public binaries without credentials.
	f := &testProject{workers: map[string][]byte{"amd64": []byte("the worker built for amd64")}}
	server, _ := newTestServer(t, f)
	answer := getResponse(server, "/api/v1/workers/amd64", nil)
	if answer.Code != http.StatusOK {
		t.Fatalf("unauthenticated worker download: status %d, want 200", answer.Code)
	}
	if answer.Body.String() != "the worker built for amd64" {
		t.Errorf("worker binary: got %q, want the amd64 fixture", answer.Body.String())
	}
	if contentType := answer.Header().Get("Content-Type"); contentType != "application/octet-stream" {
		t.Errorf("want binary content type, got %q", contentType)
	}
}

func TestWorkerBinary_UnsupportedArchitecture(t *testing.T) {
	// List supported architectures in the diagnostic to make bootstrap failures actionable.
	f := &testProject{workers: map[string][]byte{"amd64": []byte("the worker built for amd64")}}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodGet, "/api/v1/workers/riscv64", "", nil)
	if status != http.StatusBadRequest {
		t.Fatalf("unsupported architecture: status %d, want 400", status)
	}
	if message, _ := body["message"].(string); !strings.Contains(message, "amd64") {
		t.Errorf("supported architectures missing from diagnostic %q", message)
	}
}

func TestWorkerBinary_InvalidArchitectureSyntax(t *testing.T) {
	// Reject path-like and malformed names before the binary lookup port.
	f := &testProject{workers: map[string][]byte{"amd64": []byte("the worker built for amd64")}}
	server, _ := newTestServer(t, f)
	for _, path := range []string{"/api/v1/workers/..%2f..%2fetc%2fpasswd", "/api/v1/workers/AMD64", "/api/v1/workers/one.two"} {
		if answer := getResponse(server, path, nil); answer.Code == http.StatusOK {
			t.Errorf("GET %s: status %d, want invalid architecture rejected", path, answer.Code)
		}
	}
	if f.arch != "" {
		t.Errorf("invalid architecture %q reached the worker lookup", f.arch)
	}
}

func TestWorkerBinary_DeclaredErrorResponses(t *testing.T) {
	// Public downloads can be throttled without requiring operator permissions.
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleViewer}}
	server, _ := newTestServer(t, f)
	encoded := contractJSON(t, server)
	var contract struct {
		Paths map[string]struct {
			Get struct {
				Responses map[string]json.RawMessage `json:"responses"`
			} `json:"get"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(encoded, &contract); err != nil {
		t.Fatalf("decode OpenAPI: %v", err)
	}
	responses := contract.Paths["/api/v1/workers/{arch}"].Get.Responses
	if len(responses) == 0 {
		t.Fatal("OpenAPI lacks worker download responses")
	}
	for _, code := range []string{"403", "409"} {
		if _, found := responses[code]; found {
			t.Errorf("worker route declares unsupported response %s", code)
		}
	}
}

func TestLog_ReportsRetentionAndClosureBeforeArchival(t *testing.T) {
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleViewer},
		runs: map[string]workflow.Run{"r-1": {ID: "r-1"}}, attempts: []api.JobRun{{ID: "attempt-1", RunID: "r-1"}},
		logPage: &api.LogPage{First: 20, Next: 21, Closed: true, Records: []protocol.Record{{Type: protocol.OutputRecord, Text: "last retained"}}}}
	server, _ := newTestServer(t, f)
	status, body := requestJSON(t, server, http.MethodGet, "/api/v1/runs/r-1/jobs/attempt-1/logs?after=3", "", operatorHeaders())
	if status != http.StatusOK {
		t.Fatalf("read retained log: %d %v", status, body)
	}
	if body["first"] != float64(20) || body["next"] != float64(21) || body["closed"] != true || body["archived"] != false {
		t.Fatalf("retention metadata = %v", body)
	}
	if f.logID != "attempt-1" || f.logQuery.After != 3 {
		t.Fatalf("log request = %q %+v", f.logID, f.logQuery)
	}
	records, ok := body["records"].([]any)
	if !ok || len(records) != 1 {
		t.Fatalf("retained records = %v", body["records"])
	}
}

func (f *testProject) RenewToken(context.Context, string, string) (protocol.JobToken, error) {
	return protocol.JobToken{}, api.Refuse(api.Forbidden, "renewal refused")
}

func (f *testProject) Context(context.Context, string) (corpus.JobContext, error) {
	return f.manifest.Context, nil
}

func (f *testProject) Brief(context.Context, string, bool) (string, error) {
	return f.manifest.Brief, nil
}

func (f *testProject) ReadSecret(context.Context, string, string) (string, error) {
	return "test-secret", nil
}

func (f *testProject) ReadParameter(context.Context, string, string) (string, error) {
	return "test-parameter", nil
}

func (f *testProject) ReadVariable(context.Context, string, string) (string, error) {
	return "test-variable", nil
}

func (f *testProject) ListParameters(_ context.Context, query access.CredentialQuery) ([]access.ParameterMetadata, error) {
	items := []access.ParameterMetadata{}
	for _, stored := range f.parameters {
		if stored.Name > query.After && strings.Contains(stored.Name, query.Filter) && len(items) < query.Limit {
			items = append(items, access.ParameterMetadata{Name: stored.Name, UpdatedAt: stored.UpdatedAt})
		}
	}
	return items, nil
}

func (f *testProject) GetParameter(_ context.Context, name string) (access.Parameter, error) {
	for _, stored := range f.parameters {
		if stored.Name == name {
			return stored, nil
		}
	}
	return access.Parameter{}, access.ErrNoParameter
}

func (f *testProject) PutParameter(_ context.Context, name, value, actor string, allowMissing bool) error {
	for i, stored := range f.parameters {
		if stored.Name == name {
			f.parameters[i] = access.Parameter{Name: name, Value: value, UpdatedAt: testTime}
			f.parameterActor = actor
			return nil
		}
	}
	if !allowMissing {
		return access.ErrNoParameter
	}
	f.parameters = append(f.parameters, access.Parameter{Name: name, Value: value, UpdatedAt: testTime})
	f.parameterActor = actor
	return nil
}

func (f *testProject) DeleteParameter(_ context.Context, name, _ string) error {
	for i, stored := range f.parameters {
		if stored.Name == name {
			f.parameters = append(f.parameters[:i], f.parameters[i+1:]...)
			return nil
		}
	}
	return access.ErrNoParameter
}

func TestWorkerSecretTokenScope(t *testing.T) {
	server, signer := newTestServer(t, &testProject{})
	token, err := signer.Issue(access.Job{Execution: "e-1"}, testTime.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"Authorization": "Bearer " + token}
	for _, tc := range []struct {
		id     string
		status int
	}{{"e-1", http.StatusOK}, {"other", http.StatusForbidden}} {
		status, _ := requestJSON(t, server, http.MethodGet, "/api/v1/jobRuns/"+tc.id+"/secret?name=token", "", headers)
		if status != tc.status {
			t.Fatalf("%s: status %d, want %d", tc.id, status, tc.status)
		}
	}
}
