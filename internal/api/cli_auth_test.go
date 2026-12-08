//go:build integration

package api_test

import (
	"encoding/json"
	"testing"

	"code.kilantis.com/ordos/internal/access"
)

func TestCLIApprovalAndRevocationThroughHTTP(t *testing.T) {
	server, identities := authenticationAPI(t)
	if err := identities.SaveIdentity(t.Context(), access.Identity{ID: "alice", Kind: "user", Roles: []access.Role{access.RoleUser}}, "correct horse battery", true); err != nil {
		t.Fatal(err)
	}
	// Prepare through the store to isolate authorization from the public peer limiter.
	device, err := identities.CreateDevice(t.Context(), testTime)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]string{"userCode": device.UserCode})
	var login access.Login
	response := authRequest(t, server, "POST", "/auth/login", `{"id":"alice","password":"correct horse battery"}`, map[string]string{"Origin": testOrigin})
	if response.Code != 200 {
		t.Fatalf("login: %d %s", response.Code, response.Body)
	}
	cookie := response.Result().Cookies()[0].String()
	if err := json.Unmarshal(response.Body.Bytes(), &login); err != nil {
		t.Fatal(err)
	}
	for _, headers := range []map[string]string{
		{"Cookie": cookie, "Origin": testOrigin},
		{"Cookie": cookie, "Origin": "https://foreign.example", "X-CSRF-Token": login.CSRF},
		operatorHeaders(),
	} {
		response = authRequest(t, server, "POST", "/auth/cli/approve", string(body), headers)
		if response.Code != 403 {
			t.Fatalf("unsafe approval: %d %s", response.Code, response.Body)
		}
	}
	response = authRequest(t, server, "POST", "/auth/cli/approve", string(body), map[string]string{"Cookie": cookie, "Origin": testOrigin, "X-CSRF-Token": login.CSRF})
	if response.Code != 204 {
		t.Fatalf("approval: %d %s", response.Code, response.Body)
	}
	// Store exchange avoids another public request in the same peer's five-request burst.
	grant, err := identities.ExchangeDevice(t.Context(), device.DeviceCode, testTime)
	if err != nil {
		t.Fatal(err)
	}
	refresh, _ := json.Marshal(map[string]string{"refreshToken": grant.Token})
	response = authRequest(t, server, "POST", "/auth/cli/refresh", string(refresh), nil)
	if response.Code != 200 || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("refresh: %d %s", response.Code, response.Body)
	}
	var tokens access.CLILogin
	if err := json.Unmarshal(response.Body.Bytes(), &tokens); err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"Authorization": "Bearer " + tokens.AccessToken}
	response = authRequest(t, server, "GET", "/auth/me", "", headers)
	if response.Code != 200 {
		t.Fatalf("identity: %d %s", response.Code, response.Body)
	}
	var caller access.Caller
	if err := json.Unmarshal(response.Body.Bytes(), &caller); err != nil {
		t.Fatal(err)
	}
	if caller.ID != "alice" || caller.Proof != access.ByCLIToken {
		t.Fatalf("caller=%+v", caller)
	}
	response = authRequest(t, server, "POST", "/iam/users/intruder", `{"roles":["operator"],"password":"correct horse battery"}`, headers)
	if response.Code != 403 {
		t.Fatalf("role escalation: %d %s", response.Code, response.Body)
	}
	response = authRequest(t, server, "GET", "/jobRuns/attempt/manifest", "", headers)
	if response.Code != 403 {
		t.Fatalf("CLI token accepted as worker: %d", response.Code)
	}
	response = authRequest(t, server, "DELETE", "/auth/sessions/"+caller.Session, "", headers)
	if response.Code != 204 {
		t.Fatalf("logout: %d %s", response.Code, response.Body)
	}
	for _, path := range []string{"/auth/me", "/runs"} {
		if r := authRequest(t, server, "GET", path, "", headers); r.Code != 403 {
			t.Fatalf("revoked access: %d %s", r.Code, r.Body)
		}
	}
	response = authRequest(t, server, "POST", "/auth/cli/refresh", string(refresh), nil)
	if response.Code != 403 {
		t.Fatalf("revoked refresh: %d %s", response.Code, response.Body)
	}
}
