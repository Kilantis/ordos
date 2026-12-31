//go:build integration

package disk

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestOpen_RemovesInterruptedUploads(t *testing.T) {
	root := t.TempDir()
	s, err := Open(root, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Put(t.Context(), "run/kept", bytes.NewBufferString("keep"), 4); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".upload-abandoned", "12345678", "unrelated"} {
		if err := os.WriteFile(filepath.Join(root, filesDirectory, name), []byte("partial"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(root, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, name := range []string{".upload-abandoned", "12345678"} {
		if _, err := os.Stat(filepath.Join(root, filesDirectory, name)); !os.IsNotExist(err) {
			t.Fatalf("temporary %s remains: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, filesDirectory, "unrelated")); err != nil {
		t.Fatal("removed unrelated file:", err)
	}
	reader, _, err := s.Get(t.Context(), "run/kept")
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	content, err := io.ReadAll(reader)
	if err != nil || string(content) != "keep" {
		t.Fatalf("stored object = %q, %v", content, err)
	}
}

func TestOpenRejectsPartialRestore(t *testing.T) {
	for _, missing := range []string{filesDirectory, indexFilename} {
		t.Run(missing, func(t *testing.T) {
			root := t.TempDir()
			s, err := Open(root, 0)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Put(t.Context(), "run/kept", bytes.NewBufferString("keep"), 4); err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(root, missing)
			if err := os.Rename(path, path+".backup"); err != nil {
				t.Fatal(err)
			}
			if reopened, err := Open(root, 0); err == nil {
				reopened.Close()
				t.Fatal("opened an incomplete store")
			}
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Fatalf("recreated %s: %v", missing, err)
			}
			if err := os.Rename(path+".backup", path); err != nil {
				t.Fatal(err)
			}
			recovered, err := Open(root, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer recovered.Close()
			keys, err := recovered.Keys(t.Context(), "run")
			if err != nil || len(keys) != 1 || keys[0] != "run/kept" {
				t.Fatalf("restored keys %v: %v", keys, err)
			}
			reader, _, err := recovered.Get(t.Context(), keys[0])
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			data, err := io.ReadAll(reader)
			if err != nil || string(data) != "keep" {
				t.Fatalf("restored bytes %q: %v", data, err)
			}
		})
	}
}
