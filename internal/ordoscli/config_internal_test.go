//go:build integration

package ordoscli

import (
	"encoding/json"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/api"
)

// writeConfig writes name, content pairs into a new directory.
func writeConfig(t *testing.T, pairs ...string) string {
	t.Helper()
	directory := t.TempDir()
	for at := 0; at+1 < len(pairs); at += 2 {
		path := filepath.Join(directory, pairs[at])
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(pairs[at+1]), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return directory
}

func TestConfigSync_SendsTheFilesAndOnlyTheValuesTheyReference(t *testing.T) {
	directory := writeConfig(t,
		"secrets.yaml", "type: secrets\nsecrets:\n  gitlab-token:\n  signing-key: {file: keys/signing.pem}\n",
		"parameters.yaml", "type: parameters\nparameters:\n  channel: '#builds'\n  tracker-url: {env: ORDOS_TEST_TRACKER}\n",
		"keys/signing.pem", "-----BEGIN-----\n",
		"notes.txt", "not configuration",
		".env", "GITLAB_TOKEN=glpat-1\nUNRELATED=must-not-be-sent\n",
	)
	t.Setenv("ORDOS_TEST_TRACKER", "https://tracker:8443")
	t.Setenv("GITLAB_TOKEN", "from-the-environment")
	reply := `{"changes":[{"subject":"secrets","name":"gitlab-token","change":"created"},{"subject":"execution","name":"maxConcurrentJobs","change":"updated","before":"4","after":"8"}],"missing":[],"applied":true}`
	transport, output, err := callOrdos(t, []answer{{status: http.StatusOK, body: reply}},
		"config", "sync", directory, "--env-file", filepath.Join(directory, ".env"), "--replace", "--ignore", "parameters/manual,secrets/old", "--ignore", "execution/limits.job")
	if err != nil {
		t.Fatal(err)
	}
	if len(transport.requests) != 1 || transport.requests[0].Method != http.MethodPost || transport.requests[0].URL.Path != "/api/v1/configuration:sync" {
		t.Fatalf("requests = %q", calls(transport))
	}
	var sent api.ConfigurationSync
	if err := json.Unmarshal([]byte(transport.bodies[0]), &sent); err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(sent.Files)); !slices.Equal(got, []string{"parameters.yaml", "secrets.yaml"}) {
		t.Errorf("files = %v", got)
	}
	if want := map[string]string{"GITLAB_TOKEN": "glpat-1", "ORDOS_TEST_TRACKER": "https://tracker:8443"}; !maps.Equal(sent.Environment, want) {
		t.Errorf("environment = %v, want only the referenced values, --env-file first", sent.Environment)
	}
	if want := map[string]string{"keys/signing.pem": "-----BEGIN-----\n"}; !maps.Equal(sent.Attachments, want) {
		t.Errorf("attachments = %v", sent.Attachments)
	}
	if !sent.Replace || sent.DryRun || !slices.Equal(sent.Ignore, []string{"parameters/manual,secrets/old", "execution/limits.job"}) {
		t.Errorf("options = %+v", sent)
	}
	for _, line := range []string{"secrets    gitlab-token       created", "execution  maxConcurrentJobs  4 → 8"} {
		if !strings.Contains(output, line) {
			t.Errorf("output lacks %q:\n%s", line, output)
		}
	}
}

func TestConfigSync_ReportsMissingValues(t *testing.T) {
	directory := writeConfig(t, "secrets.yaml", "type: secrets\nsecrets: [board-token]\n")
	reply := `{"changes":[],"missing":[{"subject":"secrets","name":"board-token","problem":"no value in BOARD_TOKEN"}],"applied":false}`
	_, _, err := callOrdos(t, []answer{{status: http.StatusOK, body: reply}}, "config", "sync", directory, "--dry-run")
	if err == nil || !strings.Contains(err.Error(), "secrets/board-token: no value in BOARD_TOKEN") {
		t.Fatalf("missing value: %v", err)
	}
}

func TestConfigSync_RefusesBeforeAnyRequest(t *testing.T) {
	directory := writeConfig(t, "secrets.yaml", "type: secrets\nsecrets: [a]\n")
	for _, args := range [][]string{
		{"config", "sync"},
		{"config", "sync", directory, "--ignore", "users"},
		{"config", "sync", filepath.Join(directory, "absent.yaml")},
	} {
		transport, _, err := callOrdos(t, nil, args...)
		if err == nil || len(transport.requests) != 0 {
			t.Errorf("%q: %v after %d requests", args, err, len(transport.requests))
		}
	}
}

func TestConfigExport_WritesTheServerFiles(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "config")
	reply := `{"files":{"secrets.yaml":"type: secrets\nsecrets: {}\n","parameters.yaml":"type: parameters\nparameters: {}\n"}}`
	transport, _, err := callOrdos(t, []answer{{status: http.StatusOK, body: reply}}, "config", "export", "--output", directory)
	if err != nil || transport.requests[0].URL.Path != "/api/v1/configuration/files" {
		t.Fatalf("export: %v %q", err, calls(transport))
	}
	written, err := os.ReadFile(filepath.Join(directory, "secrets.yaml"))
	if err != nil || string(written) != "type: secrets\nsecrets: {}\n" {
		t.Fatalf("secrets.yaml = %q, %v", written, err)
	}
	unsafe := `{"files":{"../escape.yaml":"x"}}`
	if _, _, err := callOrdos(t, []answer{{status: http.StatusOK, body: unsafe}}, "config", "export", "--output", filepath.Join(t.TempDir(), "other")); err == nil {
		t.Fatal("an unsafe file name was written")
	}
}

func TestConfigSyncResolvesFilesRelativeToTheirConfiguration(t *testing.T) {
	first := writeConfig(t, "parameters.yaml", "type: parameters\nparameters: {region: eu}\n", "key.txt", "wrong")
	second := writeConfig(t, "secrets.yaml", "type: secrets\nsecrets: {token: {file: key.txt}}\n", "key.txt", "right")
	transport, _, err := callOrdos(t, []answer{{status: http.StatusOK, body: `{"changes":[],"missing":[],"applied":true}`}}, "config", "sync", first, second)
	if err != nil {
		t.Fatal(err)
	}
	var sent api.ConfigurationSync
	if err := json.Unmarshal([]byte(transport.bodies[0]), &sent); err != nil {
		t.Fatal(err)
	}
	if sent.Attachments["key.txt"] != "right" {
		t.Fatalf("wrong reference source: %v", sent.Attachments)
	}
}

func TestConfigSyncRefusesAmbiguousFileReferences(t *testing.T) {
	first := writeConfig(t, "parameters.yaml", "type: parameters\nparameters: {region: {file: value.txt}}\n", "value.txt", "eu")
	second := writeConfig(t, "secrets.yaml", "type: secrets\nsecrets: {token: {file: value.txt}}\n", "value.txt", "secret")
	transport, _, err := callOrdos(t, nil, "config", "sync", first, second)
	if err == nil || !strings.Contains(err.Error(), "resolves to both") || len(transport.requests) != 0 {
		t.Fatalf("ambiguous reference: %v, requests %d", err, len(transport.requests))
	}
}

func TestConfigSyncCarriesThePreviewRevision(t *testing.T) {
	directory := writeConfig(t, "parameters.yaml", "type: parameters\nparameters: {}\n")
	reply := `{"changes":[],"missing":[],"applied":false,"revision":"revision-1"}`
	_, output, err := callOrdos(t, []answer{{status: http.StatusOK, body: reply}}, "config", "sync", directory, "--dry-run")
	if err != nil || !strings.Contains(output, "revision: revision-1") {
		t.Fatalf("preview: %v %s", err, output)
	}
	transport, _, err := callOrdos(t, []answer{{status: http.StatusOK, body: reply}}, "config", "sync", directory, "--expected-revision", "revision-1")
	if err != nil {
		t.Fatal(err)
	}
	var sent api.ConfigurationSync
	if err := json.Unmarshal([]byte(transport.bodies[0]), &sent); err != nil {
		t.Fatal(err)
	}
	if sent.ExpectedRevision != "revision-1" {
		t.Fatalf("revision lost: %+v", sent)
	}
}
