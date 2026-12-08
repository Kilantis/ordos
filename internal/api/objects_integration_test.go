//go:build integration

package api_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/objects"
)

func TestObjectsUploadLimitAndStreaming(t *testing.T) {
	var limit atomic.Int64
	limit.Store(8)
	var total atomic.Int64
	backend := &objectBackend{put: func(_ context.Context, a objects.Address, _ objects.Object, body io.Reader, size int64, _ objects.Condition) (objects.Object, error) {
		limit.Store(4)
		n, err := io.Copy(io.Discard, body)
		if err == nil {
			total.Add(n)
		}
		return objects.Object{Key: a.Key, ETag: "v1", Kind: "file", Size: n}, err
	}}
	server, token := resourceServer(t, backend, func(o *api.Options) { o.ArtifactLimit = limit.Load })
	live := httptest.NewServer(server)
	defer live.Close()
	for _, chunked := range []bool{false, true} {
		limit.Store(8)
		total.Store(0)
		for _, want := range []int{200, 413} {
			request, err := http.NewRequestWithContext(t.Context(), "PUT", live.URL+"/api/v1/jobRuns/e-1/objects/"+key64("file")+"?scope=run&allowMissing=true", strings.NewReader("12345678"))
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("Authorization", "Bearer "+token)
			request.Header.Set("Content-Type", "application/octet-stream")
			if chunked {
				request.ContentLength = -1
			}
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			io.Copy(io.Discard, response.Body)
			response.Body.Close()
			if response.StatusCode != want {
				t.Fatalf("chunked=%v status %d want %d", chunked, response.StatusCode, want)
			}
		}
		if total.Load() != 8 {
			t.Fatalf("published %d bytes, want one complete upload", total.Load())
		}
	}
}

type cancelResourceBody struct {
	ctx    context.Context
	closed chan struct{}
	sent   bool
}

func (b *cancelResourceBody) Read(p []byte) (int, error) {
	if !b.sent {
		b.sent = true
		p[0] = 'x'
		return 1, nil
	}
	<-b.ctx.Done()
	return 0, b.ctx.Err()
}
func (b *cancelResourceBody) Close() error { close(b.closed); return nil }
func TestObjectsDownloadCancellationClosesBody(t *testing.T) {
	opened := make(chan struct{})
	closed := make(chan struct{})
	backend := &objectBackend{open: func(ctx context.Context, _ objects.Address, _ string, _ objects.Range) (io.ReadCloser, objects.Object, error) {
		close(opened)
		return &cancelResourceBody{ctx: ctx, closed: closed}, objects.Object{ETag: "v1", Kind: "file", Size: 100000}, nil
	}}
	server, token := resourceServer(t, backend)
	live := httptest.NewServer(server)
	defer live.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, "GET", live.URL+"/api/v1/jobRuns/e-1/objects/"+key64("file")+"?scope=run", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	done := make(chan struct{})
	go func() {
		defer close(done)
		response, err := http.DefaultClient.Do(request)
		if err == nil {
			io.Copy(io.Discard, response.Body)
			response.Body.Close()
		}
	}()
	select {
	case <-opened:
	case <-time.After(3 * time.Second):
		t.Fatal("download did not reach backend")
	}
	cancel()
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("cancelled download retained the object reader")
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("cancelled request did not finish")
	}
}

func TestObjectsSymlinkLimit(t *testing.T) {
	server, token := resourceServer(t, &objectBackend{}, func(o *api.Options) { o.MaxArtifactBytes = 4; o.ArtifactLimit = nil })
	for _, chunked := range []bool{false, true} {
		request := httptest.NewRequest("PUT", "/api/v1/jobRuns/e-1/objects/"+key64("link")+"?scope=run&kind=symlink&allowMissing=true", strings.NewReader("target"))
		request.Header.Set("Authorization", "Bearer "+token)
		request.Header.Set("Content-Type", "application/octet-stream")
		if chunked {
			request.ContentLength = -1
		}
		response := httptest.NewRecorder()
		server.ServeHTTP(response, request)
		if response.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("chunked=%v symlink size limit: %d %s", chunked, response.Code, response.Body)
		}
	}
}
