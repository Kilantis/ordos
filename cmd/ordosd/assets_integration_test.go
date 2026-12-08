//go:build integration

package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	executionstore "code.kilantis.com/ordos/internal/execution/store"
	"code.kilantis.com/ordos/internal/objects"
)

// Shared assets are ordinary objects an operator publishes. A job reads them as
// they are when it reads them: a replacement, rename or deletion shows at
// once. What must stay fixed for a run belongs to the definitions version.
func TestAssets_WorkerReadsTheSharedCollectionAsItIs(t *testing.T) {
	s := definitionServer(t)
	name, schema, err := executionSchema()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.database.Migrate(t.Context(), name, schema); err != nil {
		t.Fatal(err)
	}
	s.executions, err = executionstore.New(s.database, executionTablePrefix)
	if err != nil {
		t.Fatal(err)
	}
	const key = "tools/bin/compile"
	route := "/api/v1/assets/objects/" + key64(key)
	publish := func(content string) {
		t.Helper()
		request := httptest.NewRequest(http.MethodPut, route+"?allowMissing=true&force=true", bytes.NewReader([]byte(content)))
		request.Header.Set("Authorization", "Bearer test-operator")
		response := httptest.NewRecorder()
		s.api.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("publish: %d %s", response.Code, response.Body.String())
		}
	}
	publish("original")

	signer, err := access.NewSigner(access.HS256, []byte("test-signing-key"))
	if err != nil {
		t.Fatal(err)
	}
	claims := resourceAttempt(t, s, "build", objects.Access{Read: objects.ReadAccess{Objects: []objects.Scope{objects.Assets}}}, nil, false)
	token, err := signer.Issue(claims, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	read := func(key string, status int, want string) {
		t.Helper()
		request := httptest.NewRequest(http.MethodGet, "/api/v1/jobRuns/"+claims.Execution+"/objects/"+key64(key)+"?scope=assets", nil)
		request.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		s.api.ServeHTTP(response, request)
		if response.Code != status || status == http.StatusOK && response.Body.String() != want {
			t.Fatalf("worker read of %s: %d %q", key, response.Code, response.Body.String())
		}
	}
	read(key, http.StatusOK, "original")

	publish("replacement")
	read(key, http.StatusOK, "replacement")

	definitionRequest(t, s, http.MethodPost, route+":rename", map[string]string{"key": "tools/bin/cc"}, http.StatusOK)
	read(key, http.StatusNotFound, "")
	read("tools/bin/cc", http.StatusOK, "replacement")

	definitionRequest(t, s, http.MethodDelete, "/api/v1/assets/objects/"+key64("tools/bin/cc")+"?force=true", nil, http.StatusNoContent)
	read("tools/bin/cc", http.StatusNotFound, "")

	var page struct {
		Items []objects.Object `json:"items"`
	}
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/assets/objects", nil, http.StatusOK), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 0 {
		t.Fatalf("emptied collection lists %+v", page.Items)
	}
}
