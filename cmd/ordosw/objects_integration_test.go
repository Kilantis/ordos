//go:build integration

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"code.kilantis.com/ordos/internal/objects"
)

func TestObjectsDownloadUploadVersions(t *testing.T) {
	t.Chdir(t.TempDir())
	var conditions []string
	h := resourceTestHost(t, func(r *http.Request) *http.Response {
		switch r.Method {
		case http.MethodHead:
			return metaResponse(200, "downloaded", "file", 4, 0640)
		case http.MethodGet:
			if r.Header.Get("If-Match") != `"downloaded"` {
				t.Error("download not pinned")
			}
			return contentResponse(200, "downloaded", "file", "data", 0640)
		default:
			conditions = append(conditions, r.Header.Get("If-Match")+"/"+r.Header.Get("If-None-Match")+"/"+r.URL.Query().Get("force"))
			return jsonResponse(200, `{"key":"file","etag":"uploaded","kind":"file"}`)
		}
	})
	c, _, _ := resourceAddress(h, "objects", "run/file")
	if err := c.getFile(t.Context(), "file", "local", 0, -1); err != nil {
		t.Fatal(err)
	}
	// The object's mode, carried on X-Object-Mode, is restored on the
	// downloaded file's permission bits.
	info, err := os.Stat("local")
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0640 {
		t.Fatalf("downloaded file mode = %v, want 0640", info.Mode().Perm())
	}
	if _, err := c.putFile(t.Context(), "local", "file", false); err != nil {
		t.Fatal(err)
	}
	if _, err := c.putFile(t.Context(), "local", "new", false); err != nil {
		t.Fatal(err)
	}
	if _, err := c.putFile(t.Context(), "local", "file", true); err != nil {
		t.Fatal(err)
	}
	expected := []string{`"downloaded"//false`, `/*/false`, `//true`}
	for i, want := range expected {
		if conditions[i] != want {
			t.Errorf("condition %d %q want %q", i, conditions[i], want)
		}
	}
	if err := c.getFile(t.Context(), "file", "local", 0, 2); err != nil {
		t.Fatal(err)
	}
	if tag, err := c.etag("file", "local"); err != nil || tag != "" {
		t.Fatal("partial read retained ETag", tag, err)
	}
}
func TestObjectsPreservesDanglingLink(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Symlink("../missing", "link"); err != nil {
		t.Fatal(err)
	}
	h := resourceTestHost(t, func(r *http.Request) *http.Response {
		switch r.Method {
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			if string(body) != "../missing" || r.URL.Query().Get("kind") != "symlink" {
				t.Fatalf("link lost: %s %s", r.URL, body)
			}
			return jsonResponse(200, `{"key":"link","etag":"v1","kind":"symlink"}`)
		case http.MethodHead:
			return metaResponse(200, "v1", "symlink", int64(len("../missing")), 0777)
		default:
			return contentResponse(200, "v1", "symlink", "../missing", 0777)
		}
	})
	c, _, _ := resourceAddress(h, "objects", "run/link")
	if _, err := c.putFile(t.Context(), "link", "link", false); err != nil {
		t.Fatal(err)
	}
	if err := c.getFile(t.Context(), "link", "copy", 0, -1); err != nil {
		t.Fatal(err)
	}
	target, err := os.Readlink("copy")
	if err != nil || target != "../missing" {
		t.Fatal(target, err)
	}
}
func TestObjectsRecursivePreflight(t *testing.T) {
	cases := map[string][]string{
		"collision":      {"toto", "toto/titi"},
		"case":           {"A", "a"},
		"case-parent":    {"A", "a/child"},
		"unicode":        {"caf\u00e9", "cafe\u0301"},
		"unicode-parent": {"caf\u00e9", "cafe\u0301/child"},
		"traversal":      {"../escape"},
		"link-parent":    {"link/child"},
	}
	for name, keys := range cases {
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if err := os.Mkdir("destination", 0755); err != nil {
				t.Fatal(err)
			}
			if name == "link-parent" {
				if err := os.Symlink(t.TempDir(), "destination/link"); err != nil {
					t.Fatal(err)
				}
			}
			h := resourceTestHost(t, func(r *http.Request) *http.Response {
				if !strings.HasSuffix(r.URL.Path, "/objects") {
					t.Fatal("started download before preflight")
				}
				var items []map[string]any
				for _, key := range keys {
					items = append(items, map[string]any{"key": key, "kind": "file"})
				}
				data, _ := json.Marshal(map[string]any{"items": items})
				return jsonResponse(200, string(data))
			})
			c, _, _ := resourceAddress(h, "objects", "run/")
			if err := c.getDirectory(t.Context(), "", "destination"); err == nil {
				t.Fatal("accepted unsafe materialization")
			}
		})
	}
}
func TestObjectsSyncDoesNotDeleteAfterConflict(t *testing.T) {
	t.Chdir(t.TempDir())
	os.Mkdir("source", 0755)
	os.WriteFile("source/new", []byte("data"), 0644)
	h := resourceTestHost(t, func(r *http.Request) *http.Response {
		switch r.Method {
		case "GET":
			return jsonResponse(200, `{"items":[{"key":"prefix/old","etag":"old","kind":"file"}]}`)
		case "PUT":
			return jsonResponse(412, `{"message":"version conflict"}`)
		default:
			t.Fatal("deleted after failed upload")
			return nil
		}
	})
	c, _, _ := resourceAddress(h, "objects", "run/")
	if err := c.putPath(t.Context(), "source", "prefix", transferOptions{sync: true, delete: true}, io.Discard); err == nil {
		t.Fatal("sync ignored conflict")
	}
}
func TestObjectsFolderPutAndSync(t *testing.T) {
	t.Chdir(t.TempDir())
	os.Mkdir("source", 0755)
	os.WriteFile("source/new", []byte("data"), 0644)
	var deleted bool
	h := resourceTestHost(t, func(r *http.Request) *http.Response {
		switch r.Method {
		case "GET":
			return jsonResponse(200, `{"items":[{"key":"prefix/old","etag":"old","kind":"file"}]}`)
		case "DELETE":
			deleted = true
			if r.Header.Get("If-Match") != `"old"` {
				t.Fatal("unconditional sync deletion")
			}
			return jsonResponse(204, "")
		case "PUT":
			if !strings.HasSuffix(r.URL.Path, keyPath("prefix/new")) {
				t.Fatal(r.URL)
			}
			return jsonResponse(200, `{"key":"prefix/new","etag":"v1","kind":"file"}`)
		}
		t.Fatal(r.Method)
		return nil
	})
	c, _, _ := resourceAddress(h, "objects", "run/")
	var out bytes.Buffer
	if err := c.putPath(t.Context(), "source", "prefix", transferOptions{}, &out); err != nil {
		t.Fatal(err)
	}
	if deleted {
		t.Fatal("folder put deleted objects")
	}
	if err := c.putPath(t.Context(), "source", "prefix", transferOptions{sync: true, dry: true, delete: true}, &out); err != nil {
		t.Fatal(err)
	}
	if deleted {
		t.Fatal("dry run deleted objects")
	}
	if err := c.putPath(t.Context(), "source", "prefix", transferOptions{sync: true, delete: true}, &out); err != nil {
		t.Fatal(err)
	}
	if !deleted {
		t.Fatal("sync did not delete")
	}
}

func TestObjectsSyncOverlapUsesOnlyCachedVersion(t *testing.T) {
	for _, tc := range []struct {
		name, cached   string
		force, success bool
	}{
		{name: "unknown existing object"},
		{name: "stale cached version", cached: "old"},
		{name: "current cached version", cached: "current", success: true},
		{name: "forced replacement", force: true, success: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if err := os.Mkdir("source", 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile("source/report", []byte("local report"), 0644); err != nil {
				t.Fatal(err)
			}
			uploads, deletes := 0, 0
			host := resourceTestHost(t, func(request *http.Request) *http.Response {
				switch request.Method {
				case "GET":
					return jsonResponse(200, `{"items":[{"key":"reports/report","etag":"current","kind":"file"},{"key":"reports/obsolete","etag":"extra","kind":"file"}]}`)
				case "PUT":
					uploads++
					if tc.force {
						if request.Header.Get("If-Match") != "" || request.Header.Get("If-None-Match") != "" || request.URL.Query().Get("force") != "true" {
							t.Fatal("force retained a condition")
						}
					} else if tc.cached == "" {
						if request.Header.Get("If-None-Match") != "*" || request.Header.Get("If-Match") != "" {
							t.Fatal("sync adopted listed version for an unread object")
						}
					} else if request.Header.Get("If-Match") != `"`+tc.cached+`"` {
						t.Fatal("sync replaced cached version with listed version")
					}
					if !tc.success {
						return jsonResponse(412, `{"message":"version conflict"}`)
					}
					return jsonResponse(200, `{"key":"reports/report","etag":"published","kind":"file"}`)
				case "DELETE":
					deletes++
					if !tc.force && request.Header.Get("If-Match") != `"extra"` {
						t.Fatal("delete lost observed listing version")
					}
					return jsonResponse(204, "")
				default:
					t.Fatal(request.Method)
					return nil
				}
			})
			client, _, _ := resourceAddress(host, "objects", "run/")
			if tc.cached != "" {
				if err := client.saveETag("reports/report", "source/report", tc.cached); err != nil {
					t.Fatal(err)
				}
			}
			var dry bytes.Buffer
			if err := client.putPath(t.Context(), "source", "reports", transferOptions{force: tc.force, sync: true, dry: true, delete: true}, &dry); err != nil {
				t.Fatal(err)
			}
			if uploads != 0 || deletes != 0 {
				t.Fatal("dry run mutated the catalogue")
			}
			if tc.cached == "" && !tc.force && !strings.Contains(dry.String(), "create only") {
				t.Fatal("dry run hid create-only precondition")
			}
			err := client.putPath(t.Context(), "source", "reports", transferOptions{force: tc.force, sync: true, delete: true}, io.Discard)
			if (err == nil) != tc.success || uploads != 1 {
				t.Fatalf("sync uploads=%d error=%v", uploads, err)
			}
			if tc.success && deletes != 1 || !tc.success && deletes != 0 {
				t.Fatalf("sync deleted %d objects after success=%v", deletes, tc.success)
			}
		})
	}
}

func TestObjectsDirectoryRequiresRecursive(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("source", 0755); err != nil {
		t.Fatal(err)
	}
	calls := 0
	h := resourceTestHost(t, func(r *http.Request) *http.Response {
		calls++
		return jsonResponse(200, `{"items":[]}`)
	})
	for _, command := range []struct{ family, verb, destination string }{
		{"objects", "put", "run/files/"},
		{"objects", "sync", "run/files/"},
		{"output", "put", "files/"},
	} {
		args := []string{command.verb, "source", command.destination}
		if err := resourceCommand(t.Context(), h, command.family, args, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "--recursive") {
			t.Fatalf("%s %s: %v", command.family, command.verb, err)
		}
		if calls != 0 {
			t.Fatal("requested server before rejecting directory")
		}
	}
	for _, flag := range []string{"-r", "--recursive"} {
		if err := resourceCommand(t.Context(), h, "objects", []string{"put", "source", "run/files/", flag}, io.Discard, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
}

func TestObjectsSyncSkipsUnchangedAndOnlyDeletesExplicitly(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("source", 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("source/keep", []byte("same"), 0644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat("source/keep")
	if err != nil {
		t.Fatal(err)
	}
	stamp := info.ModTime().Add(time.Hour).UTC().Format(time.RFC3339Nano)
	uploads, deletes, lists := 0, 0, 0
	h := resourceTestHost(t, func(r *http.Request) *http.Response {
		switch r.Method {
		case "GET":
			lists++
			if !strings.HasSuffix(r.URL.Path, "/objects") {
				t.Fatalf("unexpected content/metadata read: %s", r.URL)
			}
			return jsonResponse(200, `{"items":[{"key":"prefix/keep","etag":"v1","kind":"file","mode":420,"size":4,"updatedAt":"`+stamp+`"},{"key":"prefix/extra","etag":"extra","kind":"file"}]}`)
		case "PUT":
			uploads++
			return jsonResponse(200, `{"key":"prefix/keep","etag":"v2","kind":"file"}`)
		case "DELETE":
			deletes++
			if r.Header.Get("If-Match") != `"extra"` {
				t.Fatal("missing delete version")
			}
			return jsonResponse(204, "")
		}
		t.Fatalf("unexpected request: %s", r.Method)
		return nil
	})
	c, _, _ := resourceAddress(h, "objects", "run/")
	for _, args := range [][]string{
		{"sync", "source", "run/prefix/", "-r"},
		{"sync", "source", "run/prefix/", "-r", "--delete", "--dry-run"},
	} {
		if err := resourceCommand(t.Context(), h, "objects", args, io.Discard, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	if uploads != 0 || deletes != 0 || lists != 2 {
		t.Fatalf("uploads=%d deletes=%d lists=%d", uploads, deletes, lists)
	}
	if etag, err := c.etag("prefix/keep", "source/keep"); err != nil || etag != "" {
		t.Fatal("sync adopted a version from a listing")
	}
	if err := resourceCommand(t.Context(), h, "objects", []string{"sync", "source", "run/prefix/", "--recursive", "--delete"}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	if deletes != 1 {
		t.Fatalf("deletes=%d", deletes)
	}
	if err := resourceCommand(t.Context(), h, "objects", []string{"put", "source/keep", "run/prefix/keep", "--force"}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	if uploads != 1 {
		t.Fatal("put skipped unchanged content")
	}
}

func TestObjectsSyncComparison(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("file", []byte("same"), 0644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat("file")
	if err != nil {
		t.Fatal(err)
	}
	base := objects.Object{Kind: objects.File, Size: 4, Mode: 0644, UpdatedAt: info.ModTime()}
	for _, tc := range []struct {
		name string
		edit func(*objects.Object)
		same bool
	}{
		{"unchanged", func(o *objects.Object) {}, true},
		{"unchanged chunked file", func(o *objects.Object) { o.Kind = objects.Chunked }, true},
		{"newer local", func(o *objects.Object) { o.UpdatedAt = o.UpdatedAt.Add(-time.Second) }, false},
		{"different size", func(o *objects.Object) { o.Size = 5 }, false},
		{"different mode", func(o *objects.Object) { o.Mode = 0600 }, false},
		{"different kind", func(o *objects.Object) { o.Kind = objects.Symlink }, false},
		{"unknown time", func(o *objects.Object) { o.UpdatedAt = time.Time{} }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			object := base
			tc.edit(&object)
			same, err := localUnchanged("file", object)
			if err != nil || same != tc.same {
				t.Fatalf("same=%v error=%v", same, err)
			}
		})
	}
	if err := os.Symlink("missing", "link"); err != nil {
		t.Fatal(err)
	}
	info, err = os.Lstat("link")
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"missing", "other"} {
		same, err := localUnchanged("link", objects.Object{Kind: objects.Symlink, Mode: uint32(info.Mode().Perm()), Target: target})
		if err != nil || same != (target == "missing") {
			t.Fatalf("link comparison: %v, %v", same, err)
		}
	}
}

func TestRecursiveTransfersHaveSeparateGroups(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("source", 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b"} {
		if err := os.WriteFile("source/"+name, []byte(name), 0644); err != nil {
			t.Fatal(err)
		}
	}
	var current string
	var calls int
	h := resourceTestHost(t, func(r *http.Request) *http.Response {
		q := r.URL.Query()
		group := objects.TransferGroup{ID: q.Get("groupId"), Operation: q.Get("groupOperation"), Root: q.Get("groupRoot")}
		if !group.Valid() || group.ID == "" || group.Operation != "put" || group.Root != "run/files/" {
			t.Fatalf("transfer group: %+v", group)
		}
		if current == "" {
			current = group.ID
		}
		if current != group.ID {
			t.Fatal("one command used several group IDs")
		}
		calls++
		return jsonResponse(200, `{"key":"file","etag":"v1"}`)
	})
	var previous string
	for range 2 {
		current, calls = "", 0
		if err := resourceCommand(t.Context(), h, "objects", []string{"put", "source", "run/files/", "-r", "--force"}, io.Discard, io.Discard); err != nil {
			t.Fatal(err)
		}
		if calls != 2 || current == previous {
			t.Fatalf("calls=%d group=%s previous=%s", calls, current, previous)
		}
		previous = current
	}
}

func TestInputGetFetchesEventAndKeyPath(t *testing.T) {
	t.Chdir(t.TempDir())
	h := resourceTestHost(t, func(r *http.Request) *http.Response {
		want := "/api/v1/jobRuns/job-1/input" + eventPath("2", "request.json")
		if r.URL.Path != want {
			t.Fatalf("path = %s, want %s", r.URL.Path, want)
		}
		if r.Method == http.MethodHead {
			return metaResponse(200, "v1", "file", 7, 0600)
		}
		return contentResponse(200, "v1", "file", "payload", 0600)
	})
	if err := resourceCommand(t.Context(), h, "input", []string{"get", "2/request.json", "out.json"}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("out.json")
	if err != nil || string(data) != "payload" {
		t.Fatalf("downloaded content = %q, err = %v", data, err)
	}
	info, err := os.Stat("out.json")
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("downloaded attachment mode = %v, want 0600", info.Mode().Perm())
	}
}

func TestObjectMetadataWritesJSON(t *testing.T) {
	for _, replace := range []bool{false, true} {
		method := http.MethodPatch
		if replace {
			method = http.MethodPut
		}
		handler, api := humatest.New(t)
		huma.Register(api, huma.Operation{OperationID: "metadata", Method: method, Path: "/api/v1/jobRuns/job-1/objects/{key}/metadata"},
			func(ctx context.Context, in *struct {
				Key  string `path:"key"`
				Body struct {
					Metadata map[string]string `json:"metadata"`
					Remove   []string          `json:"remove,omitempty"`
				}
			}) (*struct{ Body objects.Object }, error) {
				return &struct{ Body objects.Object }{Body: objects.Object{Metadata: in.Body.Metadata}}, nil
			})
		client := resourceTestHost(t, func(r *http.Request) *http.Response {
			recorded := httptest.NewRecorder()
			handler.ServeHTTP(recorded, r)
			return recorded.Result()
		})
		resources, _, _ := resourceAddress(client, "objects", "run/key")
		written, err := resources.writeMetadata(t.Context(), "key", map[string]string{"label": "value"}, nil, replace)
		if err != nil || written.Metadata["label"] != "value" {
			t.Fatalf("%s metadata: object=%+v error=%v", method, written, err)
		}
	}
}
