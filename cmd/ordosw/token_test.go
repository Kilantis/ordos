//go:build integration

package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/worker"
)

func TestHost_RefreshesExpiredEnvironmentTokenAndSerializesRenewal(t *testing.T) {
	var renewals atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/jobRuns/attempt/token" {
			var request struct {
				RefreshToken string `json:"refreshToken"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.RefreshToken != "refresh-secret" {
				t.Errorf("refresh credential missing: %v", err)
				w.WriteHeader(http.StatusForbidden)
				return
			}
			if r.Header.Get("Authorization") != "" {
				t.Error("refresh relied on expired token")
			}
			renewals.Add(1)
			_ = json.NewEncoder(w).Encode(protocol.JobToken{Token: "fresh-access", ExpiresAt: time.Now().Add(15 * time.Minute)})
			return
		}
		if r.Header.Get("Authorization") != "Bearer fresh-access" {
			t.Errorf("access credential = %q", r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_ = json.NewEncoder(w).Encode(protocol.Job{})
	}))
	defer server.Close()
	client, err := newHost(environment{server: server.URL, execution: "attempt", token: "expired-environment", refreshToken: "refresh-secret"})
	if err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			if _, err := client.Manifest(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	if got := renewals.Load(); got != 1 {
		t.Fatalf("concurrent renewals = %d, want 1", got)
	}
	client.credentialMu.Lock()
	client.tokenExpiry = time.Now().Add(30 * time.Second)
	client.credentialMu.Unlock()
	if err := client.Act(t.Context(), protocol.Action{Name: "next"}); err != nil {
		t.Fatal(err)
	}
	if got := renewals.Load(); got != 2 {
		t.Fatalf("near-expiry renewals = %d, want 2", got)
	}
	if client.token != "expired-environment" {
		t.Fatal("changed credential inherited by commands; masking would miss it")
	}
}

func TestHost_RefusalMasksRenewalCredentialsBeforeManifest(t *testing.T) {
	const secret = "refresh-value-never-log"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("proxy refused " + secret))
	}))
	defer server.Close()
	client, hostErr := newHost(environment{server: server.URL, execution: "attempt", token: "old-access", refreshToken: secret})
	if hostErr != nil {
		t.Fatal(hostErr)
	}
	_, err := client.Manifest(t.Context())
	if err == nil || strings.Contains(err.Error(), secret) || !errors.Is(err, worker.ErrPermanentRejection) {
		t.Fatalf("renewal refusal leaked a credential or lost classification: %v", err)
	}
}
