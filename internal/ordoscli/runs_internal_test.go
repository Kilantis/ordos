package ordoscli

import (
	"net/http"
	"strings"
	"testing"
)

func TestStartRun_WorkflowAndElement(t *testing.T) {
	// Combine the workflow argument and element flags into the API payload.
	response := `{"id":"r-7","workflow":{"id":"build","revision":1},"element":{"type":"branch","id":"main"},"state":"queued","createdAt":"2026-09-04T10:00:00Z"}`
	transport, out, err := callOrdos(t, []answer{{status: http.StatusCreated, body: response}},
		"run", "start", "build", "--element", "branch", "--id", "main")
	if err != nil {
		t.Fatalf("start workflow run: %v", err)
	}
	if got, want := transport.requests[0].Method+" "+transport.requests[0].URL.String(), "POST https://project.example/api/v1/runs"; got != want {
		t.Errorf("want %s, got %s", want, got)
	}
	if want := `{"workflow":"build","element":{"type":"branch","id":"main"}}`; transport.bodies[0] != want {
		t.Errorf("want %s, got %s", want, transport.bodies[0])
	}
	want := "run       r-7\n" +
		"workflow  build\n" +
		"element   branch/main\n" +
		"state     queued\n" +
		"priority  0\n" +
		"created   2026-09-04T10:00:00Z\n"
	if out != want {
		t.Errorf("want:\n%s\ngot:\n%s", want, out)
	}
}

func TestStartRun_Event(t *testing.T) {
	// Include an event only when event fields are supplied.
	transport, _, err := callOrdos(t, nil, "run", "start", "build", "--element", "branch", "--id", "main", "--event", "pushed")
	if err != nil {
		t.Fatalf("start run with event: %v", err)
	}
	if want := `{"workflow":"build","element":{"type":"branch","id":"main"},"event":{"name":"pushed"}}`; transport.bodies[0] != want {
		t.Errorf("want %s, got %s", want, transport.bodies[0])
	}
}

func TestListRuns_Filters(t *testing.T) {
	// Preserve repeated states and omit unspecified filters.
	transport, _, err := callOrdos(t, []answer{{status: http.StatusOK, body: `{"runs":[]}`}},
		"run", "list", "--workflow", "build", "--state", "running", "--state", "queued", "--limit", "10")
	if err != nil {
		t.Fatalf("list filtered runs: %v", err)
	}
	got := transport.requests[0].URL.String()
	want := "https://project.example/api/v1/runs?limit=10&state=running&state=queued&workflow=build"
	if got != want {
		t.Errorf("want %s, got %s", want, got)
	}
}

func TestListRuns_Continuation(t *testing.T) {
	// Show the next cursor when present and retain headers for an empty final page.
	page := `{"runs":[{"id":"r-1","workflow":{"id":"build","revision":1},"element":{"type":"branch","id":"main"},"state":"running","step":"test","createdAt":"2026-09-04T10:00:00Z"}],"next":"aGVsbG8"}`
	_, out, err := callOrdos(t, []answer{{status: http.StatusOK, body: page}}, "run", "list")
	if err != nil {
		t.Fatalf("list first run page: %v", err)
	}
	want := "ID   WORKFLOW  ELEMENT      STATE    STEP  CREATED\n" +
		"r-1  build     branch/main  running  test  2026-09-04T10:00:00Z\n" +
		"\ncontinue with --cursor aGVsbG8\n"
	if out != want {
		t.Errorf("want:\n%s\ngot:\n%s", want, out)
	}

	last := `{"runs":[]}`
	_, out, err = callOrdos(t, []answer{{status: http.StatusOK, body: last}}, "run", "list")
	if err != nil {
		t.Fatalf("list empty run page: %v", err)
	}
	if want := "ID  WORKFLOW  ELEMENT  STATE  STEP  CREATED\n"; out != want {
		t.Errorf("want the header alone, got %q", out)
	}
}

func TestStopStep_Grace(t *testing.T) {
	// Omission selects the server default; explicit zero requests minimum grace.
	cases := []struct {
		name string
		args []string
		want string
	}{
		{name: "none", args: []string{"step", "stop", "r-1", "test"}, want: `{}`},
		{name: "zero", args: []string{"step", "stop", "r-1", "test", "--grace", "0s"}, want: `{"grace":"0s"}`},
		{name: "a duration", args: []string{"step", "stop", "r-1", "test", "--grace", "20s"}, want: `{"grace":"20s"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			transport, out, err := callOrdos(t, nil, c.args...)
			if err != nil {
				t.Fatalf("stop step: %v", err)
			}
			if got, want := transport.requests[0].URL.String(), "https://project.example/api/v1/runs/r-1/steps/test:stop"; got != want {
				t.Errorf("want %s, got %s", want, got)
			}
			if transport.bodies[0] != c.want {
				t.Errorf("want %s, got %s", c.want, transport.bodies[0])
			}
			if want := "step test stopped for run r-1\n"; out != want {
				t.Errorf("want %q, got %q", want, out)
			}
		})
	}
}

func TestListRunJobs_EntriesAndIDs(t *testing.T) {
	// Step-entry numbers distinguish repeated visits with identical job/attempt numbers.
	response := `{"jobs":[{"id":"a-1","step":"test","stepEntry":1,"job":"compile","number":1,"state":"failed",` +
		`"startedAt":"2026-09-04T10:00:06Z","endedAt":"2026-09-04T10:00:09Z",` +
		`"result":{"failure":"exited","exitCode":2,"detail":"the container said so"}},` +
		`{"id":"a-2","step":"test","stepEntry":3,"job":"compile","number":1,"state":"failed",` +
		`"startedAt":"2026-09-04T10:00:16Z","endedAt":"2026-09-04T10:00:19Z",` +
		`"result":{"failure":"exited","exitCode":2,"detail":"the container said so"}}]}`
	transport, out, err := callOrdos(t, []answer{{status: http.StatusOK, body: response}}, "run", "jobs", "r-1")
	if err != nil {
		t.Fatalf("read run jobs: %v", err)
	}
	if got, want := transport.requests[0].Method+" "+transport.requests[0].URL.String(), "GET https://project.example/api/v1/runs/r-1/jobs"; got != want {
		t.Errorf("want %s, got %s", want, got)
	}
	want := "ID   STEP  ENTRY  JOB      NUMBER  STATE   STARTED               ENDED                 RESULT\n" +
		"a-1  test  1      compile  1       failed  2026-09-04T10:00:06Z  2026-09-04T10:00:09Z  exited, exit code 2, the container said so\n" +
		"a-2  test  3      compile  1       failed  2026-09-04T10:00:16Z  2026-09-04T10:00:19Z  exited, exit code 2, the container said so\n"
	if out != want {
		t.Errorf("want:\n%s\ngot:\n%s", want, out)
	}
}

func TestReadRunEvents_EntriesAndCursor(t *testing.T) {
	// Show missing fields as dashes and include the run ID with its bound cursor.
	page := `{"entries":[` +
		`{"at":"2026-09-04T10:00:00Z","kind":"step-entered","step":"test","stepEntry":1},` +
		`{"at":"2026-09-04T10:00:07Z","kind":"job-run-ended","step":"test","stepEntry":1,"attempt":"a-1","detail":"cancelled"},` +
		`{"at":"2026-09-04T10:00:08Z","kind":"step-stopped","step":"test"}` +
		`],"next":"aGVsbG8"}`
	transport, out, err := callOrdos(t, []answer{{status: http.StatusOK, body: page}}, "run", "events", "r-1")
	if err != nil {
		t.Fatalf("read run events: %v", err)
	}
	if got, want := transport.requests[0].Method+" "+transport.requests[0].URL.String(), "GET https://project.example/api/v1/runs/r-1/events"; got != want {
		t.Errorf("want %s, got %s", want, got)
	}
	want := "AT                    KIND           STEP  ENTRY  ATTEMPT  DETAIL\n" +
		"2026-09-04T10:00:00Z  step-entered   test  1      -        -\n" +
		"2026-09-04T10:00:07Z  job-run-ended  test  1      a-1      cancelled\n" +
		"2026-09-04T10:00:08Z  step-stopped   test  -      -        -\n" +
		"\ncontinue with r-1 --cursor aGVsbG8\n"
	if out != want {
		t.Errorf("want:\n%s\ngot:\n%s", want, out)
	}
}

func TestStopRun_Confirmation(t *testing.T) {
	// Print confirmation even when the successful route has no response data.
	transport, out, err := callOrdos(t, nil, "run", "stop", "r-1")
	if err != nil {
		t.Fatalf("stop run: %v", err)
	}
	if got, want := transport.requests[0].Method+" "+transport.requests[0].URL.String(), "POST https://project.example/api/v1/runs/r-1:stop"; got != want {
		t.Errorf("want %s, got %s", want, got)
	}
	if want := "run r-1 cancelled\n"; out != want {
		t.Errorf("want %q, got %q", want, out)
	}
}

func TestPauseRun_Request(t *testing.T) {
	transport, out, err := callOrdos(t, nil, "run", "pause", "r-1")
	if err != nil {
		t.Fatal(err)
	}
	if got := transport.requests[0].Method + " " + transport.requests[0].URL.String(); got != "POST https://project.example/api/v1/runs/r-1:pause" {
		t.Fatalf("pause request = %s", got)
	}
	if out != "run r-1 paused\n" {
		t.Fatalf("output = %q", out)
	}
}

func TestListRuns_ExplicitLimit(t *testing.T) {
	// Send invalid explicit limits for server validation rather than selecting defaults.
	for _, typed := range []string{"0", "-3"} {
		transport, _, err := callOrdos(t, []answer{{status: http.StatusOK, body: `{"runs":[]}`}},
			"run", "list", "--limit", typed)
		if err != nil {
			t.Fatalf("list runs with explicit limit: %v", err)
		}
		if got, want := transport.requests[0].URL.String(), "https://project.example/api/v1/runs?limit="+typed; got != want {
			t.Errorf("want %s, got %s", want, got)
		}
	}
}

func TestListRuns_CursorFilters(t *testing.T) {
	// Continuation must repeat filters because the API binds its cursor to them.
	page := `{"runs":[],"next":"aGVsbG8"}`
	_, out, err := callOrdos(t, []answer{{status: http.StatusOK, body: page}},
		"run", "list", "--workflow", "build", "--element", "branch", "--id", "main",
		"--state", "running", "--state", "queued")
	if err != nil {
		t.Fatalf("list runs with cursor filters: %v", err)
	}
	want := "\ncontinue with --workflow build --element branch --id main --state running --state queued --cursor aGVsbG8\n"
	if !strings.HasSuffix(out, want) {
		t.Errorf("output = %q, want continuation suffix %q", out, want)
	}
}

func TestListRunJobs_PageAndContinuation(t *testing.T) {
	transport, out, err := callOrdos(t, []answer{{status: http.StatusOK, body: `{"jobs":[],"next":"next-page"}`}},
		"run", "jobs", "r-1", "--limit", "2", "--cursor", "previous-page")
	if err != nil {
		t.Fatal(err)
	}
	if len(transport.requests) != 1 {
		t.Fatalf("want one page request, got %d", len(transport.requests))
	}
	if got, want := transport.requests[0].URL.String(), "https://project.example/api/v1/runs/r-1/jobs?cursor=previous-page&limit=2"; got != want {
		t.Errorf("request = %s, want %s", got, want)
	}
	if !strings.HasSuffix(out, "\ncontinue with r-1 --cursor next-page\n") {
		t.Errorf("missing continuation: %q", out)
	}
}

func TestForgetRunHistory_ActivityRoute(t *testing.T) {
	transport, _, err := callOrdos(t, []answer{{status: 204}}, "run", "forget-history", "r-1")
	if err != nil {
		t.Fatal(err)
	}
	request := transport.requests[0]
	if request.Method != http.MethodDelete || request.URL.Path != "/api/v1/runs/r-1/activity" {
		t.Fatalf("request = %s %s", request.Method, request.URL)
	}
}
