package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/corpus/cli"
)

// server answers the requests of one test and keeps them.
type server struct {
	requests []cli.Request
	answer   func(cli.Request) (*http.Response, error)
}

func (s *server) send(_ context.Context, request cli.Request) (*http.Response, error) {
	s.requests = append(s.requests, request)
	if s.answer == nil {
		return reply(`{}`, ""), nil
	}
	return s.answer(request)
}

func reply(body, etag string) *http.Response {
	header := http.Header{}
	if etag != "" {
		header.Set("ETag", etag)
	}
	return &http.Response{Header: header, Body: io.NopCloser(strings.NewReader(body))}
}

type refused string

func (r refused) Error() string { return string(r) }

func code(err error) string {
	var refusal refused
	if errors.As(err, &refusal) {
		return string(refusal)
	}
	return ""
}

type versions map[string]string

func (v versions) Load(collection corpus.Collection, key string) (string, error) {
	return v[string(collection)+key], nil
}

func (v versions) Save(collection corpus.Collection, key, etag string) error {
	v[string(collection)+key] = etag
	return nil
}

type fixture struct {
	server
	caller  cli.Caller
	notices bytes.Buffer
}

func newFixture(job bool) *fixture {
	f := &fixture{}
	f.caller = cli.Caller{Send: f.send, Job: job, ErrorCode: code, Notices: &f.notices}
	if job {
		f.caller.Versions = versions{}
	}
	return f
}

// run splits line on spaces and executes it: a collection, a verb and its
// arguments.
func (f *fixture) run(t *testing.T, line, input string) (string, error) {
	t.Helper()
	words := strings.Fields(line)
	flags := flag.NewFlagSet(line, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var out bytes.Buffer
	err := f.caller.Run(t.Context(), corpus.Collection(words[0]), words[1], flags, words[2:], strings.NewReader(input), &out)
	return out.String(), err
}

func (f *fixture) last(t *testing.T) (method, path string, header http.Header) {
	t.Helper()
	if len(f.requests) == 0 {
		t.Fatal("no request")
	}
	request := f.requests[len(f.requests)-1]
	path = strings.Join(request.Path, "/")
	if len(request.Query) > 0 {
		query, err := url.QueryUnescape(request.Query.Encode())
		if err != nil {
			t.Fatal(err)
		}
		path += "?" + query
	}
	return request.Method, path, request.Header
}

func TestEachCommandCallsItsRoute(t *testing.T) {
	for _, test := range []struct {
		job  bool
		line string
		want string
	}{
		{true, "memory list", "GET memory"},
		{true, "memory list guides --updated-after 2026-01-01T00:00:00Z --order-by updated --page-size 5", "GET memory?orderBy=updated&pageSize=5&prefix=guides&updatedAfter=2026-01-01T00:00:00Z"},
		{true, "knowledge list --source handbook --source wiki --page-token next", "GET knowledge?pageToken=next&source=handbook&source=wiki"},
		{true, "memory read a", "GET memory/YQ"},
		{true, "knowledge search a", "POST search"},
		{false, "memory list", "GET memories"},
		{false, "memory list --element ticket/7 --state deleted --index-state failed", "GET contexts/ticket/7/memories?indexState=failed&state=deleted"},
		{false, "knowledge read a", "GET knowledge/YQ"},
		{false, "knowledge read a --revision 3", "GET knowledge/YQ/revisions/3"},
		{false, "memory search a", "POST memories:search"},
		{false, "knowledge search a", "POST knowledge:search"},
		{false, "memory write a --summary s --text t --element ticket/7 --base 0 --force", "PUT contexts/ticket/7/memories/YQ?base=0"},
		{false, "memory delete a --force", "DELETE memories/YQ"},
		{false, "knowledge exclude a --force", "POST knowledge/YQ:exclude"},
		{false, "knowledge include a --force", "POST knowledge/YQ:include"},
		{false, "memory revisions a --page-size 2", "GET memories/YQ/revisions?pageSize=2"},
		{false, "memory reindex a", "POST memories/YQ:reindex"},
	} {
		f := newFixture(test.job)
		if _, err := f.run(t, test.line, ""); err != nil {
			t.Errorf("%s: %v", test.line, err)
			continue
		}
		if method, path, _ := f.last(t); method+" "+path != test.want {
			t.Errorf("%s: called %s %s, want %s", test.line, method, path, test.want)
		}
	}
}

func TestWrongArgumentsSendNothing(t *testing.T) {
	for _, test := range []struct {
		job  bool
		line string
	}{
		{true, "memory read"},
		{true, "memory read a b"},
		{true, "memory exclude a"},
		{true, "memory list --state deleted"},
		{true, "memory write a --summary s"},
		{true, "memory write a --summary s --text t --file f"},
		{true, "memory write a --summary s --document -"},
		{true, "memory write a --source-name handbook --text t"},
		{false, "memory delete a"},
		{false, "memory delete a --element= --force"},
		{false, "memory delete a --etag= --force"},
		{false, "memory delete a --etag e --force"},
		{false, "memory search a --element ticket/7"},
		{false, "knowledge list --element ticket/7"},
	} {
		f := newFixture(test.job)
		if _, err := f.run(t, test.line, "{}"); !errors.Is(err, cli.ErrUsage) {
			t.Errorf("%s: got %v, want a usage error", test.line, err)
		}
		if len(f.requests) > 0 {
			t.Errorf("%s: sent %+v", test.line, f.requests)
		}
	}
}

func TestJobReplacesOnlyTheVersionItRead(t *testing.T) {
	f := newFixture(true)
	write := "memory write a --summary s --text t"
	expect := func(when, name, want string) {
		t.Helper()
		if _, _, header := f.last(t); header.Get(name) != want || len(header) != 1 {
			t.Fatalf("%s: sent %v, want %s: %s", when, header, name, want)
		}
	}
	run := func(line string) {
		t.Helper()
		if _, err := f.run(t, line, ""); err != nil {
			t.Fatal(err)
		}
	}

	f.answer = func(cli.Request) (*http.Response, error) { return reply(`{}`, `"e.1"`), nil }
	run(write)
	expect("an entry never read", "If-None-Match", "*")
	f.answer = func(cli.Request) (*http.Response, error) { return reply(`{}`, `"e.2"`), nil }
	run(write)
	expect("after its own write", "If-Match", `"e.1"`)
	f.answer = func(cli.Request) (*http.Response, error) { return reply(`{}`, `"e.5"`), nil }
	run("memory read a")
	run(write)
	expect("after a read", "If-Match", `"e.5"`)
	run(write + " --force")
	expect("forced", "If-Match", "*")
	run("memory delete a")
	expect("a delete", "If-Match", `"e.5"`)
	run(write)
	expect("after its delete", "If-None-Match", "*")

	f.answer = func(cli.Request) (*http.Response, error) { return nil, refused("REVISION_CONFLICT") }
	if _, err := f.run(t, write, ""); code(err) != "REVISION_CONFLICT" || !strings.Contains(err.Error(), "read a") {
		t.Fatalf("a conflict says %v, want how to go past it", err)
	}
	if _, err := f.run(t, "memory delete never-read", ""); err == nil || !strings.Contains(err.Error(), "read never-read before") {
		t.Fatalf("deleting an entry never read: %v", err)
	}
}

func TestOperatorNamesTheVersion(t *testing.T) {
	f := newFixture(false)
	for _, test := range []struct{ options, header, want string }{
		{"", "If-None-Match", "*"},
		{" --etag e.1", "If-Match", `"e.1"`},
		{` --etag "e.1"`, "If-Match", `"e.1"`},
		{" --force", "If-Match", "*"},
	} {
		if _, err := f.run(t, "knowledge write a --summary s --text t"+test.options, ""); err != nil {
			t.Fatal(err)
		}
		if _, _, header := f.last(t); header.Get(test.header) != test.want || len(header) != 1 {
			t.Errorf("options %q sent %v, want %s: %s", test.options, header, test.header, test.want)
		}
	}
}

func TestReadPrintsOneEntry(t *testing.T) {
	f := newFixture(true)
	body := `{"key":"a","content":"line one\nline two"}`
	f.answer = func(cli.Request) (*http.Response, error) { return reply(body, `"e.1"`), nil }
	if out, err := f.run(t, "memory read a", ""); err != nil || out != body {
		t.Fatalf("read printed %q, %v", out, err)
	}
	if out, err := f.run(t, "memory read a --content", ""); err != nil || out != "line one\nline two" {
		t.Fatalf("read --content printed %q, %v", out, err)
	}

	f.answer = func(cli.Request) (*http.Response, error) { return nil, refused("NOT_FOUND") }
	if out, err := f.run(t, "memory read a", ""); err == nil || out != "" {
		t.Fatalf("a missing entry printed %q, %v", out, err)
	}
	if out, err := f.run(t, "memory read a --ignore-missing", ""); err != nil || out != "" || f.notices.String() != "a: no such entry, skipped\n" {
		t.Fatalf("an ignored missing entry printed %q, %v, notices %q", out, err, f.notices.String())
	}
	f.answer = func(cli.Request) (*http.Response, error) { return nil, refused("FORBIDDEN") }
	if _, err := f.run(t, "memory read a --ignore-missing", ""); code(err) != "FORBIDDEN" {
		t.Fatalf("--ignore-missing hid a refusal: %v", err)
	}
}

func TestWriteSendsTheDocument(t *testing.T) {
	want := corpus.Document{Metadata: corpus.Metadata{Summary: "Naming", MediaType: "text/plain", Language: "en",
		Source: &corpus.Source{Name: "handbook", ID: "ch1", URL: "https://docs.example/ch1", Version: "2"},
		Refs:   []corpus.Reference{{URL: "https://docs.example/a"}, {URL: "https://docs.example/b"}}}, Text: "# Names\n"}
	encoded, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ name, line, input string }{
		{"options", "knowledge write a --file - --summary Naming --media-type text/plain --language en --source-name handbook --source-id ch1 --source-url https://docs.example/ch1 --source-version 2 --ref https://docs.example/a --ref https://docs.example/b", "# Names\n"},
		{"JSON document", "knowledge write a --document -", string(encoded)},
		{"YAML document", "knowledge write a --document -", "summary: Naming\nmediaType: text/plain\nlanguage: en\nsource: {name: handbook, id: ch1, url: 'https://docs.example/ch1', version: '2'}\nrefs:\n  - url: https://docs.example/a\n  - url: https://docs.example/b\ncontent: |\n  # Names\n"},
	} {
		f := newFixture(true)
		if _, err := f.run(t, test.line, test.input); err != nil {
			t.Errorf("%s: %v", test.name, err)
			continue
		}
		if got := string(f.requests[0].Body); got != string(encoded) {
			t.Errorf("%s: sent %s, want %s", test.name, got, encoded)
		}
	}
	f := newFixture(true)
	if _, err := f.run(t, "memory write a --document -", "sumary: Naming\ncontent: text"); err == nil || len(f.requests) > 0 {
		t.Fatalf("a document with an unknown field: %v, sent %+v", err, f.requests)
	}
}

func TestSearchSendsWhatTheOptionsName(t *testing.T) {
	f := newFixture(true)
	if _, err := f.run(t, "knowledge search retries --mode text --limit 3 --prefix guides --language en --source handbook", ""); err != nil {
		t.Fatal(err)
	}
	want := `{"in":["knowledge"],"languages":["en"],"limit":3,"mode":"text","prefix":"guides","query":"retries","sources":["handbook"]}`
	if got := string(f.requests[0].Body); got != want {
		t.Errorf("sent %s, want %s", got, want)
	}

	flags := flag.NewFlagSet("search", flag.ContinueOnError)
	if err := f.caller.Search(t.Context(), flags, []string{"retry policy"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if got, want := string(f.requests[1].Body), `{"query":"retry policy"}`; got != want {
		t.Errorf("sent %s, want %s", got, want)
	}
}

func TestMissingReadClearsTheLastVersion(t *testing.T) {
	f := newFixture(true)
	f.answer = func(cli.Request) (*http.Response, error) { return reply("{}", `"old"`), nil }
	if _, err := f.run(t, "memory read a", ""); err != nil {
		t.Fatal(err)
	}
	f.answer = func(cli.Request) (*http.Response, error) { return nil, refused("NOT_FOUND") }
	if _, err := f.run(t, "memory read a --ignore-missing", ""); err != nil {
		t.Fatal(err)
	}
	f.answer = nil
	if _, err := f.run(t, "memory write a --summary s --text t", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, header := f.last(t); header.Get("If-None-Match") != "*" {
		t.Fatalf("creation used stale version: %v", header)
	}
}

func TestWriteRejectsInvalidUTF8(t *testing.T) {
	f := newFixture(true)
	if _, err := f.run(t, "memory write a --summary s --file -", "\xff"); err == nil || len(f.requests) != 0 {
		t.Fatal("invalid text was silently replaced")
	}
}
