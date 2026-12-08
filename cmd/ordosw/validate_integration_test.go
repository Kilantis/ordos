//go:build integration

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateLocalKnowledge(t *testing.T) {
	root := t.TempDir()
	schema := filepath.Join(root, "schema.yaml")
	if err := os.WriteFile(schema, []byte("type: object\nrequired: [reply]\nadditionalProperties: false\nproperties:\n  reply:\n    $ref: text.yaml\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "text.yaml"), []byte("type: string\nminLength: 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, body string
		want       int
	}{
		{"valid-json", `{"reply":"ok"}`, 0},
		{"valid-yaml", "reply: ok", 0},
		{"wrong-type", "reply: 42", 1},
		{"missing", "{}", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var errs bytes.Buffer
			code := runValidate([]string{"-", "--schema", schema}, strings.NewReader(tc.body), &errs)
			if code != tc.want {
				t.Fatalf("exit=%d: %s", code, errs.String())
			}
			if code == 0 && errs.Len() != 0 {
				t.Fatal(errs.String())
			}
			if code != 0 && !strings.Contains(errs.String(), "reply") {
				t.Fatalf("missing field diagnostic: %s", errs.String())
			}
		})
	}
	entry := filepath.Join(root, "response.json")
	if err := os.WriteFile(entry, []byte(`{"reply":"ok"}`), 0600); err != nil {
		t.Fatal(err)
	}
	var errs bytes.Buffer
	code := run(t.Context(), []string{"validate", entry, "--schema", schema}, func(string) string { t.Fatal("validation accessed ordos environment"); return "" }, &errs)
	if code != 0 {
		t.Fatal(errs.String())
	}
}

func TestValidateSchemaErrors(t *testing.T) {
	for _, body := range []string{`{"type":"nonsense"}`, `{"$ref":"https://example.invalid/schema"}`, `{"$ref":"missing.yaml"}`} {
		t.Run(body, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "schema.json")
			if err := os.WriteFile(path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			var errs bytes.Buffer
			if code := runValidate([]string{"-", "--schema", path}, strings.NewReader(`{}`), &errs); code != 1 || !strings.Contains(errs.String(), "schema") {
				t.Fatalf("exit=%d: %s", code, errs.String())
			}
		})
	}
}
