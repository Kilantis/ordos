package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/configuration"
)

func (f *testProject) Get(ctx context.Context) (configuration.Settings, error) {
	if f.runtimeSettings != nil {
		return f.runtimeSettings.Get(ctx)
	}
	return configuration.Defaults(), nil
}
func (f *testProject) Patch(ctx context.Context, p configuration.Patch) (configuration.Settings, error) {
	if f.runtimeSettings != nil {
		return f.runtimeSettings.Patch(ctx, p)
	}
	return p.Apply(configuration.Defaults())
}

type runtimeSettings struct {
	mu     sync.Mutex
	values configuration.Settings
	writes int
}

func (s *runtimeSettings) Get(context.Context) (configuration.Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.values, nil
}
func (s *runtimeSettings) Patch(_ context.Context, p configuration.Patch) (configuration.Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, err := p.Apply(s.values)
	if err != nil {
		return configuration.Settings{}, err
	}
	s.values = next
	s.writes++
	return next, nil
}

func settingsRequest(server http.Handler, method, body, token string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, "/api/v1/settings", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	return response
}

func TestSettings_MergeAndInvalidPatch(t *testing.T) {
	backend := &runtimeSettings{values: configuration.Defaults()}
	f := &testProject{authenticated: true, roles: []access.Role{access.RoleOperator}, runtimeSettings: backend}
	server, _ := newTestServer(t, f)
	response := settingsRequest(server, http.MethodPatch, `{"maxConcurrentJobs":7,"logFlushInterval":"5s","limits":{"job":"2m"}}`, "the-key")
	if response.Code != http.StatusOK {
		t.Fatalf("patch: %d %s", response.Code, response.Body.String())
	}
	var written configuration.Settings
	if err := json.Unmarshal(response.Body.Bytes(), &written); err != nil {
		t.Fatal(err)
	}
	if written.LogFlushInterval.AsDuration().String() != "5s" || written.MaxConcurrentJobs != 7 || written.ArtifactMaxMiB != 64 || written.Limits.Job.AsDuration().String() != "2m0s" {
		t.Fatalf("effective values missing: %+v", written)
	}
	for _, body := range []string{`{"logFlushInterval":"0s"}`, `{"logFlushInterval":"-1s"}`, `{"cleanupTimeout":"1s","maxConcurrentJobs":9}`, `{"unknown":true}`, `{"limits":{"unrecognized":"2m"}}`} {
		rejected := settingsRequest(server, http.MethodPatch, body, "the-key")
		if rejected.Code < 400 || rejected.Code >= 500 {
			t.Fatalf("invalid patch status %d: %s", rejected.Code, rejected.Body.String())
		}
		current, _ := backend.Get(t.Context())
		if !reflect.DeepEqual(current, written) {
			t.Fatalf("invalid patch changed settings: %+v", current)
		}
	}
	// Separate field updates use their latest stored base, not an earlier GET.
	var updates sync.WaitGroup
	for _, body := range []string{`{"maxConcurrentJobs":11}`, `{"artifactMaxMiB":128}`} {
		updates.Go(func() {
			response := settingsRequest(server, http.MethodPatch, body, "the-key")
			if response.Code != http.StatusOK {
				t.Errorf("concurrent patch: %d", response.Code)
			}
		})
	}
	updates.Wait()
	response = settingsRequest(server, http.MethodGet, "", "the-key")
	if response.Code != http.StatusOK {
		t.Fatal(response.Body.String())
	}
	var current configuration.Settings
	if err := json.Unmarshal(response.Body.Bytes(), &current); err != nil {
		t.Fatal(err)
	}
	if current.MaxConcurrentJobs != 11 || current.ArtifactMaxMiB != 128 {
		t.Fatalf("lost independent update: %+v", current)
	}
}

func TestSettings_OperatorWriteAndWorkerExclusion(t *testing.T) {
	backend := &runtimeSettings{values: configuration.Defaults()}
	f := &testProject{runtimeSettings: backend}
	server, signer := newTestServer(t, f)
	token, err := signer.Issue(access.Job{Execution: "job"}, testTime)
	if err != nil {
		t.Fatal(err)
	}
	for _, credential := range []string{"", token} {
		for _, method := range []string{http.MethodGet, http.MethodPatch} {
			if response := settingsRequest(server, method, `{"maxConcurrentJobs":9}`, credential); response.Code != http.StatusForbidden {
				t.Fatalf("unauthorized %s: %d", method, response.Code)
			}
		}
	}
	f.authenticated = true
	for _, role := range []access.Role{access.RoleViewer, access.RoleUser} {
		f.roles = []access.Role{role}
		if response := settingsRequest(server, http.MethodGet, "", "the-key"); response.Code != http.StatusOK {
			t.Fatalf("%s read: %d", role, response.Code)
		}
		if response := settingsRequest(server, http.MethodPatch, `{"maxConcurrentJobs":9}`, "the-key"); response.Code != http.StatusForbidden {
			t.Fatalf("%s write: %d", role, response.Code)
		}
	}
	if backend.writes != 0 {
		t.Fatal("unauthorized mutation reached settings")
	}
}
