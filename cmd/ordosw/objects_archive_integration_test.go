//go:build integration

package main

import (
	"archive/tar"
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/archive"
)

func TestObjectsArchiveRoundTrip(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("source", 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("source/file", []byte("original"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../missing", "source/link"); err != nil {
		t.Fatal(err)
	}
	var original bytes.Buffer
	if err := archive.Pack(t.Context(), &original, "source", false, ""); err != nil {
		t.Fatal(err)
	}
	var conditions []string
	var downloads, uploads int
	h := resourceTestHost(t, func(r *http.Request) *http.Response {
		if !strings.HasSuffix(r.URL.Path, keyPath("bundle.tar")) {
			t.Errorf("unexpected object address: %s", r.URL)
		}
		switch r.Method {
		case http.MethodHead:
			return metaResponse(200, "v1", "chunked", int64(original.Len()), 0644)
		case http.MethodGet:
			downloads++
			if r.Header.Get("If-Match") != `"v1"` {
				t.Error("download not pinned")
			}
			return contentResponse(200, "v1", "chunked", original.String(), 0644)
		}
		uploads++
		conditions = append(conditions, r.Header.Get("If-Match")+"/"+r.Header.Get("If-None-Match"))
		content, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		reader := tar.NewReader(bytes.NewReader(content))
		seen := map[string]bool{}
		for {
			header, err := reader.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			seen[header.Name] = true
			switch header.Name {
			case "file":
				body, _ := io.ReadAll(reader)
				if string(body) != "edited" {
					t.Errorf("file: %q", body)
				}
			case "link":
				if header.Typeflag != tar.TypeSymlink || header.Linkname != "../missing" {
					t.Errorf("link: %+v", header)
				}
			default:
				t.Errorf("unexpected archive member: %s", header.Name)
			}
		}
		if len(seen) != 2 {
			t.Errorf("archive members: %v", seen)
		}
		return jsonResponse(200, `{"key":"bundle.tar","etag":"v2","kind":"file"}`)
	})
	if err := resourceCommand(t.Context(), h, "objects", []string{"get", "run/bundle.tar", "copy", "--extract"}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("copy/file", []byte("edited"), 0644); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := resourceCommand(t.Context(), h, "objects", []string{"put", "copy", "run/bundle.tar", "--archive"}, io.Discard, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	if downloads != 1 || uploads != 2 {
		t.Fatalf("content requests: %d downloads, %d uploads", downloads, uploads)
	}
	if strings.Join(conditions, ",") != `"v1"/,"v2"/` {
		t.Fatalf("conditions: %v", conditions)
	}
}

func TestObjectsArchiveFlags(t *testing.T) {
	h := resourceTestHost(t, func(r *http.Request) *http.Response { t.Fatalf("unexpected request: %s", r.URL); return nil })
	for _, args := range [][]string{
		{"put", ".", "run/bundle", "--archive"},
		{"put", ".", "run/bundle.tar", "--archive", "-r"},
		{"get", "run/bundle.tar", "out", "--extract", "-r"},
		{"get", "run/bundle.tar", "out", "--extract", "--offset", "1"},
		{"get", "run/bundle.tar", "out", "--extract", "--max-archive-entries", "0"},
		{"get", "run/bundle.tar", "-", "--extract"},
	} {
		if err := resourceCommand(t.Context(), h, "objects", args, io.Discard, io.Discard); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}

func TestArchiveDownloadRejectsSymlinkParent(t *testing.T) {
	t.Chdir(t.TempDir())
	outside := t.TempDir()
	if err := os.Symlink(outside, "redirect"); err != nil {
		t.Fatal(err)
	}
	var bundle bytes.Buffer
	writer := tar.NewWriter(&bundle)
	if err := writer.WriteHeader(&tar.Header{Name: "file", Mode: 0600, Size: 4}); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write([]byte("data")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	client := resourceTestHost(t, func(r *http.Request) *http.Response {
		if r.Method == http.MethodHead {
			return metaResponse(200, "v1", "file", int64(bundle.Len()), 0600)
		}
		return contentResponse(200, "v1", "file", bundle.String(), 0600)
	})
	for _, family := range []string{"objects", "input"} {
		c := resourceClient{host: client, endpoint: family}
		err := c.extractArchive(t.Context(), "/bundle", "bundle", "redirect/destination", archive.Limits{Bytes: 1 << 20, Entries: 10})
		if err == nil || !strings.Contains(err.Error(), "parent") {
			t.Fatalf("%s accepted symlink parent: %v", family, err)
		}
		assertAbsent(t, filepath.Join(outside, "destination"))
	}
}
