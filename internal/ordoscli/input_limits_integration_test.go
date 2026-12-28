//go:build integration

package ordoscli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/definitions/folder"
)

func TestDefinitionSyncBoundsAccumulationBeforeAddingAnotherFile(t *testing.T) {
	directory := t.TempDir()
	file := filepath.Join(directory, "new.json")
	if err := os.WriteFile(file, []byte(`{"type":"workflow","id":"new","workflow":{},"steps":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	collections := map[string]map[string]json.RawMessage{"workflows": {"existing": json.RawMessage(`{"text":"` + strings.Repeat("x", maxDefinitionsDraftBytes-20) + `"}`)}, "triggers": {}}
	_, err := readDefinitionsDirectory(directory, collections)
	if err == nil || !strings.Contains(err.Error(), "API request limit") {
		t.Fatalf("expected accumulated limit, got %v", err)
	}
	if _, added := collections["workflows"]["new"]; added {
		t.Fatal("oversized definition added before checking budget")
	}
}

func TestRunBodyRejectsOversizedLocalFileBeforeHTTP(t *testing.T) {
	file := filepath.Join(t.TempDir(), "body")
	if err := os.WriteFile(file, bytes.Repeat([]byte("x"), (64<<10)+1), 0600); err != nil {
		t.Fatal(err)
	}
	err := run(context.Background(), &client{}, []string{"run", "start", "build", "--element", "repo", "--id", "one", "--event", "push", "--body", file}, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "64 KiB") {
		t.Fatalf("expected local size error before unconfigured HTTP client, got %v", err)
	}
}

func TestSyncCombinesProjectContext(t *testing.T) {
	directory := writeFolder(t, "a.json", `{"type":"project","context":["first"]}`, "b.json", `{"type":"prompts","context":["second"]}`)
	context, err := readDefinitionsDirectory(directory, map[string]map[string]json.RawMessage{"workflows": {}, "triggers": {}})
	if err != nil || string(context) != `["first","second"]` {
		t.Fatalf("combined context = %s, %v", context, err)
	}
}

func TestAssemblyBoundsProjectFiles(t *testing.T) {
	oversized := strings.Repeat("x", folder.MaxFileBytes)
	for _, kind := range []string{"variables", "prompts"} {
		t.Run(kind, func(t *testing.T) {
			directory := t.TempDir()
			var variables folder.VariableSet
			var project folder.Project
			if kind == "variables" {
				variables.Variables = map[string]definitions.Variable{"large": definitions.Plain(oversized)}
			} else {
				project.Prompts = map[string]string{"large": oversized}
			}
			err := writeAssembly(io.Discard, directory, nil, variables, project, nil)
			if err == nil || !strings.Contains(err.Error(), "file limit") {
				t.Fatalf("expected size error, got %v", err)
			}
			entries, err := os.ReadDir(directory)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Fatalf("wrote files before validation: %v", entries)
			}
		})
	}
}
