//go:build integration

package ordoscli

import (
	"archive/zip"
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDefinitionsExport_WritesTheCurrentVersionAsAFolder(t *testing.T) {
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	for name, content := range map[string]string{"workflows/team/build/workflow.yaml": "type: workflow\nid: team/build\nworkflow: {}\n", "workflows/team/build/jobs/workflow.yaml": "type: workflow\nid: team/build\njobs: {}\n", "workflows/build/workflow.yaml": "type: workflow\nid: build\nworkflow: {}\n", "workflows/build/jobs/check.yaml": "type: workflow\nid: build\njobs: {}\n", "assets/skills/SKILL.md": "# Skill"} {
		file, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(t.TempDir(), "project")
	transport, output, err := callOrdos(t, []answer{
		{status: http.StatusOK, body: `{"items":[{"version":4,"publishedAt":"2026-10-14T09:30:00Z","author":"alice","metadata":{}}]}`},
		{status: http.StatusOK, body: archive.String()},
	}, "definitions", "export", "--output", directory)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"GET /api/v1/definitions/versions?limit=1", "GET /api/v1/definitions/versions/4:export"}; !slices.Equal(calls(transport), want) {
		t.Fatalf("requests = %q, want %q", calls(transport), want)
	}
	if data, err := os.ReadFile(filepath.Join(directory, "assets", "skills", "SKILL.md")); err != nil || string(data) != "# Skill" {
		t.Fatalf("asset = %q, %v", data, err)
	}
	if !strings.Contains(output, "version 4 written to "+directory+": 2 workflows, 0 triggers, 0 project prompts, 1 assets") {
		t.Fatalf("output = %s", output)
	}
	if _, _, err := callOrdos(t, nil, "definitions", "export", "--output", directory); err == nil || !strings.Contains(err.Error(), "not empty") {
		t.Fatalf("export into a non-empty directory: %v", err)
	}
}
