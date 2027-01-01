//go:build integration

package ordoscli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"golang.org/x/crypto/bcrypt"
)

func TestServiceCredentialFileSignsExchangeAndCachesJWT(t *testing.T) {
	credentials, publicPEM, err := access.GenerateServiceCredentials("builder", "local")
	if err != nil {
		t.Fatal(err)
	}
	public, err := access.ParseServicePublicKey(publicPEM)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "credentials.json")
	data, _ := json.Marshal(credentials)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	var server *httptest.Server
	exchanges, reads := 0, 0
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/token":
			exchanges++
			if r.Header.Get("Authorization") != "" {
				t.Error("assertion exchange sent bearer")
			}
			var in struct {
				Assertion string `json:"assertion"`
			}
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Error(err)
			}
			claims, err := access.VerifyServiceAssertion(in.Assertion, server.URL, public, time.Now())
			if err != nil || claims.Subject != "builder" {
				t.Errorf("claims=%v err=%v", claims, err)
			}
			json.NewEncoder(w).Encode(map[string]any{"accessToken": "short.signed.jwt", "expires": time.Now().Add(5 * time.Minute)})
		case "/api/v1/definitions/workflows":
			reads++
			if r.Header.Get("Authorization") != "Bearer short.signed.jwt" {
				t.Error("missing exchanged token")
			}
			io.WriteString(w, `{"items":[]}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	c := &client{server: server.URL, web: server.Client()}
	var out, bad bytes.Buffer
	for range 2 {
		if err := run(t.Context(), c, []string{"workflow", "list", "--credentials", path}, &out, &bad); err != nil {
			t.Fatal(err)
		}
	}
	if exchanges != 1 || reads != 2 {
		t.Fatalf("exchanges=%d reads=%d", exchanges, reads)
	}
	if strings.Contains(out.String(), "PRIVATE KEY") {
		t.Fatal("private key written to output")
	}
}

func TestPasswordHashReadsStdin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "password")
	const password = "a sufficiently long password"
	if err := os.WriteFile(path, []byte(password+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	previous := os.Stdin
	os.Stdin = file
	defer func() { os.Stdin = previous }()
	var out, bad bytes.Buffer
	if err := run(t.Context(), &client{}, []string{"password", "hash"}, &out, &bad); err != nil {
		t.Fatal(err)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(strings.TrimSpace(out.String())), []byte(password)); err != nil {
		t.Fatalf("generated hash cannot verify original password: %v", err)
	}
}

func TestGenerateServiceKeyWritesPrivateFile(t *testing.T) {
	var uploaded string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/iam/serviceAccounts/builder/keys" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		data, _ := io.ReadAll(r.Body)
		uploaded = string(data)
		if strings.TrimSpace(uploaded) != `{"mode":"generate"}` {
			t.Errorf("body=%s", uploaded)
		}
		credentials, _, err := access.GenerateServiceCredentials("builder", "generated-id")
		if err != nil {
			t.Error(err)
			http.Error(w, "generate credentials", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]any{"credentials": credentials})
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "private.json")
	c := &client{server: server.URL, web: server.Client(), token: "administrator"}
	var out, bad bytes.Buffer
	args := []string{"service-account", "key", "generate", "builder", "--output", path}
	if err := run(t.Context(), c, args, &out, &bad); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("private permissions=%v", info.Mode())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("PRIVATE KEY")) || strings.Contains(uploaded, "PRIVATE KEY") {
		t.Fatal("private/public boundary failed")
	}
	before := uploaded
	uploaded = ""
	if err := run(t.Context(), c, args, &out, &bad); err == nil {
		t.Fatal("existing private file overwritten")
	}
	if uploaded != "" {
		t.Fatal("existing file caused remote key rotation")
	}
	if before == "" {
		t.Fatal("public key never registered")
	}
}

func TestRegisterServiceKeyRejectsOversizeFileBeforeUpload(t *testing.T) {
	_, public, err := access.GenerateServiceCredentials("builder", "local")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "public.pem")
	if err := os.WriteFile(path, []byte(public+strings.Repeat(" ", 4097)+"other content"), 0600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("uploaded a truncated key file")
	}))
	defer server.Close()
	c := &client{server: server.URL, web: server.Client()}
	if err := run(t.Context(), c, []string{"service-account", "key", "register", "builder", "--file", path}, io.Discard, io.Discard); err == nil {
		t.Fatal("accepted oversized key file")
	}
}
