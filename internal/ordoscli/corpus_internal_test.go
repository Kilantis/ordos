package ordoscli

import (
	"errors"
	"net/http"
	"testing"

	"code.kilantis.com/ordos/internal/api"
)

func TestCorpusCommandsCallTheAPI(t *testing.T) {
	transport, out, err := callOrdos(t, []answer{{status: 200, body: `{"key":"guides/a"}`}}, "knowledge", "exclude", "guides/a", "--etag", "entry.4")
	if err != nil || out != `{"key":"guides/a"}` {
		t.Fatalf("exclude printed %q, %v", out, err)
	}
	request := transport.requests[0]
	if request.Method != http.MethodPost || request.URL.Path != "/api/v1/knowledge/Z3VpZGVzL2E:exclude" || request.Header.Get("If-Match") != `"entry.4"` || request.Header.Get("Authorization") != "Bearer a-token" {
		t.Fatalf("request: %+v", request)
	}

	_, _, err = callOrdos(t, []answer{{status: 412, body: `{"errorCode":"REVISION_CONFLICT","message":"changed"}`}}, "memory", "delete", "a", "--element", "ticket/7", "--etag", "entry.4")
	var refusal *api.Failure
	if !errors.As(err, &refusal) || refusal.ErrorCode != api.RevisionConflict {
		t.Fatalf("a conflict returned %v", err)
	}

	transport, _, err = callOrdos(t, nil, "memory", "read")
	var wrong *mistyped
	if !errors.As(err, &wrong) || len(transport.requests) > 0 {
		t.Fatalf("a missing key returned %v after %d requests", err, len(transport.requests))
	}
}
