//go:build integration

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWorkersFromDistribution(t *testing.T) {
	directory := t.TempDir()
	for _, platform := range []string{"linux-amd64", "linux-arm64", "darwin-arm64"} {
		path := filepath.Join(directory, platform)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "ordosw"), []byte(platform), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("ORDOS_WORKERS_DIR", directory)
	t.Chdir(t.TempDir())
	workers, err := loadWorkers()
	if err != nil {
		t.Fatal(err)
	}
	for key, expected := range map[string]string{"amd64": "linux-amd64", "arm64": "linux-arm64", "darwin-arm64": "darwin-arm64"} {
		data, err := workers.ReadWorker(t.Context(), key)
		if err != nil || string(data) != expected {
			t.Fatalf("%s: %q, %v", key, data, err)
		}
	}
	if _, err := workers.ReadWorker(t.Context(), "unknown"); err == nil {
		t.Fatal("unknown worker accepted")
	}
}
