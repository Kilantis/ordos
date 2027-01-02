//go:build integration

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/settings"
)

func TestCheck_CollectsConfigAndSecretFaults(t *testing.T) {
	dir := writeProject(t, map[string]string{
		"config.yaml":  strings.ReplaceAll(validConfig, "project-id: ordos", "project-id: 123"),
		"secrets.yaml": "master-key: invalid\n",
	})
	err := check(dir)
	if err == nil || !strings.Contains(err.Error(), "project-id") || !strings.Contains(err.Error(), "master-key") {
		t.Fatalf("missing combined faults: %v", err)
	}
}

func TestCheck_IgnoresDefinitionFiles(t *testing.T) {
	dir := writeProject(t, map[string]string{
		"config.yaml":                   validConfig,
		"secrets.yaml":                  validSecrets,
		"project/workflows/build.yaml":  ignoredWorkflowFile,
		"project/workflows/deploy.yaml": strings.ReplaceAll(ignoredWorkflowFile, "image: golang", "image:"),
		"project/hooks.yaml":            strings.ReplaceAll(ignoredHooksFile, "registry-pull", "gitlab-hook"),
	})
	if err := check(dir); err != nil {
		t.Fatalf("definition files do not configure the server: %v", err)
	}
}

func TestCheck_ReportsOnlyInstallationFaults(t *testing.T) {
	// Installation checks do not inspect definitions managed through the API.
	dir := writeProject(t, map[string]string{
		"config.yaml":                  strings.ReplaceAll(validConfig, "project-id: ordos", "project-id: 123"),
		"secrets.yaml":                 validSecrets,
		"project/workflows/build.yaml": strings.ReplaceAll(ignoredWorkflowFile, "image: golang", "image:"),
	})
	err := check(dir)
	if err == nil || !strings.Contains(err.Error(), "project-id") {
		t.Fatalf("missing config fault: %v", err)
	}
	if strings.Contains(err.Error(), "build.yaml") {
		t.Errorf("configuration failure unexpectedly includes workflow diagnostics:\n%s", err)
	}
}

func TestCheck_ValidProject(t *testing.T) {
	dir := writeProject(t, map[string]string{
		"config.yaml":                  validConfig,
		"secrets.yaml":                 validSecrets,
		"project/workflows/build.yaml": ignoredWorkflowFile,
		"project/hooks.yaml":           ignoredHooksFile,
	})
	if err := check(dir); err != nil {
		t.Fatalf("check valid project: %s", err)
	}
}

func TestCheck_DoesNotCreateBackendFiles(t *testing.T) {
	// Validation can run before deployment without initializing its backends.
	dir := writeProject(t, map[string]string{
		"config.yaml":  validConfig,
		"secrets.yaml": validSecrets,
	})
	if err := check(dir); err != nil {
		t.Fatalf("check valid project: %s", err)
	}
	for _, named := range []string{"data/ordos.db", "data"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(named))); !os.IsNotExist(err) {
			t.Errorf("check created %s; want no backend files", named)
		}
	}
}

func TestCheck_MissingDirectory(t *testing.T) {
	err := check(filepath.Join(t.TempDir(), "nowhere"))
	if err == nil || !strings.Contains(err.Error(), "reading the configuration") {
		t.Fatalf("want a configuration read error, got %v", err)
	}
}

// writeProject writes fixture files into a temporary directory.
func writeProject(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("create directory for %s: %v", name, err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	return dir
}

// Valid project files, with HTTPS disabled for the HTTP test servers.
const (
	// unusedStore is valid but never contacted.
	unusedStore = `store:
  s3:
    endpoint: http://127.0.0.1:7070
    bucket: ordos
`
	validConfig = `listen: 127.0.0.1:8080
api-url: http://127.0.0.1:8080
https: false
project-id: ordos
database:
  sqlite:
    path: data/ordos.db
` + unusedStore + unusedDriver
	// unusedDriver reads unusedKubeconfig, which names a cluster that does not
	// answer. Opening a server does not contact it.
	unusedDriver = `driver:
  kubernetes:
    kubeconfig: kubeconfig.yaml
`
	unusedKubeconfig = `apiVersion: v1
kind: Config
current-context: unused
clusters: [{name: unused, cluster: {server: "https://127.0.0.1:1"}}]
contexts: [{name: unused, context: {cluster: unused, user: unused}}]
users: [{name: unused, user: {}}]
`
	validSecrets = `master-key: YWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWE=
`
	ignoredWorkflowFile = `steps:
  build:
    jobs:
      - name: compile
        image: golang
        commands: [go build ./...]
`
	ignoredHooksFile = `endpoints:
  - path: /hooks/gitlab
    proof:
      type: hmac
      header: x-gitlab-token
      secret: registry-pull
    triggers:
      - when: body.object_kind == "push"
        workflow: build
        identifier: '"repo/" + body.project.path'
        event: push
`
)

func check(dir string) error {
	_, err := settings.Read(dir)
	return err
}
