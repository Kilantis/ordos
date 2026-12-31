//go:build integration

package ordoscli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecretsPutPreservesFileAndNeverPrintsValue(t *testing.T) {
	const value = "multiline secret\nwith trailing newline\n"
	file := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(file, []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		if r.Method != http.MethodPut || r.URL.Path != "/api/v1/secrets/deploy" {
			t.Errorf("request=%s %s", r.Method, r.URL.Path)
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body["value"] != value {
			t.Errorf("value=%q", body["value"])
		}
		w.WriteHeader(204)
	}))
	defer server.Close()
	var out, bad bytes.Buffer
	if err := run(t.Context(), &client{server: server.URL, web: server.Client()}, []string{"secrets", "put", "deploy", "--file", file}, &out, &bad); err != nil {
		t.Fatal(err)
	}
	if !called || out.Len() != 0 || strings.Contains(bad.String(), value) {
		t.Fatalf("called=%v output=%q errors=%q", called, out.String(), bad.String())
	}
}

func TestSigningKeyCommandsDoNotAcceptPrivateValue(t *testing.T) {
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.RequestURI())
		if r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"id":"new-key","active":true}`))
		} else {
			w.WriteHeader(204)
		}
	}))
	defer server.Close()
	c := &client{server: server.URL, web: server.Client()}
	var out, bad bytes.Buffer
	for _, args := range [][]string{{"signing-keys", "rotate"}, {"signing-keys", "delete", "old-key", "--force"}} {
		if err := run(t.Context(), c, args, &out, &bad); err != nil {
			t.Fatal(err)
		}
	}
	if len(requests) != 2 || requests[0] != "POST /api/v1/signingKeys:rotate" || requests[1] != "DELETE /api/v1/signingKeys/old-key?force=true" {
		t.Fatalf("requests=%v", requests)
	}
}

func TestParameterCommandsSendValuesAndRefuseMalformedArguments(t *testing.T) {
	file := filepath.Join(t.TempDir(), "region")
	if err := os.WriteFile(file, []byte("eu-west\nsecond line\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.RequestURI())
		if r.Method == http.MethodPut {
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if body["value"] != "eu-west\nsecond line\n" {
				t.Errorf("value=%q", body["value"])
			}
			w.WriteHeader(204)
			return
		}
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"name":"region","value":"eu-west"}`))
			return
		}
		w.WriteHeader(204)
	}))
	defer server.Close()
	c := &client{server: server.URL, web: server.Client()}
	var out, bad bytes.Buffer
	for _, args := range [][]string{
		{"parameters", "put", "region", "--file", file},
		{"parameters", "get", "region"},
		{"parameters", "list", "--name", "reg", "--prefix", "re", "--limit", "10"},
		{"parameters", "delete", "region", "--etag", "dq1x"},
	} {
		if err := run(t.Context(), c, args, &out, &bad); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	want := []string{
		"PUT /api/v1/parameters/region?allowMissing=true",
		"GET /api/v1/parameters/region",
		"GET /api/v1/parameters?after=&limit=10&name=reg&prefix=re",
		"DELETE /api/v1/parameters/region",
	}
	if strings.Join(requests, "|") != strings.Join(want, "|") {
		t.Fatalf("requests=%v", requests)
	}
	if !strings.Contains(out.String(), "eu-west") {
		t.Fatalf("value withheld from the reader: %q", out.String())
	}
	for _, args := range [][]string{
		{"parameters", "put", "region"},
		{"parameters", "get"},
		{"parameters", "delete"},
		{"parameters", "get", "region", "extra"},
	} {
		if err := run(t.Context(), c, args, &out, &bad); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}
