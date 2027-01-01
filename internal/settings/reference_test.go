//go:build integration

package settings_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"code.kilantis.com/ordos/internal/settings"
)

func TestRead_ConfigurationExamples(t *testing.T) {
	dir := t.TempDir()
	for from, to := range map[string]string{"config.yaml": "config.yaml", "secrets.yaml": "secrets.yaml"} {
		content, err := os.ReadFile(filepath.Join("..", "..", "examples", from))
		if err != nil {
			t.Fatal(err)
		}
		if from == "secrets.yaml" {
			content = bytes.Replace(content, []byte("master-key:"), []byte("master-key: AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="), 1)
		}
		if err := os.WriteFile(filepath.Join(dir, to), content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := settings.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Store.Bucket != "ordos" || got.Database.Path != "data/ordos.db" || got.APIURL != "https://ordos.example.net" {
		t.Fatal("incorrect example configuration")
	}
}
