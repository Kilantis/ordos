//go:build integration

package cli_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/objects/cli"
)

type refused struct {
	status  int
	message string
}

func (r refused) Error() string { return r.message }

type stored struct {
	objects.Object
	content []byte
}

// project is a server that holds one set of files and keeps the requests it
// receives.
type project struct {
	t        *testing.T
	job      bool
	files    map[string]stored
	requests []cli.Request
	// unretained makes it refuse to keep a job's changes.
	unretained bool
	// failing names a key whose writes fail.
	failing string
}

func (p *project) hold(key, content string) {
	etag, err := objects.ContentETag(strings.NewReader(content))
	if err != nil {
		p.t.Fatal(err)
	}
	p.files[key] = stored{objects.Object{Key: key, Kind: objects.File, ETag: etag, Mode: 0644, Size: int64(len(content))}, []byte(content)}
}

func (p *project) contents() map[string]string {
	contents := map[string]string{}
	for key, file := range p.files {
		contents[key] = string(file.content)
	}
	return contents
}

func (p *project) send(_ context.Context, request cli.Request) (*http.Response, error) {
	p.requests = append(p.requests, request)
	at := slices.IndexFunc(request.Path, func(segment string) bool {
		return slices.Contains([]string{"files", "scratch", "resources"}, segment)
	})
	if at < 0 {
		p.t.Fatalf("no set of files at %v", request.Path)
	}
	if at == len(request.Path)-1 {
		return p.list(request)
	}
	segment, verb, _ := strings.Cut(request.Path[at+1], ":")
	raw, err := base64.RawURLEncoding.DecodeString(segment)
	if err != nil {
		p.t.Fatal(err)
	}
	key := string(raw)
	held, exists := p.files[key]
	if match := request.Header.Get("If-Match"); request.Header.Get("If-None-Match") == "*" && exists || match != "" && match != "*" && match != strconv.Quote(held.ETag) {
		return nil, refused{http.StatusPreconditionFailed, "another version"}
	}
	if !exists && request.Method != http.MethodPut {
		return nil, refused{http.StatusNotFound, "no such file"}
	}
	switch {
	case p.failing == key:
		return nil, refused{http.StatusForbidden, "not allowed"}
	case p.unretained && request.Method != http.MethodGet:
		return p.answer(map[string]any{"outcome": "unretained"})
	case verb == "rename":
		var body struct{ Key string }
		p.read(request, &body)
		delete(p.files, key)
		held.Key = body.Key
		p.files[body.Key] = held
		return p.changed(held.Object)
	case request.Path[len(request.Path)-1] == "labels":
		if request.Method != http.MethodGet {
			var body struct {
				Labels map[string]string
				Remove []string
			}
			p.read(request, &body)
			labels := map[string]string{}
			if request.Method == http.MethodPatch {
				maps.Copy(labels, held.Labels)
			}
			maps.Copy(labels, body.Labels)
			for _, name := range body.Remove {
				delete(labels, name)
			}
			held.Labels = labels
			p.files[key] = held
			return p.changed(held.Object)
		}
		return p.answer(held.Object)
	case request.Method == http.MethodPut:
		content, err := io.ReadAll(request.Body)
		if err != nil || request.Size >= 0 && request.Size != int64(len(content)) {
			p.t.Fatalf("body of %d bytes announced as %d: %v", len(content), request.Size, err)
		}
		p.hold(key, string(content))
		held = p.files[key]
		held.Kind = request.Query.Get("kind")
		if held.Kind == objects.Symlink {
			held.Target = string(content)
		}
		if mode := request.Query.Get("mode"); mode != "" {
			value, _ := strconv.ParseUint(mode, 10, 32)
			held.Mode = uint32(value)
		}
		p.files[key] = held
		return p.changed(held.Object)
	case request.Method == http.MethodDelete:
		delete(p.files, key)
		if p.job {
			return p.answer(map[string]any{"outcome": "retained"})
		}
		return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
	}
	content := held.content
	if offset, _ := strconv.Atoi(request.Query.Get("offset")); offset > 0 {
		content = content[offset:]
	}
	if length := request.Query.Get("length"); length != "" && length != "-1" {
		end, _ := strconv.Atoi(length)
		content = content[:end]
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(content)), Header: http.Header{
		"Etag": {strconv.Quote(held.ETag)}, "X-Object-Kind": {held.Kind}, "X-Object-Mode": {strconv.FormatUint(uint64(held.Mode), 10)},
	}}, nil
}

func (p *project) read(request cli.Request, body any) {
	if err := json.NewDecoder(request.Body).Decode(body); err != nil || request.Header.Get("Content-Type") != "application/json" {
		p.t.Fatalf("body of %s: %v", request.Path, err)
	}
}

// list answers two files a page.
func (p *project) list(request cli.Request) (*http.Response, error) {
	items := []objects.Object{}
	next := ""
	for _, key := range slices.Sorted(maps.Keys(p.files)) {
		if !strings.HasPrefix(key, request.Query.Get("prefix")) || key <= request.Query.Get("pageToken") {
			continue
		}
		if len(items) == 2 {
			next = items[1].Key
			break
		}
		items = append(items, p.files[key].Object)
	}
	return p.answer(map[string]any{"items": items, "nextPageToken": next})
}

func (p *project) changed(file objects.Object) (*http.Response, error) {
	if p.job {
		return p.answer(map[string]any{"outcome": "retained", "file": file})
	}
	return p.answer(file)
}

func (p *project) answer(value any) (*http.Response, error) {
	data, err := json.Marshal(value)
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(data))}, err
}

type versions map[string]string

func (v versions) Load(name string) (string, error) { return v[name], nil }
func (v versions) Save(name, etag string) error     { v[name] = etag; return nil }

type fixture struct {
	project
	caller  cli.Caller
	stdin   string
	notices bytes.Buffer
}

// newFixture runs the commands of a job, or of a person, in a new directory.
func newFixture(t *testing.T, job bool, files map[string]string) *fixture {
	t.Helper()
	t.Chdir(t.TempDir())
	f := &fixture{project: project{t: t, job: job, files: map[string]stored{}}}
	for key, content := range files {
		f.hold(key, content)
	}
	f.caller = cli.Caller{Send: f.send, Job: job, Recorded: job, Notices: &f.notices, Status: func(err error) int {
		var refusal refused
		errors.As(err, &refusal)
		return refusal.status
	}}
	if job {
		f.caller.Versions = versions{}
		f.caller.State = t.TempDir()
	}
	return f
}

// try runs a target, a verb and its arguments.
func (f *fixture) try(line ...string) (string, error) {
	var out bytes.Buffer
	flags := flag.NewFlagSet("test", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	err := f.caller.Run(f.t.Context(), cli.Target(line[0]), line[1], flags, line[2:], strings.NewReader(f.stdin), &out)
	return out.String(), err
}

func (f *fixture) run(line ...string) string {
	f.t.Helper()
	out, err := f.try(line...)
	if err != nil {
		f.t.Fatalf("%v: %v", line, err)
	}
	return out
}

func (f *fixture) refuses(want string, line ...string) {
	f.t.Helper()
	if _, err := f.try(line...); err == nil || !strings.Contains(err.Error(), want) {
		f.t.Errorf("%v: %v, want an error containing %q", line, err, want)
	}
}

func (f *fixture) holds(want map[string]string) {
	f.t.Helper()
	if got := f.contents(); !maps.Equal(got, want) {
		f.t.Errorf("the server holds %q, want %q", got, want)
	}
}

func (f *fixture) last() cli.Request { return f.requests[len(f.requests)-1] }

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func contains(t *testing.T, path, want string) {
	t.Helper()
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Errorf("%s = %q, %v; want %q", path, got, err, want)
	}
}

func absent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("%s exists: %v", path, err)
	}
}

func TestJobReplacesTheVersionItsCopyHolds(t *testing.T) {
	f := newFixture(t, true, map[string]string{"plan.md": "one"})
	f.run("files", "get", "plan.md", "plan.md")
	write(t, "plan.md", "two")
	f.run("files", "put", "plan.md", "plan.md")
	write(t, "plan.md", "three")
	f.run("files", "put", "plan.md", "plan.md")
	f.holds(map[string]string{"plan.md": "three"})

	write(t, "other.md", "from elsewhere")
	f.refuses("get plan.md, then change that copy, or use --force", "files", "put", "other.md", "plan.md")
	f.hold("plan.md", "changed by another job")
	write(t, "plan.md", "four")
	f.refuses("another version", "files", "put", "plan.md", "plan.md")
	f.run("files", "put", "plan.md", "plan.md", "--force")
	f.holds(map[string]string{"plan.md": "four"})

	// A part of a file says nothing of the version it comes from.
	f.run("files", "get", "plan.md", "plan.md", "--offset", "1", "--length", "2")
	contains(t, "plan.md", "ou")
	f.refuses("another version", "files", "put", "plan.md", "plan.md")
}

func TestUnretainedChangeIsReported(t *testing.T) {
	f := newFixture(t, true, map[string]string{"plan.md": "one"})
	f.run("files", "get", "plan.md", "plan.md")
	f.unretained = true
	write(t, "plan.md", "two")
	for _, line := range [][]string{{"put", "plan.md", "plan.md"}, {"labels", "plan.md", "a=b"}, {"delete", "plan.md"}} {
		var done struct {
			Key, Outcome string
			File         *objects.Object
		}
		if err := json.Unmarshal([]byte(f.run(append([]string{"files"}, line...)...)), &done); err != nil || done.Key != "plan.md" || done.Outcome != "unretained" || done.File != nil {
			t.Errorf("%v printed %+v, %v", line, done, err)
		}
	}
	f.holds(map[string]string{"plan.md": "one"})
}

func TestTransfersKeepLinksAndModes(t *testing.T) {
	f := newFixture(t, true, nil)
	if err := os.Symlink("../missing", "link"); err != nil {
		t.Fatal(err)
	}
	write(t, "run.sh", "#!/bin/sh")
	if err := os.Chmod("run.sh", 0750); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"link", "run.sh"} {
		f.run("files", "put", name, name)
		f.run("files", "get", name, "copy/"+name)
	}
	if target, err := os.Readlink("copy/link"); err != nil || target != "../missing" {
		t.Errorf("link to %q, %v", target, err)
	}
	if info, err := os.Stat("copy/run.sh"); err != nil || info.Mode().Perm() != 0750 {
		t.Errorf("mode %v, %v", info, err)
	}
	if got := f.run("files", "get", "link", "-"); got != "../missing" {
		t.Errorf("printed %q", got)
	}
	f.refuses("not a link", "files", "get", "link", "part", "--length", "3")
	f.files["link"] = stored{f.files["link"].Object, bytes.Repeat([]byte("a"), 4097)}
	f.refuses("exceeds 4096 bytes", "files", "get", "link", "long")
	absent(t, "long")
}

func TestStandardInputHasNoKnownSize(t *testing.T) {
	f := newFixture(t, true, nil)
	f.stdin = "typed"
	f.run("scratch", "put", "-", "note")
	f.holds(map[string]string{"note": "typed"})
	if f.last().Size >= 0 {
		t.Errorf("announced %d bytes", f.last().Size)
	}
}

func TestFolderDownloadChecksEveryPathFirst(t *testing.T) {
	for name, keys := range map[string][]string{
		"file and folder":        {"toto", "toto/titi"},
		"letter case":            {"A", "a"},
		"letter case of folder":  {"A", "a/child"},
		"normalization":          {"caf\u00e9", "cafe\u0301"},
		"normalization, folder":  {"caf\u00e9", "cafe\u0301/child"},
		"parent directory":       {"../escape"},
		"folder that is a link":  {"link/child"},
		"backslash in a segment": {"a\\b"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, true, nil)
			for _, key := range keys {
				f.hold("docs/"+key, "content")
			}
			if err := os.Mkdir("copy", 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(t.TempDir(), "copy/link"); err != nil {
				t.Fatal(err)
			}
			if _, err := f.try("files", "get", "docs", "copy", "--recursive"); err == nil {
				t.Error("downloaded the folder")
			}
			if len(f.requests) != 1 {
				t.Errorf("sent %d requests, want the list alone", len(f.requests))
			}
		})
	}
}

func TestBatchDownloadTreatsDashAsAFileName(t *testing.T) {
	for name, args := range map[string][]string{
		"folder":       {"docs", ".", "-r"},
		"several keys": {"docs/-", "docs/a", "."},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, true, map[string]string{"docs/-": "dash", "docs/a": "a"})
			if out := f.run(append([]string{"files", "get"}, args...)...); out != "" {
				t.Errorf("wrote file content to stdout: %q", out)
			}
			contains(t, "-", "dash")
			contains(t, "a", "a")
		})
	}
}

func TestDashFileVersionsAreSeparateFromStdin(t *testing.T) {
	f := newFixture(t, true, map[string]string{"docs/-": "original"})
	f.run("files", "get", "docs/-", "./-")
	f.stdin = "unrelated"
	f.refuses("another version", "files", "put", "-", "docs/-")
	for _, value := range []string{"first edit", "second edit"} {
		write(t, "-", value)
		f.run("files", "put", ".", "docs", "-r")
		f.holds(map[string]string{"docs/-": value})
	}
}

func TestFolderDownloadOmitsHiddenFiles(t *testing.T) {
	f := newFixture(t, false, map[string]string{"docs/a": "a"})
	f.files["docs/b"] = stored{Object: objects.Object{Key: "docs/b", Kind: objects.Hidden}}
	f.run("files", "get", "docs", "copy", "-r")
	contains(t, "copy/a", "a")
	absent(t, "copy/b")
}

func TestFolderRoundTrip(t *testing.T) {
	want := map[string]string{"docs/a": "1", "docs/b/c": "2", "docs/d": "3", "docsother": "4"}
	f := newFixture(t, true, want)
	f.run("files", "get", "docs", "copy", "-r")
	contains(t, "copy/a", "1")
	contains(t, "copy/b/c", "2")
	contains(t, "copy/d", "3")
	absent(t, "copy/other")
	write(t, "copy/a", "changed")
	f.run("files", "put", "copy", "docs", "-r")
	want["docs/a"] = "changed"
	f.holds(want)

	// One command is one group in the run's activity.
	groups := map[string][]string{}
	for _, request := range f.requests {
		groups[request.Query.Get("groupId")] = append(groups[request.Query.Get("groupId")], request.Query.Get("groupOperation")+" "+request.Query.Get("groupRoot"))
	}
	if len(groups) != 2 || groups[""] != nil {
		t.Errorf("groups %v, want one for each command", groups)
	}
}

func TestSync(t *testing.T) {
	for _, job := range []bool{true, false} {
		t.Run(fmt.Sprintf("job %v", job), func(t *testing.T) {
			f := newFixture(t, job, map[string]string{"site/same": "same", "site/old": "old", "site/z/old": "old", "other": "other"})
			write(t, "source/same", "same")
			// Match the remote mode even when the process has a restrictive umask.
			if err := os.Chmod("source/same", 0644); err != nil {
				t.Fatal(err)
			}
			write(t, "source/new", "new")
			writes := func() (methods []string) {
				for _, request := range f.requests {
					if request.Method != http.MethodGet {
						methods = append(methods, request.Method)
					}
				}
				f.requests = nil
				return methods
			}
			planned := f.run("files", "sync", "source", "site", "--delete", "--dry-run")
			for _, line := range []string{
				`{"operation":"put","key":"site/new","requires":"a free key"}`,
				`{"operation":"delete","key":"site/old","requires":"version ` + f.files["site/old"].ETag + `"}`,
				`{"operation":"delete","key":"site/z/old","requires":"version ` + f.files["site/z/old"].ETag + `"}`,
			} {
				if !strings.Contains(planned, line+"\n") {
					t.Errorf("the dry run printed %s, want %s", planned, line)
				}
			}
			if got := writes(); got != nil {
				t.Errorf("the dry run sent %v", got)
			}
			f.run("files", "sync", "source", "site")
			if got := writes(); !slices.Equal(got, []string{http.MethodPut}) {
				t.Errorf("sync sent %v", got)
			}
			f.run("files", "sync", "source", "site", "--delete")
			f.holds(map[string]string{"site/same": "same", "site/new": "new", "other": "other"})
		})
	}
}

func TestSyncDeletesNothingAfterAFailure(t *testing.T) {
	f := newFixture(t, true, map[string]string{"site/old": "old"})
	f.failing = "site/b"
	write(t, "source/a", "a")
	write(t, "source/b", "b")
	f.refuses(`put "site/b": not allowed`, "files", "sync", "source", "site", "--delete")
	f.holds(map[string]string{"site/old": "old", "site/a": "a"})
}

func TestSyncOverAChangedFile(t *testing.T) {
	// A job must have read the version it replaces; the list does not count.
	f := newFixture(t, true, map[string]string{"site/report": "theirs"})
	write(t, "source/report", "mine")
	f.refuses("another version", "files", "sync", "source", "site")
	f.run("files", "sync", "source", "site", "--force")
	f.holds(map[string]string{"site/report": "mine"})

	// A person's sync replaces the version just listed, and no other.
	f = newFixture(t, false, map[string]string{"site/report": "theirs"})
	listed := f.files["site/report"].ETag
	write(t, "source/report", "mine")
	f.run("files", "sync", "source", "site")
	if got := f.last().Header.Get("If-Match"); got != strconv.Quote(listed) {
		t.Errorf("replaced %s, want %s", got, listed)
	}
}

func TestMissingFile(t *testing.T) {
	for _, line := range [][]string{{"get", "x.tar", "copy"}, {"get", "x.tar", "copy", "--extract"}} {
		f := newFixture(t, true, nil)
		line = append([]string{"files"}, line...)
		f.refuses("x.tar: no such file", line...)
		if out := f.run(append(line, "--ignore-missing")...); out != "" || f.notices.String() != "x.tar: no such file, skipped\n" {
			t.Errorf("%v printed %q, noticed %q", line, out, f.notices.String())
		}
		absent(t, "copy")
		f.hold("x.tar", "x")
		f.failing = "x.tar"
		f.refuses("not allowed", append(line, "--ignore-missing")...)
	}
	f := newFixture(t, true, nil)
	f.refuses("x: no such file", "files", "delete", "x")
	f.refuses("x: no such file", "files", "labels", "x")
}

func TestSeveralFilesIntoADirectory(t *testing.T) {
	f := newFixture(t, true, map[string]string{"config/a.yaml": "a", "out/b.json": "b"})
	f.run("files", "get", "config/a.yaml", "missing", "out/b.json", "copy", "--ignore-missing")
	contains(t, "copy/a.yaml", "a")
	contains(t, "copy/b.json", "b")
	// Each copy knows its version.
	write(t, "copy/b.json", "changed")
	f.run("files", "put", "copy/b.json", "out/b.json")

	f.requests = nil
	f.refuses("missing: no such file", "files", "get", "missing", "config/a.yaml", "stopped")
	if len(f.requests) != 1 {
		t.Errorf("sent %d requests after a missing file", len(f.requests))
	}
	absent(t, "stopped")
	f.requests = nil
	f.refuses("share the file name", "files", "get", "a/report.md", "b/Report.md", "copy")
	f.refuses("is a folder", "files", "get", "reports/", "a.md", "copy")
	f.refuses("need a destination directory", "files", "get", "a.md", "b.md", "-")
	if len(f.requests) != 0 {
		t.Error("downloaded before checking the names")
	}
}

func TestArchiveRoundTrip(t *testing.T) {
	for _, key := range []string{"bundle.tar", "bundle.tar.gz"} {
		f := newFixture(t, true, nil)
		write(t, "source/file", "original")
		if err := os.Symlink("../missing", "source/link"); err != nil {
			t.Fatal(err)
		}
		f.run("scratch", "put", "source", key, "--archive")
		f.run("scratch", "get", key, "copy", "--extract")
		contains(t, "copy/file", "original")
		if target, err := os.Readlink("copy/link"); err != nil || target != "../missing" {
			t.Errorf("link to %q, %v", target, err)
		}
		write(t, "copy/file", "edited")
		f.run("scratch", "put", "copy", key, "--archive")
		f.run("scratch", "get", key, "again", "--extract")
		contains(t, "again/file", "edited")

		if err := os.Symlink(t.TempDir(), "redirect"); err != nil {
			t.Fatal(err)
		}
		f.refuses("is not a directory", "scratch", "get", key, "redirect/copy", "--extract")
		if left, err := os.ReadDir(f.caller.State); err != nil || len(left) != 0 {
			t.Errorf("left %v, %v", left, err)
		}
	}
}

func TestLabels(t *testing.T) {
	f := newFixture(t, true, map[string]string{"plan.md": "plan"})
	labels := func(line ...string) map[string]string {
		t.Helper()
		f.run(append([]string{"files", "labels", "plan.md"}, line...)...)
		return f.files["plan.md"].Labels
	}
	if got := labels("stage=draft", "team=core"); !maps.Equal(got, map[string]string{"stage": "draft", "team": "core"}) {
		t.Errorf("set %v", got)
	}
	if got := labels("stage=a=b", "--remove", "team"); !maps.Equal(got, map[string]string{"stage": "a=b"}) {
		t.Errorf("changed to %v", got)
	}
	if out := f.run("files", "labels", "plan.md"); !strings.Contains(out, `"labels":{"stage":"a=b"}`) {
		t.Errorf("printed %s", out)
	}
	if got := labels("--replace"); len(got) != 0 {
		t.Errorf("left %v", got)
	}
}

func TestPersonNamesTheVersion(t *testing.T) {
	f := newFixture(t, false, map[string]string{"a": "1"})
	write(t, "a", "2")
	f.refuses("another version", "files", "put", "a", "a")
	f.run("files", "put", "a", "a", "--etag", f.files["a"].ETag)
	f.holds(map[string]string{"a": "2"})
	f.refuses("choose --force or --etag", "files", "put", "a", "a", "--etag", "x", "--force")
	f.refuses("another version", "files", "delete", "a", "--etag", "x")
	f.run("files", "labels", "a", "stage=done")
	f.run("files", "rename", "a", "b", "--etag", f.files["a"].ETag)
	f.run("files", "rename", "b", "a")
	f.run("files", "rename", "a", "b")
	f.holds(map[string]string{"b": "2"})
	if out := f.run("files", "delete", "b", "--etag", f.files["b"].ETag); out != `{"operation":"delete","key":"b"}`+"\n" {
		t.Errorf("printed %s", out)
	}
	for _, request := range f.requests {
		if request.Query.Has("groupId") {
			t.Error("grouped a person's requests")
		}
	}
}

func TestTargets(t *testing.T) {
	key := base64.RawURLEncoding.EncodeToString([]byte("k"))
	entry := base64.RawURLEncoding.EncodeToString([]byte("docs/entry"))
	for _, test := range []struct {
		job  bool
		line string
		want string
	}{
		{true, "files get k -", "files/" + key},
		{true, "scratch get k -", "scratch/" + key},
		{true, "resources get k -", "resources/" + key},
		{true, "knowledge get docs/entry k -", "knowledge/" + entry + "/files/" + key},
		{false, "files get k -", "files/" + key},
		{false, "files get k - --element ticket/t-1", "contexts/ticket/t-1/files/" + key},
	} {
		f := newFixture(t, test.job, map[string]string{"k": "content"})
		if out := f.run(strings.Fields(test.line)...); out != "content" {
			t.Errorf("%s printed %q", test.line, out)
		}
		if got := strings.Join(f.last().Path, "/"); got != test.want {
			t.Errorf("%s read %s, want %s", test.line, got, test.want)
		}
	}

	f := newFixture(t, true, map[string]string{"dir/report.json": "{}"})
	flags := flag.NewFlagSet("test", flag.ContinueOnError)
	if err := f.caller.GetInput(t.Context(), flags, []string{"3/dir/report.json", "report.json"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	contains(t, "report.json", "{}")
	if got := strings.Join(f.last().Path[:3], "/"); got != "input/3/files" {
		t.Errorf("read %s", got)
	}
}

func TestListOptions(t *testing.T) {
	f := newFixture(t, true, nil)
	f.run("files", "list", "docs/", "--label", "a=b", "--label", "c=d", "--label-prefix", "e=f", "--text", "plan", "--page-size", "10", "--page-token", "next")
	if got := f.last().Query.Encode(); got != "delimiter=%2F&label=a%3Db&label=c%3Dd&labelPrefix=e%3Df&pageSize=10&pageToken=next&prefix=docs%2F&q=plan" {
		t.Errorf("sent %s", got)
	}
	f.run("files", "list", "-r", "--order-by", "size", "--updated-after", "2026-01-01T00:00:00Z")
	if got := f.last().Query.Encode(); got != "orderBy=size&updatedAfter=2026-01-01T00%3A00%3A00Z" {
		t.Errorf("sent %s", got)
	}
}

func TestWrongArguments(t *testing.T) {
	for _, line := range []string{
		"files", "files move a b", "files get a", "files list a b", "files put a", "files labels", "files labels a b", "files labels a --replace --remove b",
		"files put . key", "files put . bundle --archive", "files put . bundle.tar --archive -r", "files put . key -r --etag x",
		"files get a b c --recursive", "files get a b c --extract", "files get a b c --length 4", "files get a b --recursive --extract", "files get a b --offset -1",
		"files get a.tar b --extract --offset 1", "files get a.tar - --extract", "files get a.tar b --extract --max-archive-entries 0",
		"files rename a b", "files get a b --element ticket/t-1", "resources put a b", "resources delete a", "knowledge get", "knowledge labels entry key",
	} {
		f := newFixture(t, true, nil)
		fields := strings.Fields(line)
		if len(fields) == 1 {
			fields = append(fields, "")
		}
		if _, err := f.try(fields...); !errors.Is(err, cli.ErrUsage) || len(f.requests) != 0 {
			t.Errorf("%s: %v after %d requests, want a usage error", line, err, len(f.requests))
		}
	}
	f := newFixture(t, false, nil)
	f.refuses("--etag names the version of one file", "files", "put", ".", "key", "-r", "--etag", "x")
	f.refuses("wrong arguments", "files", "rename", "a", "b", "--element", "ticket/t-1")
}

func TestSendNew(t *testing.T) {
	f := newFixture(t, true, nil)
	write(t, "out/report.json", "{}")
	write(t, "logs/a/one", "1")
	write(t, "logs/two", "22")
	sent, err := f.caller.SendNew(t.Context(), []string{"outputs", "id", "files"}, []string{"out/report.json", "logs"})
	if want := []cli.Sent{{Key: "report.json", Size: 2}, {Key: "logs/a/one", Size: 1}, {Key: "logs/two", Size: 2}}; err != nil || !slices.Equal(sent, want) {
		t.Errorf("sent %v, %v; want %v", sent, err, want)
	}
	f.holds(map[string]string{"report.json": "{}", "logs/a/one": "1", "logs/two": "22"})

	f.requests = nil
	write(t, "report.json", "other")
	if _, err := f.caller.SendNew(t.Context(), []string{"outputs", "id", "files"}, []string{"out/report.json", "report.json"}); err == nil || len(f.requests) != 0 {
		t.Errorf("sent two files under one name: %v", err)
	}
}

func TestDownloadChecksAllDestinationsBeforeReplacingFiles(t *testing.T) {
	for name, args := range map[string][]string{
		"folder":       {"docs", "copy", "-r"},
		"several keys": {"docs/a", "docs/b", "copy"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, true, map[string]string{"docs/a": "replacement", "docs/b": "collision"})
			write(t, "copy/a", "original")
			if err := os.Mkdir("copy/b", 0755); err != nil {
				t.Fatal(err)
			}
			f.refuses("is a directory", append([]string{"files", "get"}, args...)...)
			contains(t, "copy/a", "original")
		})
	}
}

func TestEmptyOptionsCannotDeleteGlobalFiles(t *testing.T) {
	for _, option := range []string{"--element", "--etag"} {
		f := newFixture(t, false, map[string]string{"keep": "original"})
		f.refuses("empty", "files", "delete", "keep", option, "")
		f.holds(map[string]string{"keep": "original"})
		if len(f.requests) != 0 {
			t.Errorf("%s sent a request", option)
		}
	}
}
