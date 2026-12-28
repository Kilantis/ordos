//go:build integration

package main

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/corpus"
)

func TestCollectionCommandsRememberTheVersionTheyRead(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	var preconditions []string
	client, calls := serving(t, func(request call) *http.Response {
		preconditions = append(preconditions, request.ifMatch+request.ifNoneMatch)
		response := jsonResponse(http.StatusOK, `{"key":"notes/a","content":"text"}`)
		response.Header.Set("ETag", `"entry.4"`)
		return response
	})
	run := func(args ...string) string {
		t.Helper()
		var out, errs bytes.Buffer
		if status := runCollection(t.Context(), client, corpus.Memory, args, strings.NewReader("text"), &out, &errs); status != 0 {
			t.Fatalf("%v: %s", args, errs.String())
		}
		return out.String()
	}
	if got := run("read", "notes/a", "--content"); got != "text" {
		t.Fatalf("read printed %q", got)
	}
	run("write", "notes/a", "--summary", "A note", "--file", "-")
	run("write", "notes/b", "--summary", "Another note", "--file", "-")
	if want := []string{"", `"entry.4"`, "*"}; strings.Join(preconditions, " ") != strings.Join(want, " ") {
		t.Fatalf("preconditions: %q, want %q", preconditions, want)
	}
	if got := calls.calls()[1]; got.method != http.MethodPut || got.path != "/api/v1/jobRuns/e-1/memory/bm90ZXMvYQ" || got.token != "Bearer the-token" || got.contentType != "application/json" {
		t.Fatalf("write sent %+v", got)
	}
}

func TestCollectionCommandsReportFailures(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	client, _ := serving(t, func(call) *http.Response {
		return jsonResponse(http.StatusNotFound, `{"errorCode":"NOT_FOUND","message":"no such entry"}`)
	})
	for _, test := range []struct {
		args   []string
		status int
		want   string
	}{
		{[]string{"read", "a"}, failureExitCode, "knowledge: a: no such entry\n"},
		{[]string{"read", "a", "--ignore-missing"}, 0, "knowledge: a: no such entry, skipped\n"},
		{[]string{"list", "--zone", "z"}, failureExitCode, "knowledge: wrong arguments: flag provided but not defined: -zone\n"},
	} {
		var out, errs bytes.Buffer
		if status := runCollection(t.Context(), client, corpus.Knowledge, test.args, strings.NewReader(""), &out, &errs); status != test.status || errs.String() != test.want || out.Len() > 0 {
			t.Errorf("%v: exit %d, stderr %q, stdout %q", test.args, status, errs.String(), out.String())
		}
	}
	var out, errs bytes.Buffer
	if status := runSearch(t.Context(), client, []string{"--help"}, &out, &errs); status != 0 || !strings.Contains(out.String(), "usage: ordosw search QUERY [options]") {
		t.Errorf("search --help: exit %d, %q", status, out.String())
	}
}
