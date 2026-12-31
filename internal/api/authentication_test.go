//go:build integration

package api_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	authstore "code.kilantis.com/ordos/internal/access/store"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/audit"
	"code.kilantis.com/ordos/internal/db"
	_ "code.kilantis.com/ordos/internal/db/driver"
)

func authenticationAPI(t *testing.T) (*api.Server, *authstore.Store) {
	t.Helper()
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	name, files, err := authstore.Schema("test_")
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(t.Context(), name, files); err != nil {
		t.Fatal(err)
	}
	identities, err := authstore.New(database, "test_")
	if err != nil {
		t.Fatal(err)
	}
	server, _ := newTestServer(t, &testProject{authentication: identities, authenticated: true, roles: []access.Role{access.RoleOperator}})
	return server, identities
}

// saveIdentity creates an enabled account with its roles.
func saveIdentity(t *testing.T, identities *authstore.Store, identity access.Identity, password string) {
	t.Helper()
	identity.Enabled = true
	if err := identities.CreateIdentity(t.Context(), identity, password); err != nil {
		t.Fatal(err)
	}
	principal := access.AccountPrincipal(identity.Kind, identity.ID)
	binding := access.Binding{Principal: principal, Roles: identity.Roles}
	edit := access.BindingEdit{Add: []access.Binding{binding}, Condition: access.BindingCondition{AllowMissing: true}}
	if err := identities.EditBindingSet(t.Context(), access.BindingScope{Principal: principal}, edit, access.Caller{Roles: access.Everywhere(access.RoleOperator)}); err != nil {
		t.Fatal(err)
	}
}

func TestAuthenticationBrowserSessionCSRFAndRenewal(t *testing.T) {
	server, identities := authenticationAPI(t)
	saveIdentity(t, identities, access.Identity{ID: "alice", Kind: "user", Roles: access.Everywhere(access.RoleOperator)}, "correct horse battery")
	body := `{"id":"alice","password":"correct horse battery"}`
	if response := authRequest(t, server, http.MethodPost, "/auth/login", body, nil); response.Code != 403 {
		t.Fatalf("missing origin login=%d %s", response.Code, response.Body)
	}
	response := authRequest(t, server, http.MethodPost, "/auth/login", body, map[string]string{"Origin": testOrigin})
	if response.Code != 200 {
		t.Fatalf("login=%d %s", response.Code, response.Body)
	}
	cookies := response.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("cookies=%v", cookies)
	}
	cookie := cookies[0]
	if !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Domain != "" || cookie.Path != "/" {
		t.Fatalf("unsafe cookie=%+v", cookie)
	}
	if response.Header().Get("Cache-Control") != "no-store" || strings.Contains(response.Body.String(), cookie.Value) {
		t.Fatalf("session credential exposed/cached: %s", response.Body)
	}
	var login access.Login
	if err := json.Unmarshal(response.Body.Bytes(), &login); err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"Cookie": cookie.String(), "Origin": testOrigin}
	for _, csrf := range []string{"", "wrong"} {
		headers["X-CSRF-Token"] = csrf
		response = authRequest(t, server, http.MethodPost, "/auth/renew", "", headers)
		if response.Code != 403 {
			t.Fatalf("invalid CSRF renew=%d %s", response.Code, response.Body)
		}
	}
	headers["X-CSRF-Token"] = login.CSRF
	headers["Origin"] = "https://elsewhere.example"
	response = authRequest(t, server, http.MethodPost, "/auth/renew", "", headers)
	if response.Code != 403 {
		t.Fatalf("wrong origin renew=%d", response.Code)
	}
	headers["Origin"] = testOrigin
	response = authRequest(t, server, http.MethodGet, "/auth/me", "", headers)
	if response.Code != 200 || !strings.Contains(response.Body.String(), login.CSRF) {
		t.Fatalf("recover csrf=%d %s", response.Code, response.Body)
	}
	var current api.Principal
	if err := json.Unmarshal(response.Body.Bytes(), &current); err != nil || !slices.Equal(current.Permissions, access.Permissions()) {
		t.Fatalf("effective permissions: %+v %v", current, err)
	}
	response = authRequest(t, server, http.MethodPost, "/auth/renew", "", headers)
	if response.Code != 200 {
		t.Fatalf("renew=%d %s", response.Code, response.Body)
	}
	if response.Result().Cookies()[0].Value == cookie.Value {
		t.Fatal("renewal retained cookie")
	}
	if response := authRequest(t, server, http.MethodGet, "/auth/me", "", headers); response.Code != 403 {
		t.Fatalf("old cookie retained=%d", response.Code)
	}
}

func TestAuthenticationServiceJWTAndKeyRevocation(t *testing.T) {
	server, identities := authenticationAPI(t)
	headers := operatorHeaders()
	response := authRequest(t, server, http.MethodPost, "/iam/serviceAccounts/builder", `{}`, headers)
	if response.Code != 204 {
		t.Fatalf("create=%d %s", response.Code, response.Body)
	}
	items := []access.Binding{{Principal: "sa:builder", Roles: access.Everywhere(access.RoleUser)}}
	if err := identities.EditBindingSet(t.Context(), access.BindingScope{Principal: "sa:builder"}, access.BindingEdit{Replace: &items, Condition: access.BindingCondition{CreateOnly: true, AllowMissing: true}}, access.Caller{Roles: access.Everywhere(access.RoleOperator)}); err != nil {
		t.Fatal(err)
	}
	response = authRequest(t, server, http.MethodPost, "/iam/serviceAccounts/builder/keys", `{"mode":"generate"}`, headers)
	if response.Code != http.StatusCreated {
		t.Fatalf("generate: %d %s", response.Code, response.Body)
	}
	if response.Header().Get("Cache-Control") != "no-store" || response.Header().Get("Location") == "" {
		t.Fatal("missing creation headers")
	}
	var created struct {
		Credentials access.ServiceCredentials `json:"credentials"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	credentials := created.Credentials
	account, err := identities.GetIdentity(t.Context(), "builder", "service")
	if err != nil {
		t.Fatal(err)
	}
	if credentials.PublicID == "" || credentials.PublicID != account.PublicID ||
		!strings.HasSuffix(credentials.JWKSURL, "/iam/serviceAccounts/"+account.PublicID+"/jwks.json") {
		t.Fatalf("missing public discovery identity: publicId=%q jwksURL=%q", credentials.PublicID, credentials.JWKSURL)
	}
	response = authRequest(t, server, http.MethodGet, response.Header().Get("Location")[len("/api/v1"):], "", headers)
	if response.Code != http.StatusOK || strings.Contains(response.Body.String(), "PRIVATE KEY") {
		t.Fatalf("read key: %d %s", response.Code, response.Body)
	}
	assertion, err := credentials.Assertion(testOrigin, testTime)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]string{"assertion": assertion})
	response = authRequest(t, server, http.MethodPost, "/auth/token", string(body), nil)
	if response.Code != 200 {
		t.Fatalf("exchange=%d %s", response.Code, response.Body)
	}
	var result struct {
		AccessToken string `json:"accessToken"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(strings.Split(result.AccessToken, ".")) != 3 {
		t.Fatal("service access is not a JWT")
	}
	serviceHeaders := map[string]string{"Authorization": "Bearer " + result.AccessToken}
	response = authRequest(t, server, http.MethodGet, "/runs", "", serviceHeaders)
	if response.Code != 200 {
		t.Fatalf("service read=%d %s", response.Code, response.Body)
	}
	response = authRequest(t, server, http.MethodPost, "/iam/users/intruder", `{"roles":["operator"],"password":"correct horse battery"}`, serviceHeaders)
	if response.Code != 403 {
		t.Fatalf("service escalated=%d", response.Code)
	}
	response = authRequest(t, server, http.MethodGet, "/jobRuns/attempt/manifest", "", serviceHeaders)
	if response.Code != 403 {
		t.Fatalf("service token accepted as job=%d", response.Code)
	}
	response = authRequest(t, server, http.MethodGet, "/iam/serviceAccounts/builder/keys", "", headers)
	if response.Code != 200 || strings.Contains(response.Body.String(), "PRIVATE KEY") {
		t.Fatalf("key list=%d %s", response.Code, response.Body)
	}
	var listed []access.ServiceKey
	if err := json.Unmarshal(response.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 {
		t.Fatalf("listed keys=%v", listed)
	}
	if _, err := access.ParseServicePublicKey(listed[0].PublicKey); err != nil {
		t.Fatalf("GET public key cannot be reused for key registration: %v", err)
	}
	response = authRequest(t, server, http.MethodDelete, "/iam/serviceAccounts/builder/keys/"+credentials.KeyID, "", headers)
	if response.Code != 204 {
		t.Fatalf("delete=%d %s", response.Code, response.Body)
	}
	response = authRequest(t, server, http.MethodGet, "/runs", "", serviceHeaders)
	if response.Code != 403 {
		t.Fatalf("revoked key access=%d %s", response.Code, response.Body)
	}
}

func TestAuditRecordsSignIns(t *testing.T) {
	log := &auditLog{}
	_, identities := authenticationAPI(t)
	server, _ := newTestServer(t, &testProject{authentication: identities}, func(options *api.Options) { options.Audit = log })
	saveIdentity(t, identities, access.Identity{ID: "alice", Kind: "user"}, "a password for alice")
	headers := map[string]string{"Origin": testOrigin}
	if response := authRequest(t, server, http.MethodPost, "/auth/login", `{"id":"alice","password":"another password"}`, headers); response.Code != http.StatusForbidden || len(log.records) != 0 {
		t.Fatalf("refused sign-in: %d, records = %+v", response.Code, log.records)
	}
	response := authRequest(t, server, http.MethodPost, "/auth/login", `{"id":"alice","password":"a password for alice"}`, headers)
	want := audit.Record{Class: audit.Writes, Principal: "alice", Proof: "session", Operation: "login", Method: "POST", Path: "/auth/login", Status: 200}
	if got := log.take(t); response.Code != http.StatusOK || !reflect.DeepEqual(got, want) {
		t.Fatalf("sign-in: %d, record = %+v, want %+v", response.Code, got, want)
	}
}

func TestServiceKeyParentAndDisabledCreation(t *testing.T) {
	server, identities := authenticationAPI(t)
	headers := operatorHeaders()
	for _, kind := range []string{"user", "service"} {
		path, body := "/iam/users/human", `{"enabled":false,"password":"safe test password"}`
		id := "human"
		if kind == "service" {
			path, body, id = "/iam/serviceAccounts/builder", `{"enabled":false}`, "builder"
		}
		if response := authRequest(t, server, http.MethodPost, path, body, headers); response.Code != 204 {
			t.Fatalf("create disabled %s: %d %s", kind, response.Code, response.Body)
		}
		if account, err := identities.GetIdentity(t.Context(), id, kind); err != nil || account.Enabled {
			t.Errorf("created %s: %+v %v", kind, account, err)
		}
	}
	for _, id := range []string{"human", "missing"} {
		r := authRequest(t, server, http.MethodGet, "/iam/serviceAccounts/"+id+"/keys", "", headers)
		if r.Code != http.StatusNotFound {
			t.Errorf("%s keys: got %d, want 404", id, r.Code)
		}
	}
}
