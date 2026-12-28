//go:build integration

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type cacheTransport func(*http.Request) (*http.Response, error)

func (f cacheTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func cacheTestHost(t *testing.T, answer func(*http.Request) *http.Response) *host {
	t.Helper()
	return &host{server: "https://project.test", execution: "job-1", token: "token", idleTimeout: time.Second, client: &http.Client{Transport: cacheTransport(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer token" {
			t.Error("missing authorization")
		}
		return answer(r), nil
	})}}
}

func TestCachePushThenPullRoundTrip(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("source", 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("source/file", []byte("cached content"), 0644); err != nil {
		t.Fatal(err)
	}
	var pushed bytes.Buffer
	var pushes, pulls int
	h := cacheTestHost(t, func(r *http.Request) *http.Response {
		if r.URL.Path != "/api/v1/jobRuns/job-1/cache/lockfile-hash" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		switch r.Method {
		case http.MethodPut:
			pushes++
			data, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatal(err)
			}
			pushed = *bytes.NewBuffer(data)
			return jsonResponse(204, "")
		case http.MethodGet:
			pulls++
			return jsonResponse(200, pushed.String())
		}
		t.Fatalf("unexpected method: %s", r.Method)
		return nil
	})
	if err := cacheCommand(t.Context(), h, []string{"push", "lockfile-hash", "--archive", "source"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if pushes != 1 || pushed.Len() == 0 {
		t.Fatalf("push did not reach the server: pushes=%d bytes=%d", pushes, pushed.Len())
	}
	var out bytes.Buffer
	if err := cacheCommand(t.Context(), h, []string{"pull", "lockfile-hash", "--archive", "destination"}, &out); err != nil {
		t.Fatal(err)
	}
	if pulls != 1 {
		t.Fatalf("pull did not reach the server: %d", pulls)
	}
	if out.Len() != 0 {
		t.Fatalf("unexpected output on a hit: %q", out.String())
	}
	content, err := os.ReadFile("destination/file")
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "cached content" {
		t.Fatalf("extracted content = %q", content)
	}
}

func TestCachePullMissIsCleanNotAnError(t *testing.T) {
	t.Chdir(t.TempDir())
	h := cacheTestHost(t, func(r *http.Request) *http.Response {
		return jsonResponse(404, `{"errorCode":"not-found","message":"cache entry not found"}`)
	})
	var out bytes.Buffer
	if err := cacheCommand(t.Context(), h, []string{"pull", "never-pushed", "--archive", "destination"}, &out); err != nil {
		t.Fatalf("miss reported as an error: %v", err)
	}
	if !strings.Contains(out.String(), "miss") {
		t.Fatalf("miss not reported: %q", out.String())
	}
	if _, err := os.Stat("destination"); err == nil {
		t.Fatal("miss must not create the destination")
	}
}

func TestCacheCommandFlagValidation(t *testing.T) {
	h := cacheTestHost(t, func(r *http.Request) *http.Response { t.Fatalf("unexpected request: %s", r.URL); return nil })
	for _, args := range [][]string{
		{"push", "key"},                               // missing --archive
		{"pull", "key"},                               // missing --archive
		{"push", "--archive", "source"},               // missing key
		{"push", "one", "two", "--archive", "source"}, // too many positional args
		{"copy", "key", "--archive", "source"},        // unknown verb
	} {
		if err := cacheCommand(t.Context(), h, args, io.Discard); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}

func TestCacheMissBodyIdleTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	client, err := newHost(environment{server: server.URL, token: "token", execution: "job"})
	if err != nil {
		t.Fatal(err)
	}
	client.idleTimeout = 25 * time.Millisecond
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	request, err := client.newRequest(ctx, http.MethodGet, "cache/missing", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.sendMissable(request)
	if err != nil || response != nil {
		t.Fatalf("cache miss: response=%v error=%v", response, err)
	}
	if ctx.Err() != nil {
		t.Fatal("cache miss waited for the caller deadline instead of its body idle timeout")
	}
}

func TestCachePushExcludesTemporaryArchiveInsideSource(t *testing.T) {
	source := t.TempDir()
	t.Setenv("TMPDIR", source)
	if err := os.WriteFile(filepath.Join(source, "file"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	client := cacheTestHost(t, func(r *http.Request) *http.Response {
		compressed, err := gzip.NewReader(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		defer compressed.Close()
		members := tar.NewReader(compressed)
		var names []string
		for {
			member, err := members.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			names = append(names, member.Name)
		}
		if len(names) != 1 || names[0] != "file" {
			t.Errorf("cache includes temporary archive: %v", names)
		}
		return jsonResponse(204, "")
	})
	if err := pushCache(t.Context(), client, "key", source); err != nil {
		t.Fatal(err)
	}
}
