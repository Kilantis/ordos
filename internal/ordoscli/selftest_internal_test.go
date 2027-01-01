package ordoscli

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/api"
)

type selftestTransport func(*http.Request) (*http.Response, error)

func (f selftestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSelftestWaitBoundsPollRequests(t *testing.T) {
	initial := api.SelftestReport{ID: "original", State: "running"}
	polled := false
	c := &client{server: "https://project.example", web: &http.Client{Transport: selftestTransport(func(r *http.Request) (*http.Response, error) {
		polled = true
		if _, ok := r.Context().Deadline(); !ok {
			return nil, errors.New("poll has no deadline")
		}
		<-r.Context().Done()
		return nil, r.Context().Err()
	})}}
	// The margin lets the poll timer fire well before the wait ends, even under load.
	report, err := awaitSelftest(t.Context(), c, initial, selftestPollInterval+500*time.Millisecond)
	if err != nil || !polled || report.ID != initial.ID || report.State != "running" {
		t.Fatalf("timeout: report=%+v polled=%t err=%v", report, polled, err)
	}
}

func TestSelftestShortWaitDoesNotPoll(t *testing.T) {
	transport := &recorder{}
	c := &client{server: "https://project.example", web: &http.Client{Transport: transport}}
	report, err := awaitSelftest(t.Context(), c, api.SelftestReport{ID: "original", State: "running"}, time.Millisecond)
	if err != nil || report.State != "running" || len(transport.requests) != 0 {
		t.Fatalf("short wait: report=%+v requests=%d err=%v", report, len(transport.requests), err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := awaitSelftest(ctx, c, report, time.Minute); !errors.Is(err, context.Canceled) {
		t.Fatalf("parent cancellation lost: %v", err)
	}
}

func TestSelftestDoesNotReportAnotherChecksResult(t *testing.T) {
	transport := &recorder{answers: []answer{{status: 200, body: `{"id":"replacement","state":"passed"}`}}}
	c := &client{server: "https://project.example", web: &http.Client{Transport: transport}}
	report, err := awaitSelftest(t.Context(), c, api.SelftestReport{ID: "original", State: "running"}, time.Minute)
	if err == nil || !strings.Contains(err.Error(), "replaced") || report.ID != "original" {
		t.Fatalf("replacement accepted: report=%+v err=%v", report, err)
	}
}

// passing is a settled report with every stage succeeded.
const passing = `{"id":"check-one","state":"passed","image":"busybox:latest","runId":"run-one",` +
	`"startedAt":"2026-09-08T12:00:00Z","endedAt":"2026-09-08T12:01:00Z","removed":true,` +
	`"stages":[{"name":"database","state":"succeeded"},{"name":"worker","state":"succeeded"}]}`

func TestSelftest_StartsThenPollsUntilSettled(t *testing.T) {
	// The check outlives its request, so the command starts it and reads the
	// report again until it settles.
	running := `{"id":"check-one","state":"running","image":"busybox:latest","runId":"run-one",` +
		`"startedAt":"2026-09-08T12:00:00Z","removed":false,` +
		`"stages":[{"name":"database","state":"succeeded"},{"name":"worker","state":"pending"}]}`
	transport, out, err := callOrdos(t, []answer{
		{status: http.StatusAccepted, body: running},
		{status: http.StatusOK, body: passing},
	}, "project", "selftest")
	if err != nil {
		t.Fatalf("check the installation: %v", err)
	}
	if got, want := transport.requests[0].Method+" "+transport.requests[0].URL.String(),
		"POST https://project.example/api/v1/project:selftest"; got != want {
		t.Errorf("start request: want %s, got %s", want, got)
	}
	if got, want := transport.requests[1].Method+" "+transport.requests[1].URL.String(),
		"GET https://project.example/api/v1/project/selftest"; got != want {
		t.Errorf("poll request: want %s, got %s", want, got)
	}
	for _, want := range []string{"check    check-one", "state    passed", "STAGE", "worker    succeeded"} {
		if !strings.Contains(out, want) {
			t.Errorf("output does not contain %q:\n%s", want, out)
		}
	}
}

func TestSelftest_FailedCheckExitsNonzero(t *testing.T) {
	// A broken installation must fail the command, not merely print a table,
	// so a deployment script stops on it.
	failed := `{"id":"check-one","state":"failed","image":"busybox:latest","runId":"run-one",` +
		`"startedAt":"2026-09-08T12:00:00Z","endedAt":"2026-09-08T12:01:00Z","removed":true,` +
		`"stages":[{"name":"worker","state":"failed","detail":"the worker never reached the server"},` +
		`{"name":"probe-job","state":"skipped"}]}`
	_, out, err := callOrdos(t, []answer{{status: http.StatusAccepted, body: failed}}, "project", "selftest")
	if err == nil {
		t.Fatal("a failed check: got no error, want a command failure")
	}
	if !strings.Contains(out, "the worker never reached the server") {
		t.Errorf("output omits the diagnostic:\n%s", out)
	}
}

func TestSelftest_NoWaitReturnsWithoutPolling(t *testing.T) {
	// Starting without waiting makes exactly one request and does not report a
	// verdict the check has not reached.
	running := `{"id":"check-one","state":"running","image":"busybox:latest","runId":"run-one",` +
		`"startedAt":"2026-09-08T12:00:00Z","removed":false,"stages":[{"name":"database","state":"pending"}]}`
	transport, out, err := callOrdos(t, []answer{{status: http.StatusAccepted, body: running}}, "project", "selftest", "--no-wait")
	if err != nil {
		t.Fatalf("start the check: %v", err)
	}
	if len(transport.requests) != 1 {
		t.Errorf("requests = %d, want 1", len(transport.requests))
	}
	if strings.Contains(out, "incomplete") {
		t.Errorf("premature cleanup warning: %q", out)
	}
	if !strings.Contains(out, "check check-one started") {
		t.Errorf("output omits the started check:\n%s", out)
	}
}

func TestSelftestStatus_ReadsWithoutStarting(t *testing.T) {
	// Reading the latest report must not start another check.
	transport, _, err := callOrdos(t, []answer{{status: http.StatusOK, body: passing}}, "project", "selftest", "status")
	if err != nil {
		t.Fatalf("read the latest check: %v", err)
	}
	if got := transport.requests[0].Method; got != http.MethodGet {
		t.Errorf("method = %s, want GET", got)
	}
	if len(transport.requests) != 1 {
		t.Errorf("requests = %d, want 1", len(transport.requests))
	}
}

func TestSelftestNoWaitHonorsImmediateFailure(t *testing.T) {
	_, out, err := callOrdos(t, []answer{{status: 202, body: `{"id":"check","state":"failed","startedAt":"2026-09-08T12:00:00Z"}`}}, "project", "selftest", "--no-wait")
	if err == nil || strings.Contains(out, "check check started") {
		t.Errorf("immediate failure: %q, %v", out, err)
	}
}
