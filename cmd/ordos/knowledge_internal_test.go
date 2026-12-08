package main

import (
	"errors"
	"testing"

	"code.kilantis.com/ordos/internal/api"
)

func TestKnowledgeCLIUsesAuthenticationAndOriginalPrecondition(t *testing.T) {
	transport, _, err := callOrdos(t, []answer{{status: 412, body: `{"errorCode":"REVISION_CONFLICT","message":"changed"}`}}, "knowledge", "delete", "--scope", "project", "--key", "doc", "--etag", `"old"`)
	var refusal *api.Failure
	if !errors.As(err, &refusal) || refusal.ErrorCode != api.RevisionConflict {
		t.Fatalf("conflict: %v", err)
	}
	if len(transport.requests) != 1 {
		t.Fatalf("unexpected retry: %d", len(transport.requests))
	}
	request := transport.requests[0]
	if request.URL.Path != "/api/v1/project/knowledge/ZG9j" || request.Header.Get("If-Match") != `"old"` || request.Header.Get("Authorization") != "Bearer a-token" || transport.bodies[0] != "" {
		t.Fatalf("request: %+v body=%s", request, transport.bodies[0])
	}
}
