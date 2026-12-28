//go:build integration

package ordoscli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStartRun_EventFile(t *testing.T) {
	// Event content comes from a file and must survive JSON request encoding.
	at := filepath.Join(t.TempDir(), "event.json")
	if err := os.WriteFile(at, []byte(`{"ref":"main"}`), 0o600); err != nil {
		t.Fatalf("write event fixture: %v", err)
	}
	transport, _, err := callOrdos(t, nil,
		"run", "start", "build", "--element", "branch", "--id", "main", "--event", "pushed", "--body", at)
	if err != nil {
		t.Fatalf("start run with event file: %v", err)
	}
	want := `{"workflow":"build","element":{"type":"branch","id":"main"},"event":{"name":"pushed","content":"{\"ref\":\"main\"}"}}`
	if transport.bodies[0] != want {
		t.Errorf("want %s, got %s", want, transport.bodies[0])
	}
}

func TestStartRun_MissingEventFile(t *testing.T) {
	// A missing body file must identify its path and prevent any API request.
	at := filepath.Join(t.TempDir(), "missing.json")
	transport, _, err := callOrdos(t, nil,
		"run", "start", "build", "--element", "branch", "--id", "main", "--event", "pushed", "--body", at)
	if err == nil {
		t.Fatal("want a refusal, got none")
	}
	if !strings.Contains(err.Error(), at) {
		t.Errorf("error %q omits missing file path %q", err.Error(), at)
	}
	if len(transport.requests) != 0 {
		t.Errorf("want no requests, got %d", len(transport.requests))
	}
}
