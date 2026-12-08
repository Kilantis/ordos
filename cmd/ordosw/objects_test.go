package main

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type resourceTransport func(*http.Request) (*http.Response, error)

func (f resourceTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func resourceTestHost(t *testing.T, answer func(*http.Request) *http.Response) *host {
	t.Helper()
	return &host{server: "https://project.test", execution: "job-1", token: "token", idleTimeout: time.Second, client: &http.Client{Transport: resourceTransport(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer token" {
			t.Error("missing authorization")
		}
		return answer(r), nil
	})}}
}
func TestResourceRequests(t *testing.T) {
	h := resourceTestHost(t, func(r *http.Request) *http.Response {
		want := "/api/v1/jobRuns/job-1/objects" + keyPath("toto/../a?b")
		if r.URL.Path != want || r.URL.Query().Get("scope") != "project" || r.URL.Query().Has("key") {
			t.Fatalf("object address changed: %s", r.URL)
		}
		if r.Header.Get("If-Match") != `"v1"` {
			t.Errorf("precondition: %v", r.Header)
		}
		return jsonResponse(200, `{}`)
	})
	c, _, err := resourceAddress(h, "objects", "project/")
	if err != nil {
		t.Fatal(err)
	}
	response, err := c.request(t.Context(), http.MethodGet, keyPath("toto/../a?b"), nil, nil, 0, "v1", false)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
}
func TestInputManifestAndScopeRejection(t *testing.T) {
	calls := 0
	h := resourceTestHost(t, func(r *http.Request) *http.Response {
		calls++
		if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/input") {
			t.Fatal(r.URL)
		}
		return jsonResponse(200, `{"latest":"event-1","events":[]}`)
	})
	var out bytes.Buffer
	if err := resourceCommand(t.Context(), h, "input", []string{"manifest"}, &out, io.Discard); err != nil || !strings.Contains(out.String(), "event-1") {
		t.Fatalf("%s %v", out.String(), err)
	}
	for _, scope := range []string{"input", "output", "other"} {
		if err := resourceCommand(t.Context(), h, "objects", []string{"list", scope}, io.Discard, io.Discard); err == nil {
			t.Errorf("accepted scope %s", scope)
		}
	}
	if calls != 1 {
		t.Fatal(calls)
	}
}
func TestForcedDeleteHasNoETag(t *testing.T) {
	h := resourceTestHost(t, func(r *http.Request) *http.Response {
		if r.Header.Get("If-Match") != "" || r.URL.Query().Get("force") != "true" {
			t.Fatal("contradictory force condition")
		}
		return jsonResponse(204, "")
	})
	c, _, _ := resourceAddress(h, "objects", "run/key")
	if err := c.remove(t.Context(), "key", "old", true); err != nil {
		t.Fatal(err)
	}
}

func TestSmallContentRejectsOversizedTarget(t *testing.T) {
	for _, size := range []int{4096, 4097} {
		h := resourceTestHost(t, func(r *http.Request) *http.Response {
			if r.Header.Get("If-Match") != `"v1"` {
				t.Fatal("symlink download is not pinned")
			}
			return contentResponse(200, "v1", "symlink", strings.Repeat("a", size), 0777)
		})
		client, _, err := resourceAddress(h, "objects", "run/link")
		if err != nil {
			t.Fatal(err)
		}
		got, err := client.smallContent(t.Context(), keyPath("link"), "v1")
		if size == 4096 && (err != nil || len(got) != size) {
			t.Fatalf("valid target: bytes=%d err=%v", len(got), err)
		}
		if size > 4096 && (err == nil || got != "") {
			t.Fatalf("oversized target: bytes=%d err=%v", len(got), err)
		}
	}
}
