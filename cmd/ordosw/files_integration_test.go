//go:build integration

package main

import (
	"bytes"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/objects/cli"
)

func TestFilesCommands(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("TMPDIR", t.TempDir())
	if err := os.WriteFile("plan.md", []byte("plan"), 0644); err != nil {
		t.Fatal(err)
	}
	client, server := serving(t, func(request call) *http.Response {
		if request.method == http.MethodGet {
			return jsonResponse(http.StatusNotFound, `{"errorCode":"NOT_FOUND","message":"no such file"}`)
		}
		return jsonResponse(http.StatusCreated, `{"outcome":"retained","file":{"key":"docs/plan.md","etag":"v1"}}`)
	})
	run := func(target cli.Target, name string, args ...string) (int, string, string) {
		var out, errs bytes.Buffer
		status := runFiles(t.Context(), client, target, name, args, strings.NewReader(""), &out, &errs)
		return status, out.String(), errs.String()
	}
	for range 2 {
		if status, out, errs := run(cli.Files, "files", "put", "plan.md", "docs/plan.md"); status != 0 || !strings.HasPrefix(out, `{"operation":"put","key":"docs/plan.md","outcome":"retained","file":{`) {
			t.Fatalf("put: exit %d, %s%s", status, out, errs)
		}
	}
	sent := server.calls()
	if got := sent[0]; got.method != http.MethodPut || got.path != "/api/v1/jobRuns/e-1/files/ZG9jcy9wbGFuLm1k" || got.token != "Bearer the-token" || got.contentType != "application/octet-stream" || got.ifNoneMatch != "*" {
		t.Errorf("first put sent %+v", got)
	}
	// A later command remembers the version the first one left.
	if got := sent[1]; got.ifMatch != `"v1"` {
		t.Errorf("second put sent %+v", got)
	}
	if status, _, errs := run(cli.Files, "files", "get", "x", "-"); status != failureExitCode || errs != "files: x: no such file\n" {
		t.Errorf("missing file: exit %d, %q", status, errs)
	}
	if status, _, errs := run(cli.Files, "files", "get", "x", "-", "--ignore-missing"); status != 0 || errs != "files: x: no such file, skipped\n" {
		t.Errorf("ignored file: exit %d, %q", status, errs)
	}
	if status, out, _ := run(cli.Knowledge, "knowledge files", "get", "--help"); status != 0 || !strings.Contains(out, "usage: ordosw knowledge files get ENTRY KEY DESTINATION | ENTRY KEY... DIRECTORY [options]") {
		t.Errorf("help: exit %d, %q", status, out)
	}
	if status, out, _ := run(cli.Resources, "resources"); status != 0 || out != "ordosw resources list [PREFIX]\nordosw resources get KEY DESTINATION | KEY... DIRECTORY\n" {
		t.Errorf("list of commands: exit %d, %q", status, out)
	}
}

func TestInputCommand(t *testing.T) {
	const items = `{"items":[
		{"id":"1","name":"opened","origin":{"kind":"hook"},"data":{"n":1},"files":[]},
		{"id":"a1","name":"findings","origin":{"kind":"output","step":"review"},"files":[{"key":"report.json"}]},
		{"id":"a2","name":"findings","origin":{"kind":"output","step":"test"},"files":[]}
	]}`
	client, _ := serving(t, func(call) *http.Response { return jsonResponse(http.StatusOK, items) })
	for _, test := range []struct{ line, want string }{
		{"", `[{"id":"1","name":"opened","origin":{"kind":"hook"},"data":{"n":1},"files":[]},{"id":"a1","name":"findings","origin":{"kind":"output","step":"review"},"files":[{"key":"report.json"}]},{"id":"a2","name":"findings","origin":{"kind":"output","step":"test"},"files":[]}]`},
		{"--last", `[{"id":"a2","name":"findings","origin":{"kind":"output","step":"test"},"files":[]}]`},
		{"--step review --name findings", `[{"id":"a1","name":"findings","origin":{"kind":"output","step":"review"},"files":[{"key":"report.json"}]}]`},
		{"--name findings --last", `[{"id":"a2","name":"findings","origin":{"kind":"output","step":"test"},"files":[]}]`},
		{"--name absent --last", `[]`},
	} {
		var out, errs bytes.Buffer
		if status := runInput(t.Context(), client, strings.Fields(test.line), &out, &errs); status != 0 || out.String() != test.want+"\n" {
			t.Errorf("input %s: exit %d, %s%s", test.line, status, out.String(), errs.String())
		}
	}
	for _, line := range []string{"list", "get a1", "get a1/ copy", "get a1/x copy --recursive"} {
		if status := runInput(t.Context(), client, strings.Fields(line), io.Discard, io.Discard); status == 0 {
			t.Errorf("accepted input %s", line)
		}
	}
}

func TestOutputAdd(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("report.json", []byte("{}"), 0644); err != nil {
		t.Fatal(err)
	}
	failures := 1
	client, server := serving(t, func(request call) *http.Response {
		if request.method == http.MethodPut {
			return jsonResponse(http.StatusCreated, `{"outcome":"retained","file":{"key":"report.json","size":2,"etag":"v1"}}`)
		}
		if failures--; failures >= 0 {
			return jsonResponse(http.StatusServiceUnavailable, `{}`)
		}
		return jsonResponse(http.StatusOK, `{"outcome":"retained"}`)
	})
	var out, errs bytes.Buffer
	if status := runOutput(t.Context(), client, []string{"add", "findings", "--data-json", `{"count": 3}`, "--file", "report.json"}, &out, &errs); status != 0 {
		t.Fatalf("exit %d: %s", status, errs.String())
	}
	sent := server.calls()
	// The files go first, under the item's ID, and adding the item is retried.
	if len(sent) != 3 || sent[0].method != http.MethodPut || sent[1].body != sent[2].body {
		t.Fatalf("sent %+v", sent)
	}
	id := strings.Split(strings.TrimPrefix(sent[0].path, "/api/v1/jobRuns/e-1/outputs/"), "/")[0]
	if want := `{"id":"` + id + `","name":"findings","data":{"count":3}}`; len(id) != 32 || sent[1].body != want {
		t.Errorf("added %s, want %s", sent[1].body, want)
	}
	if want := `{"id":"` + id + `","name":"findings","outcome":"retained","files":[{"key":"report.json","size":2}]}` + "\n"; out.String() != want {
		t.Errorf("printed %s, want %s", out.String(), want)
	}

	for _, args := range [][]string{
		{"add"}, {"add", "a", "b"}, {"add", ""}, {"add", "a", "--data", "x", "--data-json", "1"}, {"add", "a", "--data-json", "{"}, {"add", "a", "--data-json", ""}, {"add", "a", "--data", "", "--data-json", "1"}, {"add", "a", "--file", "absent"}, {"put", "a", "b"},
	} {
		if status := runOutput(t.Context(), client, args, io.Discard, io.Discard); status == 0 {
			t.Errorf("accepted output %v", args)
		}
	}
	if got := len(server.calls()); got != 3 {
		t.Errorf("sent %d requests for refused arguments", got-3)
	}
}

func TestOutputText(t *testing.T) {
	client, server := serving(t, func(call) *http.Response { return jsonResponse(http.StatusOK, `{"outcome":"unretained"}`) })
	var out bytes.Buffer
	if status := runOutput(t.Context(), client, []string{"add", "note", "--data", "3"}, &out, io.Discard); status != 0 {
		t.Fatalf("exit %d", status)
	}
	if body := server.calls()[0].body; !strings.HasSuffix(body, `"name":"note","data":"3"}`) || !strings.Contains(out.String(), `"outcome":"unretained"`) {
		t.Errorf("sent %s, printed %s", body, out.String())
	}
}

func TestEmptyOutputText(t *testing.T) {
	client, server := serving(t, func(call) *http.Response { return jsonResponse(http.StatusOK, `{"outcome":"retained"}`) })
	if status := runOutput(t.Context(), client, []string{"add", "note", "--data", ""}, io.Discard, io.Discard); status != 0 || !strings.Contains(server.calls()[0].body, `"data":""`) {
		t.Fatalf("empty text lost: %v", server.calls())
	}
}

func TestPathSegmentsAreEscaped(t *testing.T) {
	if got := escaped([]string{"contexts", "a/b", "k:rename"}); got != "contexts/"+url.PathEscape("a/b")+"/k:rename" {
		t.Errorf("escaped %s", got)
	}
}
