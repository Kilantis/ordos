package ordoscli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/api"
)

// answer defines one fake HTTP response.
type answer struct {
	status int
	body   string
}

// recorder captures requests and returns scripted responses without sockets.
type recorder struct {
	requests     []*http.Request
	bodies       []string
	answers      []answer
	nextResponse int
}

// RoundTrip records a request and returns the next scripted response.
func (r *recorder) RoundTrip(request *http.Request) (*http.Response, error) {
	content := ""
	if request.Body != nil {
		body, err := io.ReadAll(request.Body)
		if err != nil {
			return nil, err
		}
		content = string(body)
	}
	r.requests = append(r.requests, request)
	r.bodies = append(r.bodies, content)
	response := answer{status: http.StatusOK, body: "{}"}
	if r.nextResponse < len(r.answers) {
		response = r.answers[r.nextResponse]
	}
	r.nextResponse++
	return &http.Response{
		StatusCode: response.status,
		Status:     fmt.Sprintf("%d %s", response.status, http.StatusText(response.status)),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(response.body)),
	}, nil
}

// ok answers 200 with each body.
func ok(bodies ...string) []answer {
	answers := make([]answer, len(bodies))
	for index, body := range bodies {
		answers[index] = answer{status: http.StatusOK, body: body}
	}
	return answers
}

// callOrdos runs a command and returns captured requests, stdout and its error.
func callOrdos(t *testing.T, answers []answer, args ...string) (*recorder, string, error) {
	t.Helper()
	transport := &recorder{answers: answers}
	c := &client{server: "https://project.example", token: "a-token", web: &http.Client{Transport: transport}}
	out := &strings.Builder{}
	err := run(context.Background(), c, args, out, io.Discard)
	return transport, out.String(), err
}

func TestCall_BearerToken(t *testing.T) {
	// An absent token omits Authorization rather than sending an empty credential.
	transport, _, err := callOrdos(t, nil, "health")
	if err != nil {
		t.Fatalf("read health with bearer token: %v", err)
	}
	if got := transport.requests[0].Header.Get("Authorization"); got != "Bearer a-token" {
		t.Errorf("want Bearer a-token, got %q", got)
	}

	empty := &recorder{}
	c := &client{server: "https://project.example", web: &http.Client{Transport: empty}}
	if err := run(context.Background(), c, []string{"health"}, io.Discard, io.Discard); err != nil {
		t.Fatalf("read health without bearer token: %v", err)
	}
	if _, presented := empty.requests[0].Header["Authorization"]; presented {
		t.Errorf("want no Authorization header without a token, got %q", empty.requests[0].Header.Get("Authorization"))
	}
}

func TestFileCommandsRejectRedirectResponses(t *testing.T) {
	for _, command := range [][]string{{"get", "tool", "-"}, {"delete", "tool", "--etag", "v1"}} {
		t.Run(command[0], func(t *testing.T) {
			transport, out, err := callOrdos(t, []answer{{status: http.StatusFound, body: "redirect page"}}, append([]string{"files"}, command...)...)
			if err == nil || !strings.Contains(err.Error(), "302") || out != "" || len(transport.requests) != 1 {
				t.Fatalf("redirect: err=%v output=%q requests=%d", err, out, len(transport.requests))
			}
		})
	}
}

func TestAddress_EscapeSegments(t *testing.T) {
	// Slashes and spaces in identifiers must stay inside one path segment.
	c := &client{server: "https://project.example/"}
	got, err := c.address([]string{"runs", "a/b c:stop"}, nil)
	if err != nil {
		t.Fatalf("build request URL: %v", err)
	}
	if want := "https://project.example/api/v1/runs/a%2Fb%20c:stop"; got != want {
		t.Errorf("want %s, got %s", want, got)
	}
}

func TestAddress_NoServer(t *testing.T) {
	// Invalid server settings must identify the environment variable to correct.
	for _, server := range []string{"", "project.example", "not a url", "https://", "https://project.example?token=x", "https://project.example#fragment", "ftp://project.example"} {
		c := &client{server: server, profileResolved: true}
		_, err := c.address([]string{"health"}, nil)
		if err == nil {
			t.Fatalf("want a refusal for the server %q, got none", server)
		}
		if !strings.Contains(err.Error(), "ORDOS_SERVER") {
			t.Errorf("want a refusal naming ORDOS_SERVER, got %q", err.Error())
		}
	}
}

func TestCall_APIFailure(t *testing.T) {
	// Preserve the typed failure so display can use its code and permission argument.
	refused := `{"errorCode":"INSUFFICIENT_PERMISSION","message":"runs.create permission required","args":{"permission":"runs.create"}}`
	_, _, err := callOrdos(t, []answer{{status: http.StatusForbidden, body: refused}}, "run", "stop", "r-1")
	var failure *api.Failure
	if !errors.As(err, &failure) {
		t.Fatalf("error = %v, want *api.Failure", err)
	}
	if failure.ErrorCode != api.InsufficientPermission {
		t.Errorf("want %s, got %s", api.InsufficientPermission, failure.ErrorCode)
	}
	if got, want := showRefusal(err), "missing permission: runs.create: runs.create permission required"; got != want {
		t.Errorf("want %q, got %q", want, got)
	}
}

func TestCall_ProxyFailure(t *testing.T) {
	// Unexpected response formats must retain status and useful diagnostics.
	_, _, err := callOrdos(t, []answer{{status: http.StatusBadGateway, body: "<html>no upstream</html>"}}, "health")
	if err == nil {
		t.Fatal("want a refusal, got none")
	}
	if got := err.Error(); !strings.Contains(got, "502") || !strings.Contains(got, "no upstream") {
		t.Errorf("error omits status or response body: %q", got)
	}
}

func TestShowRefusal_ErrorCode(t *testing.T) {
	// Codes choose the summary; unknown codes remain visible and messages are flattened.
	cases := []struct {
		name    string
		refused *api.Failure
		want    string
	}{
		{
			name:    "known code",
			refused: &api.Failure{ErrorCode: api.NotFound, Message: "run r-9 not found"},
			want:    "resource not found: run r-9 not found",
		},
		{
			name: "retry delay",
			refused: &api.Failure{ErrorCode: api.RateLimited, Message: "come back later", Details: []api.Detail{
				{Type: api.OfRetryInfo, RetryAfterSeconds: 12},
			}},
			want: "rate limited; retry after 12 seconds: come back later",
		},
		{
			name:    "unavailable index",
			refused: &api.Failure{ErrorCode: api.IndexUnavailable, Message: "use the text mode"},
			want:    "search index unavailable: use the text mode",
		},
		{
			name:    "unknown code",
			refused: &api.Failure{ErrorCode: api.Code("SOMETHING_NEWER"), Message: "whatever it is"},
			want:    "SOMETHING_NEWER: whatever it is",
		},
		{
			name:    "multiline message",
			refused: &api.Failure{ErrorCode: api.Internal, Message: "one\ntwo"},
			want:    "internal server error; check the server log: one; two",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := showRefusal(c.refused); got != c.want {
				t.Errorf("want %q, got %q", c.want, got)
			}
		})
	}
}

func TestShowRefusal_FieldViolations(t *testing.T) {
	// Specific field violations replace the generic message, including unscoped errors.
	refused := &api.Failure{
		ErrorCode: api.InvalidArgument,
		Message:   "invalid declarations",
		Details: []api.Detail{{Type: api.OfFieldViolations, Violations: []api.FieldViolation{
			{Field: "steps[0].name", Description: "name required"},
			{Description: "workflow required"},
		}}},
	}
	want := "invalid request: field steps[0].name: name required; workflow required"
	if got := showRefusal(refused); got != want {
		t.Errorf("want %q, got %q", want, got)
	}
}

func TestShowRefusal_FieldViolationsEscapeTerminalControls(t *testing.T) {
	refused := &api.Failure{ErrorCode: api.InvalidArgument, Details: []api.Detail{{
		Type:       api.OfFieldViolations,
		Violations: []api.FieldViolation{{Field: "steps\x1b[2J", Description: "invalid\rvalue\nnext"}},
	}}}
	got := showRefusal(refused)
	if strings.ContainsAny(got, "\x1b\r\n") || !strings.Contains(got, `steps\x1b[2J`) || !strings.Contains(got, `invalid\rvalue; next`) {
		t.Fatalf("unsafe field diagnostic: %q", got)
	}
}

func TestIAMBindingCommands(t *testing.T) {
	for _, change := range []string{"add", "remove"} {
		r, _, err := callOrdos(t, nil, "iam-binding", change, "alice", "--role", "viewer", "--prefix", "docs/", "--element-type", "intent")
		if err != nil {
			t.Fatal(err)
		}
		want := `{"` + change + `":[{"role":"viewer","condition":{"prefix":"docs/","elementType":"intent"}}]}`
		if len(r.requests) != 1 || r.requests[0].Method != "PATCH" || strings.TrimSpace(r.bodies[0]) != want {
			t.Errorf("%s: %v", change, r.bodies)
		}
	}
	for _, args := range [][]string{
		{"create", "--principal", "alice"},
		{"update", "alice", "--etag", "v1"},
		{"add", "alice", "--role", "operator", "--prefix="},
		{"remove", "alice", "--role", "user", "--element-type="},
	} {
		r, _, err := callOrdos(t, nil, append([]string{"iam-binding"}, args...)...)
		if err == nil || len(r.requests) > 0 {
			t.Errorf("%v sent %v, error %v", args, r.bodies, err)
		}
	}
}

func TestAddress_RejectsCredentials(t *testing.T) {
	for _, server := range []string{"https://user:private@example.org", "https://example.org?token=private", "https://example.org#"} {
		c := &client{server: server, profileResolved: true}
		if _, err := c.address([]string{"health"}, nil); err == nil || strings.Contains(err.Error(), "private") {
			t.Errorf("unsafe server diagnostic: %v", err)
		}
	}
}
