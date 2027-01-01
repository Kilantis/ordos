//go:build integration

package ordoscli

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStartTrial(t *testing.T) {
	script := filepath.Join(t.TempDir(), "mock.sh")
	if err := os.WriteFile(script, []byte("echo mocked"), 0o600); err != nil {
		t.Fatal(err)
	}
	response := `{"id":"t-1","workflow":{"id":"build","revision":0},"element":{"type":"issue","id":"1"},"state":"queued","createdAt":"2026-09-04T10:00:00Z","arms":{"review-depth":"long","model":"b"},` +
		`"trial":{"draft":"d-1","draftRevision":4,"launchedBy":"lea","job":"compile","element":{"type":"trial","id":"t-1"},"replay":{"run":"r-1","stepEntry":3}}}`
	transport, out, err := callOrdos(t, []answer{{status: http.StatusCreated, body: response}},
		"trial", "start", "build", "--draft", "d-1", "--job", "compile", "--copy-context", "--replay", "r-1", "--visit", "3", "--mock", "compile:2="+script, "--arm", "review-depth=long", "--arm", "model=b")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := transport.requests[0].Method+" "+transport.requests[0].URL.String(), "POST https://project.example/api/v1/trials"; got != want {
		t.Errorf("want %s, got %s", want, got)
	}
	if want := `{"draft":"d-1","workflow":"build","job":"compile","copyContext":true,"replay":{"run":"r-1","stepEntry":3},"mocks":[{"job":"compile","command":2,"run":"echo mocked"}],"arms":{"model":"b","review-depth":"long"}}`; transport.bodies[0] != want {
		t.Errorf("want %s, got %s", want, transport.bodies[0])
	}
	want := "run                  t-1\n" +
		"workflow             build\n" +
		"element              issue/1\n" +
		"state                queued\n" +
		"priority             0\n" +
		"created              2026-09-04T10:00:00Z\n" +
		"trial of             draft d-1 revision 4\n" +
		"only job             compile\n" +
		"keeps in             trial/t-1\n" +
		"inputs of            run r-1, step entry 3\n" +
		"arm of model         b\n" +
		"arm of review-depth  long\n"
	if out != want {
		t.Errorf("want:\n%s\ngot:\n%s", want, out)
	}
}

func TestStartTrial_Mistakes(t *testing.T) {
	for want, args := range map[string][]string{
		"with commands numbered from 1": {"--draft", "d", "--mock", "compile:0=mock.sh"},
		"--draft is required":           {},
		"--visit needs --replay":        {"--draft", "d", "--visit", "2"},
		"<job>:<number>=<file>":         {"--draft", "d", "--mock", "compile=mock.sh"},
		"write <experiment>=<arm>":      {"--draft", "d", "--arm", "review-depth"},
		"script of --mock compile:1: ":  {"--draft", "d", "--mock", "compile:1=/absent"},
	} {
		transport, _, err := callOrdos(t, nil, append([]string{"trial", "start", "build"}, args...)...)
		if err == nil || !strings.Contains(err.Error(), want) || len(transport.requests) != 0 {
			t.Errorf("%v: %v, want %q before any request", args, err, want)
		}
	}
}

func TestListTrials(t *testing.T) {
	page := `{"runs":[],"next":"aGVsbG8"}`
	transport, out, err := callOrdos(t, []answer{{status: http.StatusOK, body: page}}, "trial", "list", "--draft", "d-1", "--state", "failed")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := transport.requests[0].URL.String(), "https://project.example/api/v1/trials?draft=d-1&state=failed"; got != want {
		t.Errorf("want %s, got %s", want, got)
	}
	if !strings.HasSuffix(out, "\ncontinue with --draft d-1 --state failed --cursor aGVsbG8\n") {
		t.Errorf("got %q", out)
	}
}

func TestStartTrialRefusesTwoArmsOfOneExperiment(t *testing.T) {
	transport, _, err := callOrdos(t, nil, "trial", "start", "build", "--draft", "d", "--arm", "a=one", "--arm", "a=two")
	if err == nil || len(transport.requests) > 0 {
		t.Errorf("made %d requests, error %v", len(transport.requests), err)
	}
}
