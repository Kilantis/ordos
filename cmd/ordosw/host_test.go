package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/worker"
)

// project is a recording HTTP transport for testing worker requests and responses.
type project struct {
	mu       sync.Mutex
	requests []call
	// A nil answer returns an empty successful JSON response.
	answer func(request call) *http.Response
}

// call captures a request and its body for inspection after the request closes.
type call struct {
	method string
	path   string
	query  string
	token  string
	// contentType and body preserve the transmitted representation.
	contentType string
	body        string
	// ifMatch and ifNoneMatch are the version the request requires.
	ifMatch     string
	ifNoneMatch string
}

func (f *project) RoundTrip(request *http.Request) (*http.Response, error) {
	body := ""
	if request.Body != nil {
		read, err := io.ReadAll(request.Body)
		if err != nil {
			return nil, err
		}
		body = string(read)
	}
	recorded := call{
		method:      request.Method,
		path:        request.URL.Path,
		query:       request.URL.RawQuery,
		token:       request.Header.Get("Authorization"),
		contentType: request.Header.Get("Content-Type"),
		body:        body,
		ifMatch:     request.Header.Get("If-Match"),
		ifNoneMatch: request.Header.Get("If-None-Match"),
	}
	f.mu.Lock()
	f.requests = append(f.requests, recorded)
	answer := f.answer
	f.mu.Unlock()
	if answer == nil {
		return jsonResponse(http.StatusOK, "{}"), nil
	}
	return answer(recorded), nil
}

// calls returns a snapshot of recorded requests in arrival order.
func (f *project) calls() []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]call(nil), f.requests...)
}

// jsonResponse builds a response with a JSON content type and the supplied body.
func jsonResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode:    status,
		Header:        http.Header{"Content-Type": {"application/json"}},
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)),
	}
}

// metaResponse fakes an objects/input HEAD response: headers only, no body,
// matching internal/api/objects.go's objectMetaOutput (ETag/Content-Length/
// X-Object-Size/X-Object-Kind/X-Object-Mode/Cache-Control).
func metaResponse(status int, etag, kind string, size int64, mode uint32) *http.Response {
	header := http.Header{
		"Content-Length": {strconv.FormatInt(size, 10)},
		"X-Object-Size":  {strconv.FormatInt(size, 10)},
		"X-Object-Kind":  {kind},
		"X-Object-Mode":  {strconv.FormatUint(uint64(mode), 10)},
		"Cache-Control":  {"no-store"},
	}
	if etag != "" {
		header.Set("ETag", strconv.Quote(etag))
	}
	return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(""))}
}

// contentResponse fakes an objects/input GET response: the same headers as
// metaResponse plus a body, matching binaryContentResponses' shape.
func contentResponse(status int, etag, kind, body string, mode uint32) *http.Response {
	response := metaResponse(status, etag, kind, int64(len(body)), mode)
	response.Header.Set("Content-Type", "application/octet-stream")
	response.Body = io.NopCloser(strings.NewReader(body))
	return response
}

// serving returns a worker client and its recording transport.
func serving(t *testing.T, answer func(request call) *http.Response) (*host, *project) {
	t.Helper()
	server := &project{answer: answer}
	to, err := newHost(environment{server: "https://ordos.example", token: "the-token", execution: "e-1"})
	if err != nil {
		t.Fatal(err)
	}
	to.client = &http.Client{Transport: server}
	return to, server
}

// newTestFlags suppresses expected parser diagnostics.
func newTestFlags() *flag.FlagSet {
	set := flag.NewFlagSet("ordosw output action", flag.ContinueOnError)
	set.SetOutput(io.Discard)
	return set
}

// manifestOf encodes a job as a manifest response.
func manifestOf(t *testing.T, job protocol.Job) string {
	t.Helper()
	written, err := json.Marshal(job)
	if err != nil {
		t.Fatalf("encode manifest for job %s: %v", job.Name, err)
	}
	return string(written)
}

func TestReadEnvironment_MissingVariable(t *testing.T) {
	// Missing connection settings must fail before entering the retry loop.
	for _, tc := range []struct {
		left   string
		values map[string]string
	}{
		{serverVariable, map[string]string{tokenVariable: "t", executionVariable: "e-1"}},
		{tokenVariable, map[string]string{serverVariable: "https://ordos.example", executionVariable: "e-1"}},
		{executionVariable, map[string]string{serverVariable: "https://ordos.example", tokenVariable: "t"}},
	} {
		t.Run(tc.left, func(t *testing.T) {
			_, err := readEnvironment(func(name string) string { return tc.values[name] })
			if err == nil {
				t.Fatalf("accepted missing environment variable %s", tc.left)
			}
			if !strings.Contains(err.Error(), tc.left) {
				t.Errorf("error omits missing variable %s: %q", tc.left, err)
			}
		})
	}
}

func TestReadEnvironment_MissingScheme(t *testing.T) {
	// Invalid addresses must fail before retrying requests that cannot be made.
	values := map[string]string{serverVariable: "ordos.example:8080", tokenVariable: "t", executionVariable: "e-1"}
	_, err := readEnvironment(func(name string) string { return values[name] })
	if err == nil || !strings.Contains(err.Error(), serverVariable) {
		t.Fatalf("invalid server URL: want error naming ORDOS_SERVER, got %v", err)
	}
}

func TestReadEnvironment_InvalidBaseURL(t *testing.T) {
	for _, server := range []string{"https://", "https://ordos.example?query=value", "https://ordos.example#fragment", "https://[invalid"} {
		values := map[string]string{serverVariable: server, tokenVariable: "t", executionVariable: "e-1"}
		if _, err := readEnvironment(func(name string) string { return values[name] }); err == nil {
			t.Errorf("accepted invalid base URL %q", server)
		}
	}
}

func TestHost_ExecutionAndToken(t *testing.T) {
	// Authorization requires both the execution path and its bearer token.
	to, server := serving(t, func(call) *http.Response {
		return jsonResponse(http.StatusOK, manifestOf(t, protocol.Job{Name: "build", Attempt: 1}))
	})
	if _, err := to.Manifest(context.Background()); err != nil {
		t.Fatalf("fetch manifest: %v", err)
	}
	request := server.calls()[0]
	if request.method != http.MethodGet || request.path != "/api/v1/jobRuns/e-1/manifest" {
		t.Errorf("request = %s %s, want GET /api/v1/jobRuns/e-1/manifest", request.method, request.path)
	}
	if request.token != "Bearer the-token" {
		t.Errorf("authorization = %q, want Bearer the-token", request.token)
	}
}

func TestHost_APIErrorMessage(t *testing.T) {
	// Preserve the actionable server message for job stderr and stored logs.
	to, _ := serving(t, func(call) *http.Response {
		return jsonResponse(http.StatusForbidden,
			`{"errorCode":"forbidden","message":"denied resource scope: element/nope"}`)
	})
	_, err := to.Manifest(context.Background())
	if err == nil {
		t.Fatal("rejected request returned success")
	}
	if !strings.Contains(err.Error(), "denied resource scope") {
		t.Errorf("error omits server diagnostic: %q", err)
	}
}

func TestHost_ProxyErrorBody(t *testing.T) {
	// A non-API response must retain raw diagnostics instead of an empty JSON message.
	to, _ := serving(t, func(call) *http.Response {
		answer := jsonResponse(http.StatusBadGateway, "<html>no backend</html>")
		answer.Header.Set("Content-Type", "text/html")
		return answer
	})
	err := to.Log(context.Background(), protocol.Batch{Attempt: 1, Number: 1})
	if err == nil || !strings.Contains(err.Error(), "no backend") {
		t.Fatalf("error omits proxy response body: %v", err)
	}
}

func TestHost_RefusalMasksCredentialAcrossDiagnosticLimit(t *testing.T) {
	const secret = "credential-that-crosses-the-diagnostic-limit"
	for _, renewal := range []bool{false, true} {
		client, _ := serving(t, func(call) *http.Response {
			return jsonResponse(http.StatusForbidden, strings.Repeat("x", maxRefusalBytes-12)+secret+strings.Repeat("y", maxRefusalBytes))
		})
		if renewal {
			client.refreshToken = secret
		} else {
			client.token = secret
		}
		_, err := client.Manifest(t.Context())
		if err == nil || !errors.Is(err, worker.ErrPermanentRejection) {
			t.Fatalf("renewal=%t: expected permanent refusal, got %v", renewal, err)
		}
		if strings.Contains(err.Error(), secret[:12]) || !strings.Contains(err.Error(), "[redacted]") {
			t.Fatalf("renewal=%t: refusal exposes a credential prefix or lacks masking", renewal)
		}
		if len(err.Error()) > maxRefusalBytes+200 {
			t.Fatalf("renewal=%t: unbounded refusal (%d bytes)", renewal, len(err.Error()))
		}
	}
}

func TestRunJob_InvalidManifest(t *testing.T) {
	// Validation happens before outcome reporting and must produce a worker failure.
	to, _ := serving(t, func(call) *http.Response {
		return jsonResponse(http.StatusOK, manifestOf(t, protocol.Job{Name: "build", Attempt: 1}))
	})
	errs := &bytes.Buffer{}
	if status := runJob(context.Background(), to, errs); status != failureExitCode {
		t.Fatalf("worker exit for missing retry limit = %d, want %d", status, failureExitCode)
	}
	if !strings.Contains(errs.String(), "maxRetryDelay") {
		t.Errorf("error omits invalid field: %q", errs.String())
	}
}

func TestSendAction_Payload(t *testing.T) {
	// Send the action, element ID and body; the transition chooses the emitted event.
	to, server := serving(t, nil)
	errs := &bytes.Buffer{}
	if status := sendAction(context.Background(), to, []string{"deploy", "--element", "intent", "--id", "titi", "--body-json", `{"tag":"v2"}`}, errs); status != 0 {
		t.Fatalf("send action exit = %d, want 0: %s", status, errs)
	}
	request := server.calls()[0]
	if request.method != http.MethodPost || request.path != "/api/v1/jobRuns/e-1/output/action" {
		t.Errorf("request = %s %s, want POST /api/v1/jobRuns/e-1/output/action", request.method, request.path)
	}
	var payload protocol.Action
	if err := json.Unmarshal([]byte(request.body), &payload); err != nil {
		t.Fatalf("decode action request: %v", err)
	}
	if payload.Name != "deploy" || payload.ElementType != "intent" || payload.ElementID != "titi" || payload.Body != `{"tag":"v2"}` {
		t.Errorf("action payload does not match arguments: %+v", payload)
	}
}

func TestSendAction_ConflictingBodySources(t *testing.T) {
	// Reject ambiguity between file and inline content before making a request.
	to, server := serving(t, nil)
	errs := &bytes.Buffer{}
	status := sendAction(context.Background(), to, []string{"deploy", "--body", "out.json", "--body-json", "{}"}, errs)
	if status != failureExitCode {
		t.Fatalf("exit for conflicting body sources = %d, want %d", status, failureExitCode)
	}
	if len(server.calls()) != 0 {
		t.Error("sent action despite conflicting body sources")
	}
}

func TestSendAction_MissingAction(t *testing.T) {
	// An action name is required to select a transition.
	to, _ := serving(t, nil)
	errs := &bytes.Buffer{}
	if status := sendAction(context.Background(), to, []string{"--id", "titi"}, errs); status != failureExitCode {
		t.Fatalf("exit for missing action name = %d, want %d", status, failureExitCode)
	}
	if !strings.Contains(errs.String(), "action name required") {
		t.Errorf("error omits missing action name: %q", errs.String())
	}
}

func TestReadFlags_ArgumentOrder(t *testing.T) {
	// Parse flags on either side of the positional argument, matching ordos's CLI.
	for _, args := range [][]string{
		{"deploy", "--id", "titi"},
		{"--id", "titi", "deploy"},
	} {
		set := newTestFlags()
		id := set.String("id", "", "")
		named, err := readFlags(set, args)
		if err != nil {
			t.Fatalf("parse arguments %v: %v", args, err)
		}
		if named != "deploy" || *id != "titi" {
			t.Errorf("parse %v: action = %q, id = %q; want deploy and titi", args, named, *id)
		}
	}
}

func TestReadFlags_ExtraArgument(t *testing.T) {
	// Reject extra arguments instead of silently ignoring user input.
	set := newTestFlags()
	set.String("id", "", "")
	if _, err := readFlags(set, []string{"deploy", "and-this"}); err == nil {
		t.Fatal("accepted extra positional argument")
	}
}

func TestRun_UnknownCommand(t *testing.T) {
	// Unknown subcommands must not fall back to executing the entire job again.
	values := map[string]string{serverVariable: "https://ordos.example", tokenVariable: "t", executionVariable: "e-1"}
	errs := &bytes.Buffer{}
	status := run(context.Background(), []string{"pull"}, func(name string) string { return values[name] }, errs)
	if status != failureExitCode {
		t.Fatalf("unknown command exit = %d, want %d", status, failureExitCode)
	}
	if !strings.Contains(errs.String(), "pull") {
		t.Errorf("error omits unknown command: %q", errs.String())
	}
}

func TestCallWithRetries_ServerRecovery(t *testing.T) {
	// A temporary server restart must not fail an otherwise runnable job.
	refusals := 0
	to, _ := serving(t, func(call) *http.Response {
		if refusals < 2 {
			refusals++
			return jsonResponse(http.StatusServiceUnavailable, `{"errorCode":"internal","message":"ordos is starting"}`)
		}
		return jsonResponse(http.StatusOK, manifestOf(t, protocol.Job{Name: "build", Attempt: 1, MaxRetryDelay: time.Minute}))
	})
	job, err := fetchManifest(context.Background(), to)
	if err != nil {
		t.Fatalf("manifest request failed after server recovery: %v", err)
	}
	if job.Name != "build" || refusals != 2 {
		t.Errorf("refusals = %d, job = %q; want 2 and build", refusals, job.Name)
	}
}

func TestNewHost_TransportDefaults(t *testing.T) {
	// Preserve proxy settings, HTTP/2 and default connection lifecycle timeouts.
	to, err := newHost(environment{server: "https://ordos.example", token: "the-token", execution: "e-1"})
	if err != nil {
		t.Fatal(err)
	}

	transport, ok := to.client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport type = %T, want *http.Transport", to.client.Transport)
	}
	for _, setting := range []struct {
		name string
		lost bool
	}{
		{"environment proxy support", transport.Proxy == nil},
		{"HTTP/2", !transport.ForceAttemptHTTP2},
		{"idle connection timeout", transport.IdleConnTimeout == 0},
		{"Expect-Continue timeout", transport.ExpectContinueTimeout == 0},
	} {
		if setting.lost {
			t.Errorf("worker transport lost default %s", setting.name)
		}
	}
}

func TestHost_PermanentRefusal(t *testing.T) {
	// An expired token cannot recover through retries and must not occupy a slot until timeout.
	requestCount := 0
	to, _ := serving(t, func(call) *http.Response {
		requestCount++
		return jsonResponse(http.StatusUnauthorized, `{"errorCode":"unauthenticated","message":"the token has expired"}`)
	})

	_, err := fetchManifest(context.Background(), to)

	if err == nil {
		t.Fatal("manifest request with expired token returned success")
	}
	if requestCount != 1 {
		t.Errorf("request count = %d, want 1 for permanent refusal", requestCount)
	}
	if !errors.Is(err, worker.ErrPermanentRejection) {
		t.Errorf("error %q does not match ErrPermanentRejection", err)
	}
	if !strings.Contains(err.Error(), "the token has expired") {
		t.Errorf("error omits server diagnostic: %q", err)
	}
}

func TestHost_TransientRefusal(t *testing.T) {
	// Rate limits and service unavailability remain retryable.
	for _, status := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		to, _ := serving(t, func(call) *http.Response {
			return jsonResponse(status, `{"errorCode":"unavailable","message":"come back"}`)
		})
		if err := to.ReportOutcome(context.Background(), protocol.Outcome{}); err == nil || errors.Is(err, worker.ErrPermanentRejection) {
			t.Errorf("HTTP %d returned %v, want transient error", status, err)
		}
	}
}

func TestSendAction_InvalidUTF8(t *testing.T) {
	// Reject invalid UTF-8 before JSON encoding silently replaces its bytes.
	to, server := serving(t, nil)
	errs := &bytes.Buffer{}

	status := sendAction(context.Background(), to, []string{"deploy", "--body-json", "\xff\xfe"}, errs)

	if status != failureExitCode {
		t.Fatalf("exit for invalid UTF-8 body = %d, want %d", status, failureExitCode)
	}
	if !strings.Contains(errs.String(), "action deploy: body") {
		t.Errorf("error omits invalid action body: %q", errs)
	}
	if len(server.calls()) != 0 {
		t.Errorf("made %d requests with invalid UTF-8, want none", len(server.calls()))
	}
}
