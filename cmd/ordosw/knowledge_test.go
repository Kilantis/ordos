package main

import (
	"bytes"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestMemoryCommands(t *testing.T) {
	for _, tc := range []struct {
		name        string
		args        []string
		input, body string
	}{
		{"list", []string{"list", "--scope", "element"}, "", ""},
		{"search", []string{"search", "topic"}, "", `"query":"topic"`},
		{"stat", []string{"stat", "--id", "mem"}, "", `"id":"mem"`},
		{"put", []string{"put", "--scope", "element", "--key", "notes", "--file", "-", "--etag", `"rev"`}, "notes", `"content":"notes"`},
		{"create", []string{"put", "--scope", "element", "--key", "notes", "--file", "-", "--create"}, "notes", `"content":"notes"`},
		{"memory file", []string{"put", "--scope", "element", "--key", "notes", "--memory-file", "-", "--create"}, `{"mediaType":"text/plain","content":"notes"}`, `"content":"notes"`},
		{"memory file replacement", []string{"put", "--scope", "element", "--key", "notes", "--memory-file", "-", "--etag", `"rev"`}, `{"mediaType":"text/plain","content":"notes"}`, `"content":"notes"`},
		{"delete", []string{"delete", "--scope", "element", "--key", "notes", "--etag", `"rev"`}, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, calls := serving(t, func(request call) *http.Response {
				if !strings.Contains(request.path, "/memories") {
					t.Fatalf("resource family: %s", request.path)
				}
				if tc.body != "" && !strings.Contains(request.body, tc.body) {
					t.Fatalf("body: %s", request.body)
				}
				return jsonResponse(http.StatusOK, `{}`)
			})
			var out, errs bytes.Buffer
			if code := runMemories(t.Context(), client, tc.args, strings.NewReader(tc.input), &out, &errs); code != 0 {
				t.Fatal(errs.String())
			}
			if len(calls.calls()) != 1 {
				t.Fatalf("requests: %+v", calls.calls())
			}
		})
	}
}

func TestKnowledgeCommands(t *testing.T) {
	for _, tc := range []struct {
		name        string
		args        []string
		input, body string
	}{
		{"list", []string{"list", "--scope", "element"}, "", ""},
		{"search", []string{"search", "topic"}, "", `"query":"topic"`},
		{"put", []string{"put", "--scope", "element", "--key", "doc", "--file", "-", "--etag", `"rev"`}, "notes", `"content":"notes"`},
		{"knowledge entry file", []string{"put", "--scope", "element", "--key", "doc", "--entry-file", "-", "--create"},
			`{"mediaType":"text/plain","source":{"name":"handbook","id":"ch1"},"content":"notes"}`, `"name":"handbook"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, calls := serving(t, func(request call) *http.Response {
				if !strings.Contains(request.path, "/knowledge") {
					t.Fatalf("resource family: %s", request.path)
				}
				if tc.body != "" && !strings.Contains(request.body, tc.body) {
					t.Fatalf("body: %s", request.body)
				}
				return jsonResponse(http.StatusOK, `{}`)
			})
			var out, errs bytes.Buffer
			if code := runKnowledge(t.Context(), client, tc.args, strings.NewReader(tc.input), &out, &errs); code != 0 {
				t.Fatal(errs.String())
			}
			if len(calls.calls()) != 1 {
				t.Fatalf("requests: %+v", calls.calls())
			}
		})
	}
}

func TestMemoryCommandQueriesScope(t *testing.T) {
	// Worker routes carry the scope kind in the query.
	client, calls := serving(t, func(request call) *http.Response { return jsonResponse(http.StatusOK, `{}`) })
	var out, errs bytes.Buffer
	if code := runMemories(t.Context(), client, []string{"list", "--scope", "element"}, strings.NewReader(""), &out, &errs); code != 0 {
		t.Fatal(errs.String())
	}
	recorded := calls.calls()
	if len(recorded) != 1 {
		t.Fatalf("requests: %+v", recorded)
	}
	query, _ := url.ParseQuery(recorded[0].query)
	if query.Get("scope") != "element" {
		t.Fatalf("scope query: %v", recorded[0].query)
	}
}

func TestResourceCommandsRejectUnknownFlags(t *testing.T) {
	// Neither command family has a zone: the collection is the command.
	for _, tc := range []struct {
		run  func(*host, []string, *bytes.Buffer, *bytes.Buffer) int
		args []string
	}{
		{func(c *host, a []string, o, e *bytes.Buffer) int {
			return runMemories(t.Context(), c, a, strings.NewReader(""), o, e)
		}, []string{"list", "--zone", "memory", "--scope", "element"}},
		{func(c *host, a []string, o, e *bytes.Buffer) int {
			return runKnowledge(t.Context(), c, a, strings.NewReader(""), o, e)
		}, []string{"list", "--zone", "knowledge", "--scope", "element"}},
	} {
		client, calls := serving(t, func(request call) *http.Response { t.Fatal("unexpected request"); return nil })
		var out, errs bytes.Buffer
		if code := tc.run(client, tc.args, &out, &errs); code == 0 || len(calls.calls()) != 0 {
			t.Fatalf("accepted %v: %s", tc.args, errs.String())
		}
	}
}

func TestCorpusGetMissingEntry(t *testing.T) {
	type runner func(*host, []string, *bytes.Buffer, *bytes.Buffer) int
	knowledge := func(c *host, a []string, o, e *bytes.Buffer) int {
		return runKnowledge(t.Context(), c, a, strings.NewReader(""), o, e)
	}
	memory := func(c *host, a []string, o, e *bytes.Buffer) int {
		return runMemories(t.Context(), c, a, strings.NewReader(""), o, e)
	}
	for _, tc := range []struct {
		name    string
		run     runner
		args    []string
		refusal string
		want    string
	}{
		{"knowledge", knowledge, []string{"get", "--scope", "element", "--key", "notes"},
			`{"errorCode":"KNOWLEDGE_ENTRY_NOT_FOUND","message":"knowledge entry not found"}`,
			"knowledge: element/notes: knowledge entry not found"},
		{"memory", memory, []string{"get", "--scope", "element", "--key", "notes/summary"},
			`{"errorCode":"MEMORY_NOT_FOUND","message":"memory not found"}`,
			"memory: element/notes/summary: memory not found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := serving(t, func(call) *http.Response { return jsonResponse(http.StatusNotFound, tc.refusal) })
			var out, errs bytes.Buffer
			if code := tc.run(client, tc.args, &out, &errs); code != failureExitCode || errs.String() != tc.want+"\n" {
				t.Fatalf("without --ignore-missing: exit %d, stderr %q", code, errs.String())
			}
			errs.Reset()
			if code := tc.run(client, append(tc.args, "--ignore-missing"), &out, &errs); code != 0 || errs.String() != tc.want+", skipped\n" {
				t.Fatalf("with --ignore-missing: exit %d, stderr %q", code, errs.String())
			}
			if out.Len() != 0 {
				t.Fatalf("stdout = %q, want nothing", out.String())
			}

			refused, _ := serving(t, func(call) *http.Response {
				return jsonResponse(http.StatusForbidden, `{"errorCode":"FORBIDDEN","message":"access denied"}`)
			})
			errs.Reset()
			if code := tc.run(refused, append(tc.args, "--ignore-missing"), &out, &errs); code != failureExitCode || !strings.Contains(errs.String(), "access denied") {
				t.Fatalf("refusal with --ignore-missing: exit %d, stderr %q", code, errs.String())
			}
		})
	}
}
