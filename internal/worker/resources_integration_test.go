//go:build integration

package worker

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func resourceArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var content bytes.Buffer
	compressed := gzip.NewWriter(&content)
	archive := tar.NewWriter(compressed)
	for name, text := range files {
		mode := int64(0o444)
		if strings.HasSuffix(name, ".sh") {
			mode = 0o555
		}
		if err := archive.WriteHeader(&tar.Header{Name: name, Size: int64(len(text)), Mode: mode}); err != nil {
			t.Fatal(err)
		}
		if _, err := archive.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := compressed.Close(); err != nil {
		t.Fatal(err)
	}
	return content.Bytes()
}

func TestRun_PlacesResourcesReadOnly(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	complete := resourceArchive(t, map[string]string{"skills/review/SKILL.md": "review", "bin/check.sh": "echo checked\n", "guide.md": "guide"})
	// The first transfer breaks and starts again.
	host := &testHost{resources: [][]byte{complete[:len(complete)/2], complete}}
	outside := filepath.Join(home, "elsewhere", "check.sh")
	job := testJob(`"$HOME/elsewhere/check.sh"`)
	job.ResourceFiles = map[string]string{"~/skills/": "skills/", "~/kit": "/", outside: "bin/check.sh"}
	// A file of the job replaces the resource it finds there.
	job.Files = map[string]string{"~/kit/guide.md": "own guide"}
	if err := runFixture(t.Context(), job, host); err != nil {
		t.Fatal(err)
	}
	if result := outcome(t, host); result.Status == nil || *result.Status != 0 {
		t.Fatalf("outcome = %+v", result)
	}
	for name, want := range map[string]struct {
		text string
		mode os.FileMode
	}{
		"skills/review/SKILL.md":     {"review", 0o444},
		"kit/skills/review/SKILL.md": {"review", 0o444},
		"kit/bin/check.sh":           {"echo checked\n", 0o555},
		"kit/guide.md":               {"own guide", 0o644},
		"elsewhere/check.sh":         {"echo checked\n", 0o555},
	} {
		path := filepath.Join(home, name)
		text, err := os.ReadFile(path)
		if err != nil || string(text) != want.text {
			t.Errorf("%s = %q, %v; want %q", name, text, err, want.text)
			continue
		}
		if info, err := os.Stat(path); err != nil {
			t.Error(err)
		} else if info.Mode().Perm() != want.mode {
			t.Errorf("%s has mode %v, %v; want %v", name, info.Mode().Perm(), err, want.mode)
		}
	}
}

func TestRun_MissingResourceEndsTheJob(t *testing.T) {
	for name, tc := range map[string]struct {
		files    map[string]string
		declared map[string]string
		reason   string
	}{
		"no file under the prefix":          {map[string]string{"guide.md": "guide"}, map[string]string{"skills": "skills/"}, `no resource at "skills/"`},
		"a path outside the destination":    {map[string]string{"skills/../../escape": "x"}, map[string]string{"skills": "skills/"}, `no resource at "skills/"`},
		"overlapping destinations":          {map[string]string{"a/guide": "first", "b/guide": "second"}, map[string]string{"kit/": "a/", "./kit": "b/"}, "both target"},
		"a destination that is a directory": {map[string]string{"guide.md": "guide"}, map[string]string{"taken": "guide.md"}, "not a regular file"},
	} {
		t.Run(name, func(t *testing.T) {
			work := t.TempDir()
			t.Chdir(work)
			if err := os.Mkdir("taken", 0o700); err != nil {
				t.Fatal(err)
			}
			host := &testHost{resources: [][]byte{resourceArchive(t, tc.files)}}
			job := testJob("touch ran")
			job.ResourceFiles = tc.declared
			if err := runFixture(t.Context(), job, host); err != nil {
				t.Fatal(err)
			}
			if result := outcome(t, host); !strings.Contains(result.Failed, tc.reason) {
				t.Errorf("outcome = %+v, want a failure with %q", result, tc.reason)
			}
			if _, err := os.Stat("ran"); err == nil {
				t.Error("the commands ran without their resources")
			}
		})
	}
}

func TestResources_ChecksTheGzipTrailer(t *testing.T) {
	t.Chdir(t.TempDir())
	data := resourceArchive(t, map[string]string{"guide": "review"})
	data[len(data)-8] ^= 1
	if err := extractResources(bytes.NewReader(data), map[string]string{"guide": "guide"}); err != gzip.ErrChecksum {
		t.Fatalf("corrupted archive: %v", err)
	}
}
