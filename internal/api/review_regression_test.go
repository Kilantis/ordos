package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/workflow"
)

type countingLogin struct {
	api.Roles
	api.Authentication
	calls int
}

func (a *countingLogin) Login(context.Context, string, string, time.Time) (access.Login, error) {
	a.calls++
	return access.Login{}, access.ErrCredentials
}

func TestAlternateLoginPathsCannotBypassPeerAdmission(t *testing.T) {
	auth := &countingLogin{}
	server, _ := newTestServer(t, &testProject{authentication: auth})
	for range 5 {
		response := authRequest(t, server, http.MethodPost, "/auth/login", `{"id":"user","password":"password"}`, map[string]string{"Origin": testOrigin})
		if response.Code != 403 {
			t.Fatal(response.Code)
		}
	}
	for _, path := range []string{"/auth/login", "//auth/login", "/auth//login", "/%61uth/login", "/auth/login/"} {
		response := authRequest(t, server, http.MethodPost, path, `{"id":"user","password":"password"}`, map[string]string{"Origin": testOrigin})
		if response.Code != 429 && response.Code != 404 {
			t.Fatalf("%s returned %d: %s", path, response.Code, response.Body)
		}
	}
	if auth.calls != 5 {
		t.Fatalf("alternate route reached login backend: calls=%d", auth.calls)
	}
}

func TestManifestSensitiveResponseDisablesCaching(t *testing.T) {
	f := &testProject{manifest: protocol.Job{MaskValues: []string{"job-secret"}}}
	server, signer := newTestServer(t, f)
	token, err := signer.Issue(access.Job{Execution: "attempt"}, testTime)
	if err != nil {
		t.Fatal(err)
	}
	response := getResponse(server, "/api/v1/jobRuns/attempt/manifest", map[string]string{"Authorization": "Bearer " + token})
	if response.Code != 200 || !strings.Contains(response.Body.String(), "job-secret") || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %v %s", response.Code, response.Header(), response.Body)
	}
}

func TestTriggerCallSummaryOmitsRequestDataAndDetailPreservesIt(t *testing.T) {
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleViewer}, triggerCalls: []api.TriggerCall{{ID: "hook", Body: []byte("original body"), Headers: map[string][]string{"x-event": {"push"}}}}}
	server, _ := newTestServer(t, f)
	page := getResponse(server, "/api/v1/triggers/calls", operatorHeaders())
	if page.Code != 200 || strings.Contains(page.Body.String(), `"body"`) || strings.Contains(page.Body.String(), `"headers"`) {
		t.Fatalf("summary: %d %s", page.Code, page.Body)
	}
	detail := getResponse(server, "/api/v1/triggers/calls/hook", operatorHeaders())
	var hook api.TriggerCall
	if err := json.Unmarshal(detail.Body.Bytes(), &hook); err != nil {
		t.Fatal(err)
	}
	if detail.Code != 200 || string(hook.Body) != "original body" || hook.Headers["x-event"][0] != "push" {
		t.Fatalf("detail: %d %s", detail.Code, detail.Body)
	}
	if response := getResponse(server, "/api/v1/triggers/calls/missing", operatorHeaders()); response.Code != 404 {
		t.Fatal(response.Code)
	}
	if response := getResponse(server, "/api/v1/triggers/calls/hook", nil); response.Code != http.StatusForbidden {
		t.Fatal(response.Code)
	}
}

func TestRunResultDoesNotExposePrivateObjectAddress(t *testing.T) {
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleViewer}, runs: map[string]workflow.Run{"run": {ID: "run", Status: workflow.RunStatus{Result: workflow.Result{OutputKey: "input/output/private-key"}}}}}
	server, _ := newTestServer(t, f)
	response := getResponse(server, "/api/v1/runs/run", operatorHeaders())
	if response.Code != 200 || strings.Contains(response.Body.String(), "private-key") || !strings.Contains(response.Body.String(), `"hasOutput":true`) {
		t.Fatalf("%d %s", response.Code, response.Body)
	}
}
