package ordoscli

import (
	"net/http"
	"testing"
)

func TestReadLog_AvailablePages(t *testing.T) {
	// Read until the cursor stops advancing, using the same execution ID on every page.
	first := `{"records":[{"type":"job","attempt":1,"started":"2026-09-04T10:00:00Z","commands":["go test ./..."]}],"next":1,"archived":false}`
	second := `{"records":[{"type":"output","command":0,"stream":"stdout","text":"ok"}],"next":2,"archived":false}`
	third := `{"records":[],"next":2,"archived":false}`
	transport, out, err := callOrdos(t, []answer{
		{status: http.StatusOK, body: first},
		{status: http.StatusOK, body: second},
		{status: http.StatusOK, body: third},
	}, "log", "r-1", "a-1")
	if err != nil {
		t.Fatalf("read available log pages: %v", err)
	}
	if len(transport.requests) != 3 {
		t.Fatalf("want three requests, got %d", len(transport.requests))
	}
	at := []string{
		"https://project.example/api/v1/runs/r-1/jobs/a-1/logs",
		"https://project.example/api/v1/runs/r-1/jobs/a-1/logs?after=1",
		"https://project.example/api/v1/runs/r-1/jobs/a-1/logs?after=2",
	}
	for i, want := range at {
		if got := transport.requests[i].URL.String(); got != want {
			t.Errorf("want %s, got %s", want, got)
		}
	}
	if want := "attempt 1, started 2026-09-04T10:00:00Z\n  ok\n"; out != want {
		t.Errorf("want %q, got %q", want, out)
	}
}

func TestReadLog_FollowUntilArchived(t *testing.T) {
	// Follow stops when archival confirms no more records can arrive.
	active := `{"records":[{"type":"output","command":0,"stream":"stdout","text":"working"}],"next":4,"archived":false}`
	archived := `{"records":[],"next":4,"archived":true}`
	transport, out, err := callOrdos(t, []answer{
		{status: http.StatusOK, body: active},
		{status: http.StatusOK, body: archived},
	}, "log", "r-1", "a-1", "--follow")
	if err != nil {
		t.Fatalf("follow log until archival: %v", err)
	}
	if len(transport.requests) != 2 {
		t.Fatalf("want two requests, got %d", len(transport.requests))
	}
	if got, want := transport.requests[0].URL.String(), "https://project.example/api/v1/runs/r-1/jobs/a-1/logs"; got != want {
		t.Errorf("want %s, got %s", want, got)
	}
	if got, want := transport.requests[1].URL.String(), "https://project.example/api/v1/runs/r-1/jobs/a-1/logs?after=4"; got != want {
		t.Errorf("want %s, got %s", want, got)
	}
	if want := "  working\n"; out != want {
		t.Errorf("want %q, got %q", want, out)
	}
}

func TestWriteRecord_RecordTypes(t *testing.T) {
	// Include metadata, command text, stream markers, timing and unknown record types.
	page := `{"records":[` +
		`{"type":"job","attempt":2,"started":"2026-09-04T10:00:00Z","commands":["go build ./...","go test ./..."]},` +
		`{"type":"command","command":1,"at":"2026-09-04T10:00:01Z"},` +
		`{"type":"output","command":1,"stream":"stdout","text":"ok"},` +
		`{"type":"output","command":1,"stream":"stderr","text":"a warning"},` +
		`{"type":"command stats","command":1,"durationMillis":412},` +
		`{"type":"something newer"}` +
		`],"next":6,"archived":true}`
	_, out, err := callOrdos(t, []answer{{status: http.StatusOK, body: page}}, "log", "r-1", "a-1")
	if err != nil {
		t.Fatalf("read log record types: %v", err)
	}
	want := "attempt 2, started 2026-09-04T10:00:00Z\n" +
		"$ go test ./...\n" +
		"  ok\n" +
		"! a warning\n" +
		"= 412ms\n" +
		"? something newer\n"
	if out != want {
		t.Errorf("want:\n%s\ngot:\n%s", want, out)
	}
}

func TestWriteRecord_MissingCommandText(t *testing.T) {
	// Without the opening record's command list, display the command index.
	page := `{"records":[{"type":"command","command":3,"at":"2026-09-04T10:00:01Z"}],"next":9,"archived":true}`
	_, out, err := callOrdos(t, []answer{{status: http.StatusOK, body: page}}, "log", "r-1", "a-1")
	if err != nil {
		t.Fatalf("read log without command names: %v", err)
	}
	if want := "$ command 3\n"; out != want {
		t.Errorf("want %q, got %q", want, out)
	}
}

func TestListTriggerCalls_PageAndCursor(t *testing.T) {
	// Show one page and its cursor instead of loading all received calls.
	page := `{"calls":[{"id":"h-1","at":"2026-09-04T10:00:00Z","path":"/api/v1/hooks/gitlab","triggered":[{"workflow":"build","matched":true,"run":"r-1"}]},` +
		`{"id":"h-2","at":"2026-09-04T10:01:00Z","path":"/api/v1/hooks/gitlab"}],"next":"bmV4dA"}`
	transport, out, err := callOrdos(t, []answer{{status: http.StatusOK, body: page}}, "trigger-calls", "list", "--limit", "2")
	if err != nil {
		t.Fatalf("list trigger calls: %v", err)
	}
	if got, want := transport.requests[0].URL.String(), "https://project.example/api/v1/triggers/calls?limit=2"; got != want {
		t.Errorf("want %s, got %s", want, got)
	}
	want := "ID   AT                    PATH                  TRIGGERED\n" +
		"h-1  2026-09-04T10:00:00Z  /api/v1/hooks/gitlab  build: r-1\n" +
		"h-2  2026-09-04T10:01:00Z  /api/v1/hooks/gitlab  -\n" +
		"\ncontinue with --cursor bmV4dA\n"
	if out != want {
		t.Errorf("want:\n%s\ngot:\n%s", want, out)
	}
}

func TestListTriggerCalls_ExplicitLimit(t *testing.T) {
	// Preserve explicit zero for server validation instead of selecting its default.
	transport, _, err := callOrdos(t, []answer{{status: http.StatusOK, body: `{"calls":[]}`}},
		"trigger-calls", "list", "--limit", "0")
	if err != nil {
		t.Fatalf("list trigger calls with explicit limit: %v", err)
	}
	if got, want := transport.requests[0].URL.String(), "https://project.example/api/v1/triggers/calls?limit=0"; got != want {
		t.Errorf("want %s, got %s", want, got)
	}
}

func TestReadLog_FollowsRetainedSuffixWithAbsoluteOffsets(t *testing.T) {
	transport, out, err := callOrdos(t, []answer{
		{status: http.StatusOK, body: `{"first":5,"next":7,"records":[{"type":"command","command":2},{"type":"output","stream":"stdout","text":"first retained"}]}`},
		{status: http.StatusOK, body: `{"first":5,"next":8,"records":[{"type":"output","stream":"stdout","text":"next retained"}]}`},
		{status: http.StatusOK, body: `{"first":12,"next":13,"closed":true,"archived":false,"records":[{"type":"output","stream":"stdout","text":"last retained"}]}`},
		{status: http.StatusOK, body: `{"first":12,"next":13,"closed":true,"archived":false,"records":[]}`},
	}, "log", "r-1", "attempt-1", "--follow")
	if err != nil {
		t.Fatal(err)
	}
	want := "! earlier log records were removed; continuing at offset 5\n$ command 2\n  first retained\n  next retained\n! earlier log records were removed; continuing at offset 12\n  last retained\n"
	if out != want {
		t.Fatalf("log output = %q, want %q", out, want)
	}
	if len(transport.requests) != 4 {
		t.Fatalf("requests = %d, want four pages without waiting for archival", len(transport.requests))
	}
	for i, after := range []string{"", "7", "8", "13"} {
		if got := transport.requests[i].URL.Query().Get("after"); got != after {
			t.Errorf("page %d after = %q, want %q", i, got, after)
		}
	}
}
