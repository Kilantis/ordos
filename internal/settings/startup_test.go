//go:build integration

package settings

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExplicitConfigKeepsRelativePathsFromWorkingDirectory(t *testing.T) {
	cwd := t.TempDir()
	elsewhere := t.TempDir()
	t.Chdir(cwd)
	config := filepath.Join(elsewhere, "server.yaml")
	if err := os.WriteFile(config, []byte("listen: 127.0.0.1:8080\napi-url: http://localhost:8080\nhttps: false\ndata-directory: state\nsecrets-file: private.yaml\nproject-id: ordos\ndriver:\n  docker: {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("private.yaml", []byte("master-key: YWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWE=\ninitial-password: initial private password\n"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	if got.Database.Path != filepath.Join("state", "ordos.db") || got.Store.Disk == nil || got.Store.Disk.Path != filepath.Join("state", "store") || got.InitialPassword != "initial private password" {
		t.Fatalf("unexpected paths or credentials: database=%q store=%+v", got.Database.Path, got.Store)
	}
	if _, err := os.Stat("state"); !os.IsNotExist(err) {
		t.Fatalf("validation created data: %v", err)
	}
}
