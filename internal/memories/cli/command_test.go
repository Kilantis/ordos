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
	flags := flag.NewFlagSet("memories", flag.ContinueOnError)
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
	calls := 0
	send := func(_ context.Context, method string, path []string, _ url.Values, body []byte, etag string) (*http.Response, error) {
		calls++
		if method != "PUT" || len(path) != 2 || path[0] != "memories" || path[1] != "bm90ZXM" || etag != `"original"` || !strings.Contains(string(body), `"content":"notes"`) {
			t.Fatalf("replacement: %s %v %s %s", method, path, etag, body)
		}
		return &http.Response{Body: io.NopCloser(strings.NewReader(`{"changed":true}`))}, nil
	}
	_, err := execute(t, true, []string{"put", "--scope", "element", "--key", "notes", "--file", "-", "--etag", `"original"`}, "notes", send)
	if err != nil || calls != 1 {
		t.Fatalf("calls=%d: %v", calls, err)
	}
}

func TestMemoryCommandRejectsUnsafeInputsBeforeSending(t *testing.T) {
	send := func(context.Context, string, []string, url.Values, []byte, string) (*http.Response, error) {
		t.Fatal("unexpected request")
		return nil, nil
	}
	for _, args := range [][]string{
		{"put", "--scope", "element", "--key", "notes", "--file", "-"},
		{"put", "--scope", "element", "--key", "notes", "--file", "-", "--create", "--etag", "old"},
		{"stat"},
		{"put", "--memory-file", "-", "--create", "--title", "override"},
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
		// A memory has no source: naming one is an unknown field, not a hint.
		`{"source":{"name":"handbook","id":"ch1"},"mediaType":"text/plain","content":"x"}`,
	} {
		if _, err := execute(t, true, []string{"put", "--scope", "element", "--key", "notes", "--memory-file", "-", "--create"}, input, send); err == nil {
			t.Fatalf("accepted %q", input)
		}
	}
}

// TestNoSourceFlags states the structural difference from knowledge entries: there is
// no source to name on the command line either.
func TestNoSourceFlags(t *testing.T) {
	send := func(context.Context, string, []string, url.Values, []byte, string) (*http.Response, error) {
		t.Fatal("unexpected request")
		return nil, nil
	}
	for _, name := range []string{"--source", "--source-id", "--source-url", "--source-version"} {
		args := []string{"put", "--scope", "element", "--key", "notes", "--file", "-", "--create", name, "value"}
		if _, err := execute(t, true, args, "notes", send); err == nil {
			t.Fatalf("accepted %s", name)
		}
	}
	for _, args := range [][]string{
		{"list", "--scope", "element", "--source", "handbook"},
		{"search", "topic", "--source", "handbook"},
	} {
		if _, err := execute(t, true, args, "", send); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestGetAssemblesMultiplePages(t *testing.T) {
	calls := 0
	send := func(_ context.Context, method string, path []string, query url.Values, _ []byte, _ string) (*http.Response, error) {
		calls++
		if method != "GET" || strings.Join(path, "/") != "memories/bm90ZXM" {
			t.Fatalf("request: %s %v", method, path)
		}
		if calls == 1 {
			return &http.Response{Header: http.Header{"Etag": {`"mem:2"`}}, Body: io.NopCloser(strings.NewReader(`{"id":"mem","revision":2,"content":{"id":"mem","revision":2,"offset":0,"content":"new","totalBytes":6,"nextOffset":3}}`))}, nil
		}
		if query.Get("revision") != "2" || query.Get("offset") != "3" {
			t.Fatalf("continuation request: %v", query)
		}
		return &http.Response{Body: io.NopCloser(strings.NewReader(`{"id":"mem","revision":2,"content":{"id":"mem","revision":2,"offset":3,"content":"est","totalBytes":6}}`))}, nil
	}
	out, err := execute(t, true, []string{"get", "--scope", "element", "--key", "notes"}, "", send)
	if err != nil || calls != 2 || !strings.Contains(out, `"content":"newest"`) || !strings.Contains(out, `"etag":"\"mem:2\""`) {
		t.Fatalf("multi-page get: out=%q calls=%d err=%v", out, calls, err)
	}
}

func TestPassageCommandKeepsCitation(t *testing.T) {
	calls := 0
	send := func(_ context.Context, method string, path []string, query url.Values, _ []byte, _ string) (*http.Response, error) {
		calls++
		if method != "GET" || strings.Join(path, "/") != "memories/bm90ZXM/passages/2.6" || query.Get("revision") != "7" {
			t.Fatalf("passage request: %s %v %v", method, path, query)
		}
		return &http.Response{Body: io.NopCloser(strings.NewReader(`{"id":"mem","revision":7,"offset":2,"content":"🌍","totalBytes":20}`))}, nil
	}
	if _, err := execute(t, true, []string{"get", "--scope", "element", "--key", "notes", "--passage", "2.6"}, "", send); err == nil || calls != 0 {
		t.Fatal("passage read without revision")
	}
	out, err := execute(t, true, []string{"get", "--scope", "element", "--key", "notes", "--passage", "2.6", "--revision", "7"}, "", send)
	if err != nil || calls != 1 || !strings.Contains(out, "🌍") {
		t.Fatalf("passage command: %q %v", out, err)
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

// A worker names another element with both its type and ID, under the element
// scope; the server decides whether the job reads that element.
func TestWorkerNamesAnotherElement(t *testing.T) {
	var got url.Values
	send := func(_ context.Context, method string, path []string, query url.Values, _ []byte, _ string) (*http.Response, error) {
		if method != "GET" || path[0] != "memories" {
			t.Fatalf("request: %s %v", method, path)
		}
		got = query
		return &http.Response{Body: io.NopCloser(strings.NewReader(`{"items":[]}`))}, nil
	}
	if _, err := execute(t, true, []string{"list", "--scope", "element", "--element-type", "intent", "--element-id", "rooms-12"}, "", send); err != nil {
		t.Fatal(err)
	}
	if got.Get("scope") != "element" || got.Get("elementType") != "intent" || got.Get("elementId") != "rooms-12" {
		t.Fatalf("query: %v", got)
	}
	refuse := func(context.Context, string, []string, url.Values, []byte, string) (*http.Response, error) {
		t.Fatal("unexpected request")
		return nil, nil
	}
	for _, args := range [][]string{
		{"list", "--scope", "project", "--element-type", "intent", "--element-id", "rooms-12"},
		{"list", "--scope", "element", "--element-type", "intent"},
		{"get", "--scope", "element", "--element-id", "rooms-12", "--key", "notes"},
		{"search", "--scope", "project", "--element-type", "intent", "--element-id", "rooms-12", "query"},
	} {
		if _, err := execute(t, true, args, "", refuse); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestElementsCommand(t *testing.T) {
	var got url.Values
	send := func(_ context.Context, method string, path []string, query url.Values, _ []byte, _ string) (*http.Response, error) {
		if method != "GET" || len(path) != 1 || path[0] != "memories:elements" {
			t.Fatalf("request: %s %v", method, path)
		}
		got = query
		return &http.Response{Body: io.NopCloser(strings.NewReader(`{"items":[]}`))}, nil
	}
	if _, err := execute(t, true, []string{"elements", "--type", "intent", "--updated-after", "2026-12-20T08:00:00Z", "--limit", "10", "--cursor", "next"}, "", send); err != nil {
		t.Fatal(err)
	}
	if got.Get("type") != "intent" || got.Get("updatedAfter") != "2026-12-20T08:00:00Z" || got.Get("limit") != "10" || got.Get("cursor") != "next" {
		t.Fatalf("query: %v", got)
	}
	refuse := func(context.Context, string, []string, url.Values, []byte, string) (*http.Response, error) {
		t.Fatal("unexpected request")
		return nil, nil
	}
	for _, args := range [][]string{{"elements"}, {"elements", "--type", "intent", "--updated-after", "yesterday"}} {
		if _, err := execute(t, true, args, "", refuse); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	if _, err := execute(t, false, []string{"elements", "--type", "intent"}, "", refuse); err == nil {
		t.Fatal("an operator ran a job command")
	}
}
