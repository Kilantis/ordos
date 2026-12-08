//go:build integration

package main

import (
	"encoding/base64"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func assetRoute(key string) string {
	return "/api/v1/assets/objects/" + base64.RawURLEncoding.EncodeToString([]byte(key))
}

func TestAssetPut_UsesFilenameOrExplicitKey(t *testing.T) {
	file := filepath.Join(t.TempDir(), "compile")
	if err := os.WriteFile(file, []byte("binary"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"", "tools/compile"} {
		args := []string{"assets", "put", file}
		want := "compile"
		if key != "" {
			args = append(args, "--key", key)
			want = key
		}
		transport, _, err := callOrdos(t, []answer{{status: 404, body: `{"errorCode":"NOT_FOUND"}`}, {status: http.StatusOK, body: `{}`}}, args...)
		if err != nil {
			t.Fatal(err)
		}
		request := transport.requests[1]
		if request.Method != http.MethodPut || request.URL.Path != assetRoute(want) {
			t.Fatalf("put %q addressed %s %s", want, request.Method, request.URL.Path)
		}
		if !request.URL.Query().Has("allowMissing") {
			t.Errorf("put %q must allow creating the key", want)
		}
		if request.ContentLength != int64(len("binary")) || transport.bodies[1] != "binary" {
			t.Errorf("put %q sent %d bytes %q", want, request.ContentLength, transport.bodies[0])
		}
	}
}

func TestAssetPut_RequiresAnUnambiguousTarget(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{
		{"assets", "put", "-"},
		{"assets", "put", dir, "--key", "tools/compile"},
		{"assets", "put", dir},
		{"assets", "put", filepath.Join(dir, "absent")},
	} {
		transport, _, err := callOrdos(t, nil, args...)
		if err == nil || len(transport.requests) != 0 {
			t.Errorf("arguments %v: requests=%d, error=%v", args, len(transport.requests), err)
		}
	}
}

func TestAssetUploadsPreserveExecutableBits(t *testing.T) {
	for _, command := range []string{"put", "sync"} {
		for _, mode := range []os.FileMode{0600, 0700, 0751} {
			t.Run(command+"/"+mode.String(), func(t *testing.T) {
				dir := t.TempDir()
				file := writeDraftFile(t, dir, "tool", "#!/bin/sh\nexit 0\n")
				if err := os.Chmod(file, mode); err != nil {
					t.Fatal(err)
				}
				source := file
				if command == "sync" {
					source = dir
				}
				transport, _, err := callOrdos(t, []answer{
					{status: 404, body: `{"errorCode":"NOT_FOUND"}`},
					{status: 200, body: `{}`},
				}, "assets", command, source)
				if err != nil {
					t.Fatal(err)
				}
				got := transport.requests[1].URL.Query().Get("mode")
				if got == "" {
					got = "420" // The object API defaults to 0644.
				}
				want := strconv.FormatUint(uint64(0644|mode&0111), 10)
				if got != want {
					t.Fatalf("uploaded mode = %q, want %q", got, want)
				}
			})
		}
	}
}

func TestAssetSync_PublishesTheTreeUnderThePrefix(t *testing.T) {
	dir := t.TempDir()
	writeDraftFile(t, dir, "notes.md", "notes")
	if err := os.Mkdir(filepath.Join(dir, "bin"), 0700); err != nil {
		t.Fatal(err)
	}
	writeDraftFile(t, filepath.Join(dir, "bin"), "compile", "binary")
	transport, _, err := callOrdos(t, []answer{
		{status: 404, body: `{"errorCode":"NOT_FOUND"}`}, {status: http.StatusOK, body: `{}`},
		{status: 404, body: `{"errorCode":"NOT_FOUND"}`}, {status: http.StatusOK, body: `{}`},
	}, "assets", "sync", dir, "--prefix", "tools/")
	if err != nil {
		t.Fatal(err)
	}
	if len(transport.requests) != 4 {
		t.Fatalf("requests=%d, want metadata and upload per file", len(transport.requests))
	}
	for i, key := range []string{"tools/bin/compile", "tools/notes.md"} {
		if got := transport.requests[2*i+1].URL.Path; got != assetRoute(key) {
			t.Errorf("publication %d addressed %s, want %s", i, got, key)
		}
	}
}

func TestAssetSync_ReplaceListsAllPagesThenUploadsBeforeDeleting(t *testing.T) {
	dir := t.TempDir()
	writeDraftFile(t, dir, "keep", "new content")
	transport, _, err := callOrdos(t, []answer{
		{status: 200, body: `{"items":[{"key":"tools/keep"},{"key":"tools/old"}],"next":"page-two"}`},
		{status: 200, body: `{"items":[{"key":"tools/other"}]}`},
		{status: 200, body: `{"etag":"previous"}`},
		{status: 200, body: `{}`},
		{status: 204, body: ``}, {status: 204, body: ``},
	}, "assets", "sync", dir, "--prefix", "tools/", "--replace")
	if err != nil {
		t.Fatal(err)
	}
	if len(transport.requests) != 6 {
		t.Fatalf("requests=%d, want 6", len(transport.requests))
	}
	for i, want := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/assets/objects"},
		{http.MethodGet, "/api/v1/assets/objects"},
		{http.MethodGet, assetRoute("tools/keep") + "/metadata"},
		{http.MethodPut, assetRoute("tools/keep")},
		{http.MethodDelete, assetRoute("tools/old")},
		{http.MethodDelete, assetRoute("tools/other")},
	} {
		request := transport.requests[i]
		if request.Method != want.method || request.URL.Path != want.path {
			t.Errorf("request %d = %s %s, want %+v", i, request.Method, request.URL, want)
		}
	}
	if got := transport.requests[0].URL.Query().Get("prefix"); got != "tools/" {
		t.Errorf("listing prefix=%q", got)
	}
	if got := transport.requests[1].URL.Query().Get("cursor"); got != "page-two" {
		t.Errorf("second cursor=%q", got)
	}
}

func TestAssetSync_UploadFailurePreventsDeletion(t *testing.T) {
	dir := t.TempDir()
	writeDraftFile(t, dir, "a", "first")
	writeDraftFile(t, dir, "b", "second")
	transport, _, err := callOrdos(t, []answer{
		{status: 200, body: `{"items":[{"key":"old"}]}`},
		{status: 404, body: `{"errorCode":"NOT_FOUND"}`},
		{status: 200, body: `{}`},
		{status: 404, body: `{"errorCode":"NOT_FOUND"}`},
		{status: 500, body: `{"errorCode":"INTERNAL","message":"upload failed"}`},
	}, "assets", "sync", dir, "--replace")
	if err == nil || !strings.Contains(err.Error(), "after 1 successful uploads") || len(transport.requests) != 5 {
		t.Fatalf("failed sync: requests=%d error=%v", len(transport.requests), err)
	}
	for _, request := range transport.requests {
		if request.Method == http.MethodDelete {
			t.Fatal("deleted after upload failure")
		}
	}
}

func TestAssetSync_EmptyReplacementDeletesListedKeys(t *testing.T) {
	transport, _, err := callOrdos(t, []answer{
		{status: 200, body: `{"items":[{"key":"old"}]}`}, {status: 204, body: ``},
	}, "assets", "sync", t.TempDir(), "--replace")
	if err != nil || len(transport.requests) != 2 || transport.requests[1].Method != http.MethodDelete {
		t.Fatalf("empty replacement: requests=%+v error=%v", transport.requests, err)
	}
	transport, _, err = callOrdos(t, nil, "assets", "sync", t.TempDir())
	if err != nil || len(transport.requests) != 0 {
		t.Fatalf("empty additive sync changed resources: %v", err)
	}
}

func TestAssetDownload_AtomicallyWritesDestination(t *testing.T) {
	file := filepath.Join(t.TempDir(), "compile")
	if err := os.WriteFile(file, []byte("previous"), 0600); err != nil {
		t.Fatal(err)
	}
	_, _, err := callOrdos(t, []answer{{status: http.StatusOK, body: "content"}}, "assets", "download", "tools/compile", "--output", file)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil || string(data) != "content" {
		t.Fatalf("download=%s %v", data, err)
	}
	_, _, err = callOrdos(t, []answer{{status: http.StatusNotFound, body: `{"errorCode":"NOT_FOUND","message":"missing"}`}}, "assets", "download", "missing", "--output", file)
	if err == nil {
		t.Fatal("missing download accepted")
	}
	data, _ = os.ReadFile(file)
	if string(data) != "content" {
		t.Fatal("failed download changed destination")
	}
}

func TestAssetDelete_ForcesTheRemovalOfOneKey(t *testing.T) {
	transport, _, err := callOrdos(t, []answer{{status: 204, body: ``}}, "assets", "delete", "tools/compile")
	if err != nil {
		t.Fatal(err)
	}
	request := transport.requests[0]
	if request.Method != http.MethodDelete || request.URL.Path != assetRoute("tools/compile") || request.URL.Query().Get("force") != "true" {
		t.Fatalf("delete = %s %s", request.Method, request.URL)
	}
}

func TestAssetRename_SendsTheDestinationRaw(t *testing.T) {
	transport, _, err := callOrdos(t, []answer{{status: 200, body: `{"key":"tools/cc"}`}}, "assets", "rename", "tools/compile", "tools/cc")
	if err != nil {
		t.Fatal(err)
	}
	request := transport.requests[0]
	if request.Method != http.MethodPost || request.URL.Path != assetRoute("tools/compile")+":rename" {
		t.Fatalf("rename = %s %s", request.Method, request.URL)
	}
	if !strings.Contains(transport.bodies[0], `"key":"tools/cc"`) {
		t.Fatalf("rename body=%s", transport.bodies[0])
	}
}

func TestAssetRead_IncludesLabels(t *testing.T) {
	transport, out, err := callOrdos(t, []answer{{status: 200, body: `{"key":"tools/run","metadata":{"description":"Build tool"},"target":"runner"}`}}, "assets", "read", "tools/run")
	if err != nil {
		t.Fatal(err)
	}
	request := transport.requests[0]
	if request.Method != http.MethodGet || request.URL.Path != assetRoute("tools/run")+"/metadata" || !strings.Contains(out, "Build tool") || !strings.Contains(out, "runner") {
		t.Fatalf("request = %s %s, output = %s", request.Method, request.URL, out)
	}
}

func TestAssetPutPreservesConcurrentChange(t *testing.T) {
	file := writeDraftFile(t, t.TempDir(), "tool", "replacement")
	transport, _, err := callOrdos(t, []answer{
		{status: 200, body: `{"etag":"original"}`},
		{status: 412, body: `{"errorCode":"REVISION_CONFLICT","message":"changed"}`},
	}, "assets", "put", file)
	if err == nil || len(transport.requests) != 2 {
		t.Fatalf("requests=%d, err=%v", len(transport.requests), err)
	}
	request := transport.requests[1]
	if request.Header.Get("If-Match") != `"original"` || request.URL.Query().Get("force") != "" {
		t.Fatalf("request=%+v", request)
	}
}
