package cli

import (
	"bytes"
	"context"
	"flag"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/cliargs"
)

func execute(t *testing.T, worker bool, args []string, input string, send Send) (string, error) {
	t.Helper()
	flags := flag.NewFlagSet("knowledge", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	command, err := New(args[0], worker, flags)
	if err != nil {
		return "", err
	}
	positional, err := cliargs.Parse(flags, args[1:])
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	err = command.Execute(t.Context(), positional, send, strings.NewReader(input), &out)
	return out.String(), err
}

func TestPublicationRetainsSuppliedETag(t *testing.T) {
	// PUT sends the supplied ETag directly to the scope/key address.
	calls := 0
	send := func(_ context.Context, method string, path []string, _ url.Values, body []byte, etag string) (*http.Response, error) {
		calls++
		if method != "PUT" || len(path) != 2 || path[0] != "knowledge" || path[1] != "bm90ZXM" || etag != `"original"` || !strings.Contains(string(body), `"content":"notes"`) {
			t.Fatalf("replacement: %s %v %s %s", method, path, etag, body)
		}
		return &http.Response{Body: io.NopCloser(strings.NewReader(`{"changed":true}`))}, nil
	}
	_, err := execute(t, true, []string{"put", "--scope", "element", "--key", "notes", "--file", "-", "--etag", `"original"`}, "notes", send)
	if err != nil || calls != 1 {
		t.Fatalf("calls=%d: %v", calls, err)
	}
}

func TestKnowledgeCommandRejectsUnsafeInputsBeforeSending(t *testing.T) {
	send := func(context.Context, string, []string, url.Values, []byte, string) (*http.Response, error) {
		t.Fatal("unexpected request")
		return nil, nil
	}
	for _, args := range [][]string{
		{"put", "--scope", "element", "--key", "notes", "--file", "-"},
		{"put", "--scope", "element", "--key", "notes", "--file", "-", "--create", "--etag", "old"},
		{"stat"},
		{"put", "--entry-file", "-", "--create", "--title", "override"},
		{"delete", "--scope", "element"},
		{"exclude", "--scope", "element", "--key", "notes"},
	} {
		if _, err := execute(t, true, args, "{}", send); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	for _, input := range []string{
		"title: a\ntitle: b\n",
		"unknown: value\n",
		"title: &t override\nlanguage: *t\n",
		"mediaType: text/plain\n---\nmediaType: text/plain\n",
		`{"scope":{"kind":"element","type":"intent","id":"another"},"key":"notes","mediaType":"text/plain","content":"x"}`,
	} {
		if _, err := execute(t, true, []string{"put", "--scope", "element", "--key", "notes", "--entry-file", "-", "--create"}, input, send); err == nil {
			t.Fatalf("accepted %q", input)
		}
	}
}

func TestGetAssemblesMultiplePages(t *testing.T) {
	// Continuation requests must keep the first page's revision.
	calls := 0
	send := func(_ context.Context, method string, path []string, query url.Values, _ []byte, _ string) (*http.Response, error) {
		calls++
		if method != "GET" || strings.Join(path, "/") != "knowledge/ZG9j" {
			t.Fatalf("request: %s %v", method, path)
		}
		if calls == 1 {
			return &http.Response{Header: http.Header{"Etag": {`"revision-two"`}}, Body: io.NopCloser(strings.NewReader(`{"id":"doc","revision":2,"content":{"id":"doc","revision":2,"offset":0,"content":"new","totalBytes":6,"nextOffset":3}}`))}, nil
		}
		if query.Get("revision") != "2" || query.Get("offset") != "3" {
			t.Fatalf("continuation request: %v", query)
		}
		return &http.Response{Body: io.NopCloser(strings.NewReader(`{"id":"doc","revision":2,"content":{"id":"doc","revision":2,"offset":3,"content":"est","totalBytes":6}}`))}, nil
	}
	out, err := execute(t, true, []string{"get", "--scope", "element", "--key", "doc"}, "", send)
	if err != nil || calls != 2 || !strings.Contains(out, `"content":"newest"`) || !strings.Contains(out, `"etag":"\"revision-two\""`) {
		t.Fatalf("multi-page get: out=%q calls=%d err=%v", out, calls, err)
	}
}

func TestGetRejectsInconsistentContinuationPage(t *testing.T) {
	calls := 0
	send := func(_ context.Context, method string, path []string, _ url.Values, _ []byte, _ string) (*http.Response, error) {
		calls++
		if method != "GET" || strings.Join(path, "/") != "knowledge/ZG9j" {
			t.Fatalf("request: %s %v", method, path)
		}
		// Always answers the first page, even for the continuation request:
		// offset/revision mismatch must be rejected, not silently reassembled.
		return &http.Response{Body: io.NopCloser(strings.NewReader(`{"id":"doc","revision":2,"content":{"id":"doc","revision":2,"offset":0,"content":"new","totalBytes":6,"nextOffset":3}}`))}, nil
	}
	out, err := execute(t, true, []string{"get", "--scope", "element", "--key", "doc"}, "", send)
	if err == nil || out != "" || calls != 2 {
		t.Fatalf("inconsistent continuation: out=%q calls=%d err=%v", out, calls, err)
	}
}

func TestPassageCommandKeepsCitation(t *testing.T) {
	calls := 0
	send := func(_ context.Context, method string, path []string, query url.Values, _ []byte, _ string) (*http.Response, error) {
		calls++
		if method != "GET" || strings.Join(path, "/") != "knowledge/ZG9j/passages/2.6" || query.Get("revision") != "7" {
			t.Fatalf("passage request: %s %v %v", method, path, query)
		}
		return &http.Response{Body: io.NopCloser(strings.NewReader(`{"id":"doc","revision":7,"offset":2,"content":"🌍","totalBytes":20}`))}, nil
	}
	if _, err := execute(t, true, []string{"get", "--scope", "element", "--key", "doc", "--passage", "2.6"}, "", send); err == nil || calls != 0 {
		t.Fatal("passage read without revision")
	}
	out, err := execute(t, true, []string{"get", "--scope", "element", "--key", "doc", "--passage", "2.6", "--revision", "7"}, "", send)
	if err != nil || calls != 1 || !strings.Contains(out, "🌍") {
		t.Fatalf("passage command: %q %v", out, err)
	}
}

// TestSourceFlagsReachThePublication guards the one metadata difference from
// memories: a knowledge entry carries the source it was copied from.
func TestSourceFlagsReachThePublication(t *testing.T) {
	var sent string
	send := func(_ context.Context, _ string, _ []string, _ url.Values, body []byte, _ string) (*http.Response, error) {
		sent = string(body)
		return &http.Response{Body: io.NopCloser(strings.NewReader(`{}`))}, nil
	}
	args := []string{"put", "--scope", "element", "--key", "notes", "--file", "-", "--create",
		"--source", "handbook", "--source-id", "ch1", "--source-url", "https://example.test/ch1", "--source-version", "3"}
	if _, err := execute(t, true, args, "notes", send); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"name":"handbook"`, `"id":"ch1"`, `"url":"https://example.test/ch1"`, `"version":"3"`} {
		if !strings.Contains(sent, want) {
			t.Fatalf("published body %s lacks %s", sent, want)
		}
	}
}

func TestGetRejectsBrokenPagesAndCitations(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		passage    bool
	}{
		{"wrong revision", `{"id":"entry","revision":2,"content":{"id":"entry","revision":2,"offset":0,"content":"data","totalBytes":4}}`, false},
		{"stationary cursor", `{"id":"entry","revision":7,"content":{"id":"entry","revision":7,"offset":0,"content":"","totalBytes":4,"nextOffset":0}}`, false},
		{"skipped bytes", `{"id":"entry","revision":7,"content":{"id":"entry","revision":7,"offset":0,"content":"ab","totalBytes":4,"nextOffset":3}}`, false},
		{"wrong passage revision", `{"id":"entry","revision":2,"offset":0,"content":"data","totalBytes":4}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			send := func(context.Context, string, []string, url.Values, []byte, string) (*http.Response, error) {
				calls++
				if calls > 1 {
					t.Fatal("invalid first page triggered another request")
				}
				return &http.Response{Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			}
			args := []string{"get", "--scope", "element", "--key", "entry", "--revision", "7"}
			if tc.passage {
				args = append(args, "--passage", "0.4")
			}
			out, err := execute(t, true, args, "", send)
			if err == nil || out != "" {
				t.Fatalf("output=%q error=%v", out, err)
			}
		})
	}
}

func TestGetContentByteLimits(t *testing.T) {
	for _, maxBytes := range []string{"1", "3", "9223372036854775806"} {
		t.Run(maxBytes, func(t *testing.T) {
			send := func(_ context.Context, _ string, _ []string, query url.Values, _ []byte, _ string) (*http.Response, error) {
				limit, err := strconv.Atoi(query.Get("limit"))
				if err != nil || limit < 4 {
					t.Fatalf("invalid server page limit: %q", query.Get("limit"))
				}
				return &http.Response{Body: io.NopCloser(strings.NewReader(`{"id":"entry","revision":1,"content":{"id":"entry","revision":1,"offset":0,"content":"x","totalBytes":1}}`))}, nil
			}
			out, err := execute(t, true, []string{"get", "--scope", "element", "--key", "entry", "--max-bytes", maxBytes}, "", send)
			if err != nil || !strings.Contains(out, `"content":"x"`) {
				t.Fatalf("output=%q error=%v", out, err)
			}
		})
	}
}
