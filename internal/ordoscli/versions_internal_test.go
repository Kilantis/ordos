package ordoscli

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// calls lists the requests a command sent as "METHOD /path?query".
func calls(transport *recorder) []string {
	sent := make([]string, 0, len(transport.requests))
	for _, request := range transport.requests {
		sent = append(sent, request.Method+" "+request.URL.RequestURI())
	}
	return sent
}

const firstRevisionDraft = `{"id":"draft-1","etag":"1","revision":1,"definitions":{"workflows":{},"triggers":{}}}`

const versionResponse = `{"version":3,"publishedAt":"2026-10-14T09:30:00Z","author":"alice","metadata":{"ticket":"FAC-12"},
	"workflows":{"build":{"steps":[{"name":"compile"}],"jobs":{}}},"triggers":{"source":{"path":"/api/v1/hooks/source"}}}`

func TestDefinitionsHistory_ListsVersionsWithTheirMetadata(t *testing.T) {
	transport, output, err := callOrdos(t, []answer{{status: http.StatusOK, body: `{"items":[
		{"version":3,"publishedAt":"2026-10-14T09:30:00Z","author":"alice","name":"Cypress 15","metadata":{"ticket":"FAC-12","git.commit":"0123abc"}},
		{"version":2,"publishedAt":"2026-10-13T08:00:00Z","author":"","metadata":{}}],"next":"opaque"}`}},
		"definitions", "history", "--limit", "2")
	if err != nil {
		t.Fatal(err)
	}
	if got := calls(transport); !slices.Equal(got, []string{"GET /api/v1/definitions/versions?limit=2"}) {
		t.Fatalf("requests = %q", got)
	}
	for _, line := range []string{
		"VERSION  NAME        PUBLISHED             AUTHOR  METADATA",
		"3        Cypress 15  2026-10-14T09:30:00Z  alice   git.commit=0123abc, ticket=FAC-12",
		"2        -           2026-10-13T08:00:00Z  -       -",
		"continue with --cursor opaque",
	} {
		if !strings.Contains(output, line) {
			t.Errorf("output lacks %q:\n%s", line, output)
		}
	}
}

func TestDefinitionsRead_Version(t *testing.T) {
	transport, output, err := callOrdos(t, []answer{{status: http.StatusOK, body: versionResponse}}, "definitions", "read", "--version", "3")
	if err != nil {
		t.Fatal(err)
	}
	if got := calls(transport); !slices.Equal(got, []string{"GET /api/v1/definitions/versions/3"}) {
		t.Fatalf("requests = %q", got)
	}
	if !strings.Contains(output, `"workflows": {`) || !strings.Contains(output, `"author": "alice"`) {
		t.Fatalf("output = %s", output)
	}
	for _, args := range [][]string{{"--version", "3", "--published"}, {"draft-1", "--version", "3"}, {"--version", "0"}} {
		transport, _, err := callOrdos(t, nil, append([]string{"definitions", "read"}, args...)...)
		var wrong *mistyped
		if !errors.As(err, &wrong) || len(transport.requests) != 0 {
			t.Errorf("read %q: %v after %d requests; want a usage error before any request", args, err, len(transport.requests))
		}
	}
}

func TestDefinitionsRestore_IntoANamedDraftWithoutPublishing(t *testing.T) {
	transport, output, err := callOrdos(t, []answer{
		{status: http.StatusOK, body: firstRevisionDraft},
		{status: http.StatusOK, body: `{"id":"draft-1","etag":"2","revision":2,"definitions":{"workflows":{},"triggers":{}}}`},
	}, "definitions", "restore", "3", "--draft", "draft-1")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"GET /api/v1/definitions/drafts/draft-1", "POST /api/v1/definitions/drafts/draft-1:restore"}
	if got := calls(transport); !slices.Equal(got, want) {
		t.Fatalf("requests = %q, want %q", got, want)
	}
	if want := `{"version":3,"etag":"1"}`; transport.bodies[1] != want {
		t.Fatalf("restore body = %s, want %s", transport.bodies[1], want)
	}
	if !strings.Contains(output, "draft draft-1 revision 2 holds version 3 with its assets, not published") {
		t.Fatalf("output = %s", output)
	}
}

func TestDefinitionsRestore_CreatesANewDraft(t *testing.T) {
	transport, _, err := callOrdos(t, []answer{
		{status: http.StatusCreated, body: `{"id":"draft-2","etag":"1","revision":1,"baseVersion":5,"definitions":{"workflows":{},"triggers":{}}}`},
		{status: http.StatusOK, body: `{"id":"draft-2","etag":"2","revision":2,"baseVersion":5,"definitions":{"workflows":{},"triggers":{}}}`},
	}, "definitions", "restore", "3")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"POST /api/v1/definitions/drafts", "POST /api/v1/definitions/drafts/draft-2:restore"}
	if got := calls(transport); !slices.Equal(got, want) {
		t.Fatalf("requests = %q, want %q", got, want)
	}
	if want := `{"name":"Version 3 restored"}`; transport.bodies[0] != want {
		t.Fatalf("creation body = %s, want %s", transport.bodies[0], want)
	}
	if want := `{"version":3,"etag":"1"}`; transport.bodies[1] != want {
		t.Fatalf("restore did not use the created draft's etag: %s", transport.bodies[1])
	}
}

func TestDefinitionsRestore_StopsOnAConcurrentEdit(t *testing.T) {
	transport, _, err := callOrdos(t, []answer{
		{status: http.StatusOK, body: firstRevisionDraft},
		{status: http.StatusConflict, body: `{"errorCode":"CONFLICT","message":"draft changed; reload it before saving or publishing"}`},
	}, "definitions", "restore", "3", "--draft", "draft-1")
	if err == nil || !strings.Contains(err.Error(), "draft changed") || len(transport.requests) != 2 {
		t.Fatalf("restore over a concurrent edit: %v after %d requests", err, len(transport.requests))
	}
}

func TestDefinitionsPublish_RefusesABehindDraftWithoutAChoice(t *testing.T) {
	behind := `{"errorCode":"CONFLICT","message":"draft started from version 2","args":{"baseVersion":"2","currentVersion":"4"}}`
	transport, _, err := callOrdos(t, []answer{{status: http.StatusOK, body: firstRevisionDraft}, {status: http.StatusConflict, body: behind}}, "definitions", "publish", "draft-1")
	if err == nil || !strings.Contains(err.Error(), "started from version 2 and the current version is 4") || !strings.Contains(err.Error(), "--rebase") || len(transport.requests) != 2 {
		t.Fatalf("behind publication: %v after %d requests", err, len(transport.requests))
	}
	transport, _, err = callOrdos(t, []answer{{status: http.StatusOK, body: firstRevisionDraft}, {status: http.StatusOK, body: publishedVersion}}, "definitions", "publish", "draft-1", "--as-is")
	if err != nil || transport.bodies[1] != `{"asIs":true}` {
		t.Fatalf("publication as is: %v, body %q", err, transport.bodies[1])
	}
	transport, output, err := callOrdos(t, []answer{
		{status: http.StatusOK, body: firstRevisionDraft},
		{status: http.StatusConflict, body: `{"errorCode":"CONFLICT","message":"conflicts","details":[{"type":"merge_conflicts","conflicts":[{"path":["workflows","build","steps",{"step":"test"},"timeout"],"mine":"5m","theirs":"10m"}]}]}`},
	}, "definitions", "publish", "draft-1", "--rebase")
	if err == nil || !strings.Contains(output, "conflict at workflows.build.steps[test].timeout") || len(transport.requests) != 2 || calls(transport)[1] != "POST /api/v1/definitions/drafts/draft-1:rebase" {
		t.Fatalf("update before publication: %v, output %q, requests %q", err, output, calls(transport))
	}
}

func TestDefinitionsPublish_SendsMetadata(t *testing.T) {
	transport, _, err := callOrdos(t, []answer{{status: http.StatusOK, body: firstRevisionDraft}, {status: http.StatusOK, body: publishedVersion}},
		"definitions", "publish", "draft-1", "--version-name", "Cypress 15", "--meta", "ticket=FAC-12", "--meta", "note=a=b")
	if err != nil {
		t.Fatal(err)
	}
	if got := calls(transport); got[1] != "POST /api/v1/definitions/drafts/draft-1:publish?etag=1" {
		t.Fatalf("requests = %q", got)
	}
	if want := `{"name":"Cypress 15","metadata":{"note":"a=b","ticket":"FAC-12"}}`; transport.bodies[1] != want {
		t.Fatalf("publication body = %s, want %s", transport.bodies[1], want)
	}
	for _, meta := range [][]string{{"ticket"}, {"Ticket=FAC-12"}, {"ticket=FAC-12", "ticket=FAC-13"}, {"ticket="}} {
		args := []string{"definitions", "publish", "draft-1"}
		for _, value := range meta {
			args = append(args, "--meta", value)
		}
		transport, _, err := callOrdos(t, nil, args...)
		var wrong *mistyped
		if !errors.As(err, &wrong) || len(transport.requests) != 0 {
			t.Errorf("publish with --meta %q: %v after %d requests; want a usage error before any request", meta, err, len(transport.requests))
		}
	}
}

func TestDefinitionsPublish_RefusesALongVersionNameBeforeAnyRequest(t *testing.T) {
	transport, _, err := callOrdos(t, nil, "definitions", "publish", "draft-1", "--version-name", strings.Repeat("v", 25))
	var wrong *mistyped
	if !errors.As(err, &wrong) || len(transport.requests) != 0 {
		t.Fatalf("publish with a 25-character name: %v after %d requests; want a usage error before any request", err, len(transport.requests))
	}
}

// publishedVersion answers a publication with the version it recorded.
const publishedVersion = `{"version":5,"publishedAt":"2026-10-14T09:30:00Z","author":"alice","metadata":{}}`

func TestDefinitionsPublish_ReportsTheRecordedVersion(t *testing.T) {
	transport, output, err := callOrdos(t, []answer{
		{status: http.StatusOK, body: firstRevisionDraft},
		{status: http.StatusOK, body: publishedVersion},
		{status: http.StatusForbidden, body: `{"errorCode":"FORBIDDEN","message":"history is not permitted"}`},
	}, "definitions", "publish", "draft-1")
	if err != nil || len(transport.requests) != 2 || !strings.Contains(output, "draft draft-1 published as version 5") {
		t.Fatalf("publication: err=%v requests=%q output=%q", err, calls(transport), output)
	}
}
