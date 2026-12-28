//go:build integration

package ordoscli

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestSettingsCommands_ReadAndMergePatchFile(t *testing.T) {
	transport, output, err := callOrdos(t, []answer{{status: http.StatusOK, body: `{"maxConcurrentJobs":4,"artifactMaxMiB":64}`}}, "settings", "read")
	if err != nil {
		t.Fatal(err)
	}
	if transport.requests[0].Method != http.MethodGet || transport.requests[0].URL.Path != "/api/v1/settings" || !json.Valid([]byte(output)) {
		t.Fatalf("settings read: %v %s", transport.requests[0], output)
	}
	file := filepath.Join(t.TempDir(), "settings.json")
	const patch = `{"maxConcurrentJobs":2,"limits":{"job":"0s"}}`
	if err := os.WriteFile(file, []byte(patch), 0o600); err != nil {
		t.Fatal(err)
	}
	transport, output, err = callOrdos(t, []answer{{status: http.StatusOK, body: patch}}, "settings", "update", "--file", file)
	if err != nil {
		t.Fatal(err)
	}
	if transport.requests[0].Method != http.MethodPatch || transport.requests[0].URL.Path != "/api/v1/settings" || transport.bodies[0] != patch || !json.Valid([]byte(output)) {
		t.Fatalf("settings update sent %s: %s", transport.requests[0].Method, transport.bodies[0])
	}
	if err := os.WriteFile(file, []byte(`not JSON`), 0o600); err != nil {
		t.Fatal(err)
	}
	transport, _, err = callOrdos(t, nil, "settings", "update", "--file", file)
	if err == nil || len(transport.requests) != 0 {
		t.Fatal("invalid patch reached API")
	}
}
