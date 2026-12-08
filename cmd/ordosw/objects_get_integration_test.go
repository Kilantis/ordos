//go:build integration

package main

import (
	"bytes"
	"net/http"
	"os"
	"strings"
	"testing"
)

// storedObjects answers object HEAD and GET requests from contents keyed by
// scope/key. Absent keys answer 404 without a body, as HEAD does.
func storedObjects(t *testing.T, contents map[string]string) (*host, *[]string) {
	t.Helper()
	var requested []string
	h := resourceTestHost(t, func(r *http.Request) *http.Response {
		encoded, ok := strings.CutPrefix(r.URL.Path, "/api/v1/jobRuns/job-1/objects/")
		key, err := keyEncoding.DecodeString(encoded)
		if !ok || err != nil {
			t.Fatalf("unexpected object path %s", r.URL.Path)
		}
		address := r.URL.Query().Get("scope") + "/" + string(key)
		requested = append(requested, r.Method+" "+address)
		content, found := contents[address]
		if !found {
			return metaResponse(http.StatusNotFound, "", "", 0, 0)
		}
		if r.Method == http.MethodHead {
			return metaResponse(http.StatusOK, "v-"+address, "file", int64(len(content)), 0644)
		}
		return contentResponse(http.StatusOK, "v-"+address, "file", content, 0644)
	})
	return h, &requested
}

func assertAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("%s was created or changed: %v", path, err)
	}
}

func assertContent(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Fatalf("%s = %q, %v; want %q", path, got, err, want)
	}
}

func TestGetMissingSource(t *testing.T) {
	for _, tc := range []struct {
		family string
		args   []string
		want   string
	}{
		{"objects", []string{"get", "assets/x.yaml", "dest/x.yaml"}, "objects: assets/x.yaml: object not found"},
		{"objects", []string{"get", "run/x.tar", "dest", "--extract"}, "objects: run/x.tar: object not found"},
		{"input", []string{"get", "2/request.json", "dest/request.json"}, "input: 2/request.json: attachment not found"},
		{"input", []string{"get", "2/bundle.tar", "dest", "--extract"}, "input: 2/bundle.tar: attachment not found"},
	} {
		t.Run(strings.Join(append([]string{tc.family}, tc.args...), " "), func(t *testing.T) {
			t.Chdir(t.TempDir())
			// HEAD reports a missing object with a status and no body.
			h := resourceTestHost(t, func(r *http.Request) *http.Response {
				if r.Method != http.MethodHead {
					t.Fatalf("%s after a missing HEAD", r.Method)
				}
				return metaResponse(http.StatusNotFound, "", "", 0, 0)
			})
			var out, errs bytes.Buffer
			if code := runResources(t.Context(), h, tc.family, tc.args, &out, &errs); code != failureExitCode || errs.String() != tc.want+"\n" {
				t.Fatalf("without --ignore-missing: exit %d, stderr %q; want %d, %q", code, errs.String(), failureExitCode, tc.want)
			}
			errs.Reset()
			args := append(tc.args, "--ignore-missing")
			if code := runResources(t.Context(), h, tc.family, args, &out, &errs); code != 0 || errs.String() != tc.want+", skipped\n" {
				t.Fatalf("with --ignore-missing: exit %d, stderr %q", code, errs.String())
			}
			if out.Len() != 0 {
				t.Fatalf("stdout = %q, want nothing", out.String())
			}
			assertAbsent(t, "dest")
		})
	}
}

func TestGetIgnoreMissingStillFailsOnRefusal(t *testing.T) {
	t.Chdir(t.TempDir())
	h := resourceTestHost(t, func(r *http.Request) *http.Response {
		return metaResponse(http.StatusForbidden, "", "", 0, 0)
	})
	var out, errs bytes.Buffer
	code := runResources(t.Context(), h, "objects", []string{"get", "assets/x.yaml", "x.yaml", "--ignore-missing"}, &out, &errs)
	if code != failureExitCode || !strings.Contains(errs.String(), "403: Forbidden") {
		t.Fatalf("exit %d, stderr %q; want a failure naming the refusal", code, errs.String())
	}
}

func TestGetSeveralSourcesIntoDirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	h, requested := storedObjects(t, map[string]string{
		"assets/config/a.yaml": "a",
		"run/out/b.json":       "b",
		"element/c.md":         "c",
	})
	var out, errs bytes.Buffer
	args := []string{"get", "assets/config/a.yaml", "run/out/b.json", "element/c.md", "dest/"}
	if code := runResources(t.Context(), h, "objects", args, &out, &errs); code != 0 {
		t.Fatalf("exit %d: %s", code, errs.String())
	}
	assertContent(t, "dest/a.yaml", "a")
	assertContent(t, "dest/b.json", "b")
	assertContent(t, "dest/c.md", "c")
	// Each download records its version, so a later put of that file is conditional.
	client, _, _ := resourceAddress(h, "objects", "run/")
	if etag, err := client.etag("out/b.json", "dest/b.json"); err != nil || etag != "v-run/out/b.json" {
		t.Fatalf("recorded version = %q, %v", etag, err)
	}

	t.Run("ignore missing", func(t *testing.T) {
		var errs bytes.Buffer
		args := []string{"get", "run/missing.txt", "assets/config/a.yaml", "partial", "--ignore-missing"}
		if code := runResources(t.Context(), h, "objects", args, &out, &errs); code != 0 {
			t.Fatalf("exit %d: %s", code, errs.String())
		}
		if errs.String() != "objects: run/missing.txt: object not found, skipped\n" {
			t.Fatalf("stderr = %q", errs.String())
		}
		assertContent(t, "partial/a.yaml", "a")
		assertAbsent(t, "partial/missing.txt")
	})
	t.Run("stop at missing", func(t *testing.T) {
		var errs bytes.Buffer
		*requested = nil
		args := []string{"get", "run/missing.txt", "assets/config/a.yaml", "stopped"}
		if code := runResources(t.Context(), h, "objects", args, &out, &errs); code != failureExitCode {
			t.Fatalf("exit %d, want failure", code)
		}
		if errs.String() != "objects: run/missing.txt: object not found\n" {
			t.Fatalf("stderr = %q", errs.String())
		}
		if len(*requested) != 1 {
			t.Fatalf("requests after the failure: %v", *requested)
		}
		assertAbsent(t, "stopped")
	})
}

func TestGetSeveralSourcesRefusedBeforeDownload(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"same file name", []string{"get", "assets/a/report.md", "run/b/Report.md", "dest"}, "share the file name"},
		{"prefix", []string{"get", "run/reports/", "assets/a.md", "dest"}, "has no file name"},
		{"unreadable scope", []string{"get", "run/a.md", "output/b.md", "dest"}, `unknown object scope "output"`},
		{"standard output", []string{"get", "run/a.md", "run/b.md", "-"}, "need a destination directory"},
		{"recursive", []string{"get", "run/a.md", "run/b.md", "dest", "-r"}, "cannot be combined"},
		{"archive", []string{"get", "run/a.tar", "run/b.tar", "dest", "--extract"}, "cannot be combined"},
		{"byte range", []string{"get", "run/a.md", "run/b.md", "dest", "--length", "4"}, "cannot be combined"},
		{"destination alone", []string{"get", "run/a.md"}, "expects 2 arguments"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			h, requested := storedObjects(t, map[string]string{"run/a.md": "a", "run/b.md": "b"})
			var out, errs bytes.Buffer
			if code := runResources(t.Context(), h, "objects", tc.args, &out, &errs); code != failureExitCode || !strings.Contains(errs.String(), tc.want) {
				t.Fatalf("exit %d, stderr %q; want a failure containing %q", code, errs.String(), tc.want)
			}
			if len(*requested) != 0 {
				t.Fatalf("downloaded before refusing: %v", *requested)
			}
			assertAbsent(t, "dest")
		})
	}
}
