package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/objects"
)

func TestInputListFiltersManifestEventClientSide(t *testing.T) {
	// list has no server-side counterpart any more: it fetches the manifest
	// once and filters one event's already-complete file list locally.
	calls := 0
	h := resourceTestHost(t, func(r *http.Request) *http.Response {
		calls++
		if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/input") {
			t.Fatal(r.URL)
		}
		return jsonResponse(200, `{"latest":"2","events":[
			{"id":"1","files":[{"key":"other/a","etag":"e1","kind":"file"}]},
			{"id":"2","files":[
				{"key":"docs/a.txt","etag":"e2","kind":"file"},
				{"key":"docs/sub/b.txt","etag":"e3","kind":"file"},
				{"key":"readme.md","etag":"e4","kind":"file"}
			]}
		]}`)
	})
	var out bytes.Buffer
	if err := resourceCommand(t.Context(), h, "input", []string{"list", "2/docs/"}, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	var page objects.Page
	if err := json.Unmarshal(out.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].Key != "docs/a.txt" {
		t.Errorf("items = %+v", page.Items)
	}
	if len(page.Prefixes) != 1 || page.Prefixes[0] != "docs/sub/" {
		t.Errorf("prefixes = %+v", page.Prefixes)
	}
	out.Reset()
	if err := resourceCommand(t.Context(), h, "input", []string{"list", "2/docs/", "--recursive"}, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	page = objects.Page{}
	if err := json.Unmarshal(out.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 || len(page.Prefixes) != 0 {
		t.Errorf("recursive items = %+v prefixes = %+v", page.Items, page.Prefixes)
	}
	if calls != 2 {
		t.Fatalf("manifest calls = %d, want 2 (one per list command, no server-side pagination)", calls)
	}
}

func TestInputListUnknownEvent(t *testing.T) {
	h := resourceTestHost(t, func(r *http.Request) *http.Response {
		return jsonResponse(200, `{"latest":"1","events":[{"id":"1","files":[]}]}`)
	})
	if err := resourceCommand(t.Context(), h, "input", []string{"list", "9/"}, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), `"9"`) {
		t.Fatalf("expected an input-not-found error naming the event, got %v", err)
	}
}

func TestInputListRejectsCursor(t *testing.T) {
	h := resourceTestHost(t, func(r *http.Request) *http.Response {
		t.Fatal("cursor rejection must not reach the network")
		return nil
	})
	if err := resourceCommand(t.Context(), h, "input", []string{"list", "1/", "--cursor", "x"}, io.Discard, io.Discard); err == nil {
		t.Fatal("accepted a pagination cursor for input list")
	}
}

func TestInputGetRejectsRecursive(t *testing.T) {
	h := resourceTestHost(t, func(r *http.Request) *http.Response {
		t.Fatal("recursive input get must not reach the network")
		return nil
	})
	if err := resourceCommand(t.Context(), h, "input", []string{"get", "1/a", "dest", "--recursive"}, io.Discard, io.Discard); err == nil {
		t.Fatal("accepted --recursive for input get")
	}
}
