//go:build integration

package api_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	authstore "code.kilantis.com/ordos/internal/access/store"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/db"
)

func TestVaultAPISecretsNeverReturnedAndPermissions(t *testing.T) {
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	name, files, err := authstore.Schema("test_")
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(t.Context(), name, files); err != nil {
		t.Fatal(err)
	}
	v, err := authstore.NewVault(database, "test_", bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if err := v.EnsureSigningKey(t.Context()); err != nil {
		t.Fatal(err)
	}
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleOperator}}
	log := &auditLog{}
	server, signer := newTestServer(t, f, func(o *api.Options) { o.Audit = log; o.Secrets = v; o.SigningKeys = v; o.Registries = v })
	headers := operatorHeaders()
	rotation := authRequest(t, server, http.MethodPost, "/signingKeys:rotate", "", headers)
	var key access.SigningKeyMetadata
	if err := json.Unmarshal(rotation.Body.Bytes(), &key); err != nil || key.ID == "" {
		t.Fatalf("rotation: %s, %v", rotation.Body, err)
	}
	if record := log.take(t); len(record.Objects) != 1 || record.Objects[0] != "/signingKeys/"+key.ID {
		t.Fatalf("rotation record: %+v", record)
	}
	const secret = "very-private-deploy-credential"
	if response := authRequest(t, server, http.MethodPut, "/secrets/deploy", `{"value":"`+secret+`"}`, headers); response.Code != 404 {
		t.Fatalf("put without allowMissing=%d %s", response.Code, response.Body)
	}
	response := authRequest(t, server, http.MethodPut, "/secrets/deploy?allowMissing=true", `{"value":"`+secret+`"}`, headers)
	if response.Code != 204 {
		t.Fatalf("put=%d %s", response.Code, response.Body)
	}
	for _, path := range []string{"/secrets", "/signingKeys"} {
		response = authRequest(t, server, http.MethodGet, path, "", headers)
		if response.Code != 200 || strings.Contains(response.Body.String(), secret) || strings.Contains(response.Body.String(), "ciphertext") {
			t.Fatalf("read %s=%d %s", path, response.Code, response.Body)
		}
	}
	if response := authRequest(t, server, http.MethodGet, "/secrets/deploy", "", headers); response.Code < 400 {
		t.Fatal("plaintext GET route exists")
	}
	v.SetSecretDeleteCheck(func(context.Context, *sql.Tx, string) error { return access.ErrSecretInUse })
	if response := authRequest(t, server, http.MethodDelete, "/secrets/deploy", "", headers); response.Code != 409 {
		t.Fatalf("referenced deletion=%d %s", response.Code, response.Body)
	}
	for _, body := range []string{`{"value":{"` + secret + `":true}}`, `{"value":""}`, `{"value":"` + strings.Repeat(secret, 3000) + `"}`} {
		response = authRequest(t, server, http.MethodPut, "/secrets/deploy", body, headers)
		if response.Code < 400 || strings.Contains(response.Body.String(), secret) {
			t.Fatalf("invalid request leaked or succeeded: %d %.200s", response.Code, response.Body.String())
		}
	}
	f.roles = []access.Role{access.RoleUser}
	if response := authRequest(t, server, http.MethodGet, "/secrets", "", headers); response.Code != 200 {
		t.Fatalf("user metadata=%d", response.Code)
	}
	for _, request := range []struct{ method, path, body string }{{http.MethodPut, "/secrets/deploy", `{"value":"changed"}`}, {http.MethodPost, "/signingKeys:rotate", ""}} {
		if response := authRequest(t, server, request.method, request.path, request.body, headers); response.Code != 403 {
			t.Fatalf("user mutation=%d", response.Code)
		}
	}
	token, err := signer.Issue(access.Job{Execution: "attempt"}, testTime)
	if err != nil {
		t.Fatal(err)
	}
	if response := authRequest(t, server, http.MethodGet, "/secrets", "", map[string]string{"Authorization": "Bearer " + token}); response.Code != 403 {
		t.Fatalf("worker read=%d", response.Code)
	}
	if strings.Contains(f.serverLog.String(), secret) {
		t.Fatal("secret reached server diagnostic")
	}
}

// A registry password is stored to be used, never read back: no route returns
// it, and the listing shows only which registries are configured.
func TestRegistryAPI_NeverReturnsThePassword(t *testing.T) {
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	name, files, err := authstore.Schema("test_")
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(t.Context(), name, files); err != nil {
		t.Fatal(err)
	}
	v, err := authstore.NewVault(database, "test_", bytes.Repeat([]byte{2}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if err := v.EnsureSigningKey(t.Context()); err != nil {
		t.Fatal(err)
	}
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleOperator}}
	server, _ := newTestServer(t, f, func(o *api.Options) { o.Secrets = v; o.SigningKeys = v; o.Registries = v })
	headers := operatorHeaders()
	const password = "private-registry-password"

	if response := authRequest(t, server, http.MethodPut, "/registries/registry.example",
		`{"username":"team","password":"`+password+`"}`, headers); response.Code != 404 {
		t.Fatalf("put without allowMissing=%d %s", response.Code, response.Body)
	}
	response := authRequest(t, server, http.MethodPut, "/registries/registry.example?allowMissing=true",
		`{"username":"team","password":"`+password+`"}`, headers)
	if response.Code != 204 {
		t.Fatalf("store the credential=%d %s", response.Code, response.Body)
	}
	response = authRequest(t, server, http.MethodGet, "/registries", "", headers)
	if response.Code != 200 || strings.Contains(response.Body.String(), password) ||
		strings.Contains(response.Body.String(), "ciphertext") {
		t.Fatalf("list registries=%d %s", response.Code, response.Body)
	}
	if !strings.Contains(response.Body.String(), "registry.example") ||
		!strings.Contains(response.Body.String(), "team") {
		t.Fatalf("the listing omits the configured registry: %s", response.Body)
	}
	if response := authRequest(t, server, http.MethodGet, "/registries/registry.example", "", headers); response.Code < 400 {
		t.Fatal("a plaintext registry read route exists")
	}
	for _, body := range []string{`{"username":"team","password":""}`, `{"username":"","password":"` + password + `"}`} {
		response = authRequest(t, server, http.MethodPut, "/registries/registry.example", body, headers)
		if response.Code < 400 || strings.Contains(response.Body.String(), password) {
			t.Fatalf("refused credential=%d %s", response.Code, response.Body)
		}
	}
	if response := authRequest(t, server, http.MethodDelete, "/registries/registry.example", "", headers); response.Code != 204 {
		t.Fatalf("delete the credential=%d %s", response.Code, response.Body)
	}
	if response := authRequest(t, server, http.MethodDelete, "/registries/registry.example", "", headers); response.Code != 404 {
		t.Fatalf("delete an unknown host=%d %s", response.Code, response.Body)
	}
}
