//go:build integration

package archive_test

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"code.kilantis.com/ordos/internal/archive"
)

// spec describes one entry of a tree on disk. A path ending in "/" is a
// directory, a nonempty target makes a symbolic link.
type spec struct {
	path, content, target string
	mode                  fs.FileMode
}

// build creates the described entries below root, in order.
func build(t *testing.T, root string, entries ...spec) {
	t.Helper()
	for _, entry := range entries {
		name := filepath.Join(root, filepath.FromSlash(entry.path))
		switch {
		case entry.target != "":
			if err := os.Symlink(entry.target, name); err != nil {
				t.Fatalf("link %s: %v", entry.path, err)
			}
			continue
		case entry.path[len(entry.path)-1] == '/':
			if err := os.MkdirAll(name, 0o755); err != nil {
				t.Fatalf("directory %s: %v", entry.path, err)
			}
		default:
			if err := os.WriteFile(name, []byte(entry.content), entry.mode); err != nil {
				t.Fatalf("file %s: %v", entry.path, err)
			}
		}
		// Writing applies the process umask, so set the wanted mode directly.
		if err := os.Chmod(name, entry.mode); err != nil {
			t.Fatalf("mode %s: %v", entry.path, err)
		}
	}
}

// record is the observable state of one tree entry. Link modes and times are
// left out: an archive carries neither.
type record struct {
	mode     fs.FileMode
	content  string
	target   string
	modified int64
}

// snapshot reads the tree below root, keyed by slash-separated relative path.
func snapshot(t *testing.T, root string) map[string]record {
	t.Helper()
	entries := map[string]record{}
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, name)
		if err != nil || relative == "." {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		key := filepath.ToSlash(relative)
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(name)
			entries[key] = record{target: target}
			return err
		case info.IsDir():
			entries[key] = record{mode: info.Mode().Perm(), modified: info.ModTime().Unix()}
			return nil
		}
		content, err := os.ReadFile(name)
		entries[key] = record{mode: info.Mode().Perm(), content: string(content), modified: info.ModTime().Unix()}
		return err
	})
	if err != nil {
		t.Fatalf("snapshot %s: %v", root, err)
	}
	return entries
}

func compare(t *testing.T, got, want map[string]record) {
	t.Helper()
	for name, wanted := range want {
		if found, ok := got[name]; !ok {
			t.Errorf("%s is missing", name)
		} else if found != wanted {
			t.Errorf("%s: got %+v, want %+v", name, found, wanted)
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("%s is unexpected", name)
		}
	}
}

// source builds the tree used by the round trip tests and returns its path.
func source(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	build(t, root,
		spec{path: "bin/", mode: 0o755},
		spec{path: "bin/tool.sh", content: "#!/bin/sh\necho hello\n", mode: 0o755},
		spec{path: "docs/", mode: 0o750},
		spec{path: "docs/readme.md", content: "read me", mode: 0o640},
		spec{path: "docs/empty/", mode: 0o755},
		spec{path: "docs/nearby", target: "readme.md"},
		spec{path: "outside", target: "/etc/hosts"},
		spec{path: ".ordos/", mode: 0o755},
		spec{path: ".ordos/objects/", mode: 0o700},
		spec{path: ".ordos/objects/state.db", content: "local state", mode: 0o600},
	)
	return root
}

func TestPackAndExtractRestoreTheTree(t *testing.T) {
	for _, compressed := range []bool{false, true} {
		t.Run(map[bool]string{false: "plain", true: "gzip"}[compressed], func(t *testing.T) {
			root := source(t)
			exclude := filepath.Join(root, ".ordos", "objects")
			var content bytes.Buffer
			if err := archive.Pack(t.Context(), &content, root, compressed, exclude); err != nil {
				t.Fatalf("pack: %v", err)
			}
			destination := filepath.Join(t.TempDir(), "restored")
			if err := archive.Extract(t.Context(), bytes.NewReader(content.Bytes()), destination, limits()); err != nil {
				t.Fatalf("extract: %v", err)
			}
			want := snapshot(t, root)
			delete(want, ".ordos/objects")
			delete(want, ".ordos/objects/state.db")
			compare(t, snapshot(t, destination), want)
		})
	}
}

func TestPackIsDeterministic(t *testing.T) {
	root := source(t)
	var first, second bytes.Buffer
	for _, output := range []*bytes.Buffer{&first, &second} {
		if err := archive.Pack(t.Context(), output, root, false, ""); err != nil {
			t.Fatalf("pack: %v", err)
		}
	}
	if !bytes.Equal(first.Bytes(), second.Bytes()) {
		t.Error("packing the same tree twice produced different streams")
	}
}

func TestPackRejectsUnsuitableSources(t *testing.T) {
	root := t.TempDir()
	build(t, root,
		spec{path: "tree/", mode: 0o755},
		spec{path: "file", content: "x", mode: 0o644},
		spec{path: "tolink", target: filepath.Join(root, "tree")},
	)
	for name, test := range map[string]struct{ source, exclude string }{
		"regular file":     {filepath.Join(root, "file"), ""},
		"symbolic link":    {filepath.Join(root, "tolink"), ""},
		"missing":          {filepath.Join(root, "absent"), ""},
		"relative exclude": {filepath.Join(root, "tree"), "state"},
	} {
		if err := archive.Pack(t.Context(), &bytes.Buffer{}, test.source, false, test.exclude); err == nil {
			t.Errorf("%s: packed without error", name)
		}
	}
}

func TestPackStopsWhenCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := archive.Pack(ctx, &bytes.Buffer{}, source(t), false, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want %v", err, context.Canceled)
	}
}

func TestPackRejectsNamesThatCannotBeRestored(t *testing.T) {
	root := t.TempDir()
	build(t, root, spec{path: "c:notes", content: "keep", mode: 0600})
	if err := archive.Pack(t.Context(), &bytes.Buffer{}, root, false, ""); err == nil {
		t.Fatal("packed an unrestorable archive")
	}
}
