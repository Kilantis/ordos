//go:build integration

package api_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
)

func TestChangeOwnPassword(t *testing.T) {
	server, identities := authenticationAPI(t)
	if err := identities.SaveIdentity(t.Context(), access.Identity{ID: "alice", Kind: "user", Roles: []access.Role{}}, "old password for alice", true); err != nil {
		t.Fatal(err)
	}
	response := authRequest(t, server, http.MethodPost, "/auth/login", `{"id":"alice","password":"old password for alice"}`, map[string]string{"Origin": testOrigin})
	if response.Code != http.StatusOK {
		t.Fatalf("login: %d %s", response.Code, response.Body)
	}
	var login access.Login
	if err := json.Unmarshal(response.Body.Bytes(), &login); err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"Cookie": response.Result().Cookies()[0].String(), "Origin": testOrigin}
	body := `{"current":"old password for alice","next":"new password for alice"}`
	response = authRequest(t, server, http.MethodPut, "/auth/password", body, headers)
	if response.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF: %d %s", response.Code, response.Body)
	}
	headers["X-CSRF-Token"] = login.CSRF
	response = authRequest(t, server, http.MethodPut, "/auth/password", `{"current":"wrong","next":"new password for alice"}`, headers)
	if response.Code != http.StatusForbidden {
		t.Fatalf("wrong password: %d %s", response.Code, response.Body)
	}
	response = authRequest(t, server, http.MethodGet, "/auth/me", "", headers)
	if response.Code != http.StatusOK {
		t.Fatalf("session after refusal: %d %s", response.Code, response.Body)
	}
	response = authRequest(t, server, http.MethodPut, "/auth/password", body, headers)
	if response.Code != http.StatusNoContent {
		t.Fatalf("change without admin roles: %d %s", response.Code, response.Body)
	}
	response = authRequest(t, server, http.MethodGet, "/auth/me", "", headers)
	if response.Code != http.StatusForbidden {
		t.Fatalf("revoked session: %d %s", response.Code, response.Body)
	}
	response = authRequest(t, server, http.MethodPost, "/auth/login", `{"id":"alice","password":"new password for alice"}`, map[string]string{"Origin": testOrigin})
	if response.Code != http.StatusOK {
		t.Fatalf("new password: %d %s", response.Code, response.Body)
	}
}

func TestSetPasswordPreservesRoles(t *testing.T) {
	server, identities := authenticationAPI(t)
	roles := []access.Role{access.RoleViewer}
	if err := identities.SaveIdentity(t.Context(), access.Identity{ID: "alice", Kind: "user", Roles: roles}, "old password for alice", true); err != nil {
		t.Fatal(err)
	}
	login, err := identities.Login(t.Context(), "alice", "old password for alice", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	sessionHeaders := map[string]string{"Cookie": "__Host-ordos-session=" + login.Token, "Origin": testOrigin}
	if response := authRequest(t, server, http.MethodGet, "/auth/me", "", sessionHeaders); response.Code != http.StatusOK {
		t.Fatalf("initial session: %d %s", response.Code, response.Body)
	}
	response := authRequest(t, server, http.MethodPatch, "/iam/users/alice", `{"roles":[],"password":"new password for alice"}`, operatorHeaders())
	if response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("password accepted by PATCH: %d %s", response.Code, response.Body)
	}
	response = authRequest(t, server, http.MethodPost, "/iam/users/alice:resetPassword", `{"password":"new password for alice"}`, operatorHeaders())
	if response.Code != http.StatusNoContent {
		t.Fatalf("set password: %d %s", response.Code, response.Body)
	}
	accounts, err := identities.ListIdentities(t.Context(), "user", "alice", "", 10)
	if err != nil || len(accounts) != 1 || len(accounts[0].Roles) != 1 || accounts[0].Roles[0] != access.RoleViewer {
		t.Fatalf("roles changed: %+v %v", accounts, err)
	}
	response = authRequest(t, server, http.MethodGet, "/auth/me", "", map[string]string{"Cookie": "__Host-ordos-session=" + login.Token, "Origin": testOrigin})
	if response.Code != http.StatusForbidden {
		t.Fatalf("old session accepted: %d", response.Code)
	}
	if _, err := identities.Login(t.Context(), "alice", "new password for alice", time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestPasswordPermissionIsSeparate(t *testing.T) {
	_, identities := authenticationAPI(t)
	for _, permission := range []access.Permission{access.IAMUsersUpdate, access.IAMUsersResetPassword} {
		t.Run(string(permission), func(t *testing.T) {
			server, _ := newTestServer(t, &testProject{authentication: identities, authenticated: true, permissions: []access.Permission{permission}})
			path, method, body := "/iam/users/missing:resetPassword", http.MethodPost, `{"password":"new password for alice"}`
			if permission == access.IAMUsersResetPassword {
				path, method, body = "/iam/users/missing", http.MethodPatch, `{"roles":[]}`
			}
			response := authRequest(t, server, method, path, body, operatorHeaders())
			if response.Code != http.StatusForbidden {
				t.Fatalf("ungranted action: %d %s", response.Code, response.Body)
			}
		})
	}
}
