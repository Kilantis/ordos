package api_test

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
)

// cacheBackend is a fake ResourceCache backed by an in-memory map, exercising
// the HTTP layer without internal/objects/cache or internal/blobstore.
type cacheBackend struct {
	openCache func(access.Job, bool) error
	entries   map[string]string
}

func (b *cacheBackend) OpenCache(_ context.Context, job access.Job, write bool) (access.Job, error) {
	if b.openCache != nil {
		return job, b.openCache(job, write)
	}
	return job, nil
}
func (b *cacheBackend) Get(_ context.Context, key string) (io.ReadCloser, int64, bool, error) {
	content, found := b.entries[key]
	if !found {
		return nil, 0, false, nil
	}
	return io.NopCloser(strings.NewReader(content)), int64(len(content)), true, nil
}
func (b *cacheBackend) Put(_ context.Context, _ access.Job, key string, content io.Reader, _ int64, allowMissing bool) error {
	if _, found := b.entries[key]; !found && !allowMissing {
		return api.Refuse(api.NotFound, "cache entry not found")
	}
	data, err := io.ReadAll(content)
	if err != nil {
		return err
	}
	if b.entries == nil {
		b.entries = map[string]string{}
	}
	b.entries[key] = string(data)
	return nil
}

func cacheServer(t *testing.T, b *cacheBackend) (*api.Server, string) {
	t.Helper()
	server, signer := newTestServer(t, &testProject{}, func(o *api.Options) { o.Cache = b })
	token, err := signer.Issue(access.Job{Execution: "e-1"}, testTime)
	if err != nil {
		t.Fatal(err)
	}
	return server, token
}

func TestCache_PushThenPullRoundTrips(t *testing.T) {
	b := &cacheBackend{}
	server, token := cacheServer(t, b)
	put := resourceRequest(server, "PUT", "/api/v1/jobRuns/e-1/cache/lockfile-abc?allowMissing=true", token, "archive-bytes", nil)
	if put.Code != 204 {
		t.Fatalf("push status %d: %s", put.Code, put.Body)
	}
	get := resourceRequest(server, "GET", "/api/v1/jobRuns/e-1/cache/lockfile-abc", token, "", nil)
	if get.Code != 200 || get.Body.String() != "archive-bytes" {
		t.Fatalf("pull status %d body %q", get.Code, get.Body.String())
	}
}

func TestCache_PushAllowMissing(t *testing.T) {
	b := &cacheBackend{}
	server, token := cacheServer(t, b)
	if put := resourceRequest(server, "PUT", "/api/v1/jobRuns/e-1/cache/lockfile-abc", token, "archive-bytes", nil); put.Code != 404 {
		t.Fatalf("push without allowMissing: %d %s", put.Code, put.Body)
	}
	if put := resourceRequest(server, "PUT", "/api/v1/jobRuns/e-1/cache/lockfile-abc?allowMissing=true", token, "archive-bytes", nil); put.Code != 204 {
		t.Fatalf("push with allowMissing: %d %s", put.Code, put.Body)
	}
	if put := resourceRequest(server, "PUT", "/api/v1/jobRuns/e-1/cache/lockfile-abc", token, "replaced", nil); put.Code != 204 {
		t.Fatalf("push to an existing key without allowMissing: %d %s", put.Code, put.Body)
	}
}

func TestCache_PullMissIsCleanNotFound(t *testing.T) {
	b := &cacheBackend{}
	server, token := cacheServer(t, b)
	get := resourceRequest(server, "GET", "/api/v1/jobRuns/e-1/cache/missing", token, "", nil)
	if get.Code != 404 {
		t.Fatalf("status %d: %s", get.Code, get.Body)
	}
}

func TestCache_AuthorizationIsPerDirection(t *testing.T) {
	b := &cacheBackend{
		entries: map[string]string{"k": "existing"},
		openCache: func(_ access.Job, write bool) error {
			if write {
				return api.Refuse(api.Forbidden, "this job cannot write the cache")
			}
			return nil
		},
	}
	server, token := cacheServer(t, b)
	// A job without write access is refused on push...
	put := resourceRequest(server, "PUT", "/api/v1/jobRuns/e-1/cache/k", token, "data", nil)
	if put.Code != 403 {
		t.Fatalf("push status %d: %s", put.Code, put.Body)
	}
	// ...but can still pull with read access.
	get := resourceRequest(server, "GET", "/api/v1/jobRuns/e-1/cache/k", token, "", nil)
	if get.Code != 200 {
		t.Fatalf("pull status %d: %s", get.Code, get.Body)
	}
}

func TestCache_WriteSizeLimit(t *testing.T) {
	b := &cacheBackend{}
	server, signer := newTestServer(t, &testProject{}, func(o *api.Options) { o.Cache = b; o.MaxArtifactBytes = 4 })
	token, err := signer.Issue(access.Job{Execution: "e-1"}, testTime)
	if err != nil {
		t.Fatal(err)
	}
	put := resourceRequest(server, "PUT", "/api/v1/jobRuns/e-1/cache/k", token, "too many bytes", nil)
	if put.Code != 413 {
		t.Fatalf("status %d: %s", put.Code, put.Body)
	}
	if len(b.entries) != 0 {
		t.Fatal("oversized push must not publish")
	}
}

func TestCacheNestedKey(t *testing.T) {
	backend := &cacheBackend{entries: map[string]string{"go/modules": "archive"}}
	server, token := cacheServer(t, backend)
	response := resourceRequest(server, "GET", "/api/v1/jobRuns/e-1/cache/go%2Fmodules", token, "", nil)
	if response.Code != 200 || response.Body.String() != "archive" {
		t.Fatalf("nested cache key: %d %s", response.Code, response.Body)
	}
}

// resourceRequest sends raw bytes.
func resourceRequest(server http.Handler, method, path, token, body string, headers map[string]string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	request.Header.Set("Content-Type", "application/octet-stream")
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	answer := httptest.NewRecorder()
	server.ServeHTTP(answer, request)
	return answer
}

func key64(key string) string { return base64.RawURLEncoding.EncodeToString([]byte(key)) }
