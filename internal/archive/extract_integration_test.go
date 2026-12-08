//go:build integration

package archive_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"code.kilantis.com/ordos/internal/archive"
)

// extract restores members into destination and returns the error.
func extract(t *testing.T, destination string, members ...member) error {
	t.Helper()
	content := archiveOf(t, members...)
	return archive.Extract(t.Context(), bytes.NewReader(content), destination, limits())
}

func TestExtractRefusesToLeaveTheDestination(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(root, "outside")
	destination := filepath.Join(root, "destination")
	build(t, root,
		spec{path: "outside/", mode: 0o755},
		spec{path: "outside/secret", content: "secret", mode: 0o600},
		spec{path: "destination/", mode: 0o755},
		spec{path: "destination/known", target: outside},
	)
	for name, members := range map[string][]member{
		"parent path":     {file("../escape", "x")},
		"archive link":    {link("added", outside), file("added/planted", "x")},
		"existing link":   {file("known/planted", "x")},
		"link as parent":  {directory("known/"), file("known/planted", "x")},
		"replace by tree": {directory("known/"), file("known/deep/planted", "x")},
	} {
		if err := extract(t, destination, members...); err == nil {
			t.Errorf("%s: extracted without error", name)
		}
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 1 {
		t.Fatalf("outside tree changed: %v, %v", entries, err)
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 2 {
		t.Fatalf("sibling entries changed: %v, %v", entries, err)
	}
}

func TestExtractRejectsUnsuitableDestinations(t *testing.T) {
	root := t.TempDir()
	build(t, root,
		spec{path: "tree/", mode: 0o755},
		spec{path: "file", content: "x", mode: 0o644},
		spec{path: "tolink", target: filepath.Join(root, "tree")},
	)
	for _, destination := range []string{filepath.Join(root, "file"), filepath.Join(root, "tolink")} {
		if err := extract(t, destination, file("planted", "x")); err == nil {
			t.Errorf("%s: extracted without error", destination)
		}
	}
	if entries, err := os.ReadDir(filepath.Join(root, "tree")); err != nil || len(entries) != 0 {
		t.Fatalf("link target changed: %v, %v", entries, err)
	}
}

func TestExtractMergesWithExistingEntries(t *testing.T) {
	root := t.TempDir()
	destination := filepath.Join(root, "destination")
	build(t, root,
		spec{path: "elsewhere", content: "kept", mode: 0o644},
		spec{path: "destination/", mode: 0o755},
		spec{path: "destination/keep.txt", content: "keep", mode: 0o644},
		spec{path: "destination/docs/", mode: 0o755},
		spec{path: "destination/docs/keep.md", content: "keep", mode: 0o644},
		spec{path: "destination/config", target: filepath.Join(root, "elsewhere")},
	)
	err := extract(t, destination,
		directory("docs/"),
		file("docs/added.md", "added"),
		file("config", "replaced"),
		link("pointer", "docs/added.md"),
	)
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	for name, want := range map[string]string{"keep.txt": "keep", "docs/keep.md": "keep", "docs/added.md": "added", "config": "replaced"} {
		content, err := os.ReadFile(filepath.Join(destination, filepath.FromSlash(name)))
		if err != nil || string(content) != want {
			t.Errorf("%s: got %q (%v), want %q", name, content, err, want)
		}
	}
	// The link was replaced by rename, so the file it pointed at is untouched.
	if content, err := os.ReadFile(filepath.Join(root, "elsewhere")); err != nil || string(content) != "kept" {
		t.Errorf("link target: got %q (%v), want %q", content, err, "kept")
	}
	if target, err := os.Readlink(filepath.Join(destination, "pointer")); err != nil || target != "docs/added.md" {
		t.Errorf("pointer: got %q (%v), want %q", target, err, "docs/added.md")
	}
}

func TestExtractRejectsCollisions(t *testing.T) {
	root := t.TempDir()
	build(t, root,
		spec{path: "data", content: "file", mode: 0o644},
		spec{path: "docs/", mode: 0o755},
	)
	for name, members := range map[string][]member{
		"file where the archive has a directory": {directory("data/"), file("data/inner", "x")},
		"directory where the archive has a file": {file("docs", "x")},
	} {
		if err := extract(t, root, members...); err == nil {
			t.Errorf("%s: extracted without error", name)
		}
	}
	if content, err := os.ReadFile(filepath.Join(root, "data")); err != nil || string(content) != "file" {
		t.Errorf("data: got %q (%v), want %q", content, err, "file")
	}
}

func TestExtractStagesBeforeTouchingTheDestination(t *testing.T) {
	root := t.TempDir()
	build(t, root, spec{path: "keep.txt", content: "keep", mode: 0o644})
	if err := extract(t, root, file("added", "added"), file("../escape", "x")); err == nil {
		t.Fatal("extracted an invalid archive without error")
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 || entries[0].Name() != "keep.txt" {
		t.Fatalf("destination changed: %v, %v", entries, err)
	}
}

func TestExtractCreatesAMissingDestination(t *testing.T) {
	destination := filepath.Join(t.TempDir(), "made", "up")
	if err := extract(t, destination, directory("docs/"), file("docs/readme.md", "read me")); err != nil {
		t.Fatalf("extract: %v", err)
	}
	if content, err := os.ReadFile(filepath.Join(destination, "docs", "readme.md")); err != nil || string(content) != "read me" {
		t.Fatalf("got %q (%v), want %q", content, err, "read me")
	}
}

func TestExtractReplacesFilesInReadOnlyDirectories(t *testing.T) {
	root := t.TempDir()
	locked := filepath.Join(root, "locked")
	defer os.Chmod(locked, 0755)
	dir := directory("locked/")
	dir.mode = 0555
	// Header order must not prevent restoring a read-only parent.
	for _, contents := range []string{"first", "second"} {
		if err := extract(t, root, file("locked/file", contents), dir); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(locked, "file"))
		if err != nil || string(data) != contents {
			t.Fatalf("file: %q %v", data, err)
		}
		info, err := os.Stat(locked)
		if err != nil || info.Mode().Perm() != 0555 {
			t.Fatalf("directory permissions: %v %v", info, err)
		}
	}
	// A merge failure must also restore the directory permissions.
	if err := os.Mkdir(filepath.Join(root, "collision"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := extract(t, root, dir, file("collision", "cannot replace directory")); err == nil {
		t.Fatal("expected collision")
	}
	info, err := os.Stat(locked)
	if err != nil || info.Mode().Perm() != 0555 {
		t.Fatalf("permissions after failure: %v %v", info, err)
	}
}
