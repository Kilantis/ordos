//go:build integration

package main

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/hooks"
	objectstore "code.kilantis.com/ordos/internal/objects/store"
)

func TestHookRefusal_LongPublicPathsStayOutOfResponsesAndLogs(t *testing.T) {
	s := definitionServer(t)
	var logs bytes.Buffer
	s.log = slog.New(slog.NewJSONHandler(&logs, nil))
	suffix := strings.Repeat("untrusted-", 10000)
	request := func(method, path string, want int) {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(`{}`))
		w := httptest.NewRecorder()
		s.api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("status=%d want=%d: %s", w.Code, want, w.Body.String())
		}
		if w.Body.Len() > 1024 || strings.Contains(w.Body.String(), suffix) {
			t.Fatalf("reflected request: response has %d bytes", w.Body.Len())
		}
	}
	request(http.MethodGet, "/api/v1/hooks/"+suffix, http.StatusMethodNotAllowed)
	request(http.MethodPost, "/api/v1/hooks/"+suffix, http.StatusNotFound)
	if _, err := publishTestEndpoint(t, s, "public", definitions.EndpointDeclaration{Path: "/api/v1/hooks/public", Proof: definitions.ProofDeclaration{Type: hooks.ProofNone}, Triggers: map[string]hooks.Trigger{"push": {When: "true", Identifier: `"repo/one"`}}}); err != nil {
		t.Fatal(err)
	}
	publishTestWorkflow(t, s, "build", api.WorkflowSpec{
		Steps:    []api.WorkflowStep{{Name: "compile"}},
		Triggers: []api.TriggerSubscription{{Endpoint: "public", Trigger: "push"}},
	})
	closed, err := blobstore.OnDisk(blobstore.Disk{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	s.objects = objectstore.New(s.database, closed.Files(), s.activity)
	if err = closed.Close(); err != nil {
		t.Fatal(err)
	}
	request(http.MethodPost, "/api/v1/hooks/public/"+suffix, http.StatusInternalServerError)
	if !strings.Contains(logs.String(), "persisting hook request failed") {
		t.Fatal("did not reach the failing persistence operation")
	}
	if logs.Len() > 2048 || strings.Contains(logs.String(), suffix) {
		t.Fatalf("reflected request in %d bytes of logs", logs.Len())
	}
}

func TestHookIdentityAuthenticatesBeforeRecording(t *testing.T) {
	s := definitionServer(t)
	for _, spec := range []struct{ id, role string }{{"allowed", "operator"}, {"denied", "ordos-board-hook"}} {
		_, err := publishTestEndpoint(t, s, spec.id, definitions.EndpointDeclaration{
			Path:     "/api/v1/hooks/" + spec.id,
			Proof:    definitions.ProofDeclaration{Type: hooks.ProofIdentity, Roles: []string{spec.role}},
			Triggers: map[string]hooks.Trigger{"push": {When: "false", Identifier: `"repo/one"`}},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		path, token string
		status      int
	}{
		{"allowed", "", http.StatusForbidden},
		{"allowed", "invalid", http.StatusForbidden},
		{"allowed", "limited-operator", http.StatusForbidden},
		{"denied", "test-operator", http.StatusForbidden},
		{"allowed", "test-operator", http.StatusAccepted},
	} {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/hooks/"+tc.path, strings.NewReader(`{}`))
		r.Header.Set("Authorization", "Bearer "+tc.token)
		w := httptest.NewRecorder()
		s.api.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatalf("%s: got %d want %d: %s", tc.path, w.Code, tc.status, w.Body.String())
		}
		page, err := s.receiver.ListReceived(t.Context(), hooks.ReceivedQuery{Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		want := 0
		if tc.status == http.StatusAccepted {
			want = 1
		}
		if len(page.Items) != want {
			t.Fatalf("recorded %d calls, want %d", len(page.Items), want)
		}
		for _, call := range page.Items {
			if _, found := call.Headers["authorization"]; found {
				t.Fatal("stored bearer credential")
			}
		}
	}
}
