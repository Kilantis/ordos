package ordoscli

import (
	"net/http"
	"testing"
)

func TestStandby_Force(t *testing.T) {
	// Force controls termination of active work; the response supplies updated status.
	status := `{"paused":true,"capacity":8,"jobsRunning":0,"runsRunning":1,"runsQueued":4}`
	transport, out, err := callOrdos(t, []answer{{status: http.StatusOK, body: status}}, "standby", "--force")
	if err != nil {
		t.Fatalf("enter forced standby: %v", err)
	}
	if got, want := transport.requests[0].URL.String(), "https://project.example/api/v1/project:standby"; got != want {
		t.Errorf("want %s, got %s", want, got)
	}
	if want := `{"force":true}`; transport.bodies[0] != want {
		t.Errorf("want %s, got %s", want, transport.bodies[0])
	}
	want := "paused        yes\n" +
		"capacity      8\n" +
		"jobs running  0\n" +
		"runs running  1\n" +
		"runs queued   4\n"
	if out != want {
		t.Errorf("want:\n%s\ngot:\n%s", want, out)
	}

	plain, _, err := callOrdos(t, []answer{{status: http.StatusOK, body: status}}, "standby")
	if err != nil {
		t.Fatalf("enter standby: %v", err)
	}
	if want := `{}`; plain.bodies[0] != want {
		t.Errorf("want %s, got %s", want, plain.bodies[0])
	}
}

func TestReadHealth_Components(t *testing.T) {
	// Unhealthy components remain a successful API response with visible health status.
	page := `{"up":false,"components":[{"name":"db","up":true},{"name":"storage","up":false}]}`
	transport, out, err := callOrdos(t, []answer{{status: http.StatusOK, body: page}}, "health")
	if err != nil {
		t.Fatalf("read component health: %v", err)
	}
	if got, want := transport.requests[0].Method+" "+transport.requests[0].URL.String(), "GET https://project.example/api/v1/health"; got != want {
		t.Errorf("want %s, got %s", want, got)
	}
	want := "up  no\n" +
		"\n" +
		"COMPONENT  UP\n" +
		"db         yes\n" +
		"storage    no\n"
	if out != want {
		t.Errorf("want:\n%s\ngot:\n%s", want, out)
	}
}

func TestWorkflowCommands_Routes(t *testing.T) {
	// Each workflow operation calls its corresponding route once.
	cases := []struct {
		args []string
		at   string
		want string
	}{
		{args: []string{"workflow", "pause", "build"}, at: "pause", want: "workflow build paused\n"},
		{args: []string{"workflow", "resume", "build"}, at: "resume", want: "workflow build resumed\n"},
		{args: []string{"workflow", "stop", "build"}, at: "stop", want: "runs cancelled for workflow build\n"},
	}
	for _, c := range cases {
		t.Run(c.at, func(t *testing.T) {
			transport, out, err := callOrdos(t, nil, c.args...)
			if err != nil {
				t.Fatalf("workflow %s: %v", c.at, err)
			}
			want := "https://project.example/api/v1/workflows/build:" + c.at
			if got := transport.requests[0].URL.String(); got != want {
				t.Errorf("want %s, got %s", want, got)
			}
			if out != c.want {
				t.Errorf("want %q, got %q", c.want, out)
			}
		})
	}
}
