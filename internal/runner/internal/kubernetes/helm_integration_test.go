//go:build integration

package kubernetes_test

import (
	"bytes"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"code.kilantis.com/ordos/internal/runner/internal/kubernetes"
	install "code.kilantis.com/ordos/internal/settings"
)

// Exercise the embedded config.yaml, which Helm lint treats as an opaque string.
func TestHelmRunnerConfiguration(t *testing.T) {
	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("Helm is required for chart integration tests; CI installs it")
	}
	chart, err := filepath.Abs("../../../../examples/helm")
	if err != nil {
		t.Fatal(err)
	}
	fixture := filepath.Join(chart, "testdata", "runners.yaml")
	data, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	var values struct {
		Runners map[string]any `yaml:"runners"`
	}
	if err := yaml.Unmarshal(data, &values); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name       string
		args       []string
		configured bool
		wantError  string
		chartError string
	}{
		{name: "defaults"},
		{name: "uppercase project", args: []string{"--set", "projectID=Demo"}, chartError: "projectID must contain 1–6 lowercase ASCII letters"},
		{name: "missing bucket", args: []string{"--set", "store.bucket="}, chartError: "store.bucket is required"},
		{name: "pod and tags", args: []string{"-f", fixture}, configured: true},
		{name: "reserved field", args: []string{"-f", fixture, "--set", "runners.pod.spec.restartPolicy=Always"}, wantError: "field pod.spec.restartPolicy: set by the runner"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"template", "demo", chart, "--namespace", "ordos-server", "--set", "apiURL=https://f.example.com", "--set", "projectID=demo", "--set", "runners.namespace=ordos-runners", "--set", "store.endpoint=https://s3.example.com", "--set", "store.bucket=ordos", "--set", "store.region=eu-west-3"}, tc.args...)
			command := exec.CommandContext(t.Context(), helm, args...)
			output, err := command.CombinedOutput()
			if tc.chartError != "" {
				if err == nil || !strings.Contains(string(output), tc.chartError) {
					t.Fatalf("helm error = %v, output = %s; want %q", err, output, tc.chartError)
				}
				return
			}
			if err != nil {
				t.Fatalf("helm template: %v", err)
			}
			var config string
			decoder := yaml.NewDecoder(bytes.NewReader(output))
			for {
				var manifest struct {
					Kind string            `yaml:"kind"`
					Data map[string]string `yaml:"data"`
				}
				if err := decoder.Decode(&manifest); err == io.EOF {
					break
				} else if err != nil {
					t.Fatal(err)
				}
				if manifest.Kind == "ConfigMap" {
					config = manifest.Data["config.yaml"]
				}
			}
			if config == "" {
				t.Fatal("chart did not render config.yaml")
			}
			dir := t.TempDir()
			write := func(name, content string) string {
				path := filepath.Join(dir, name)
				if err := os.WriteFile(path, []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
				return path
			}
			write("config.yaml", config)
			write("secrets.yaml", "master-key: YWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWE=\n")
			parsed, err := install.Read(dir)
			if err != nil {
				t.Fatalf("reading rendered configuration: %v", err)
			}
			if parsed.Store.Endpoint != "https://s3.example.com" || parsed.Store.Bucket != "ordos" || parsed.Store.Region != "eu-west-3" {
				t.Fatalf("store = %+v", parsed.Store)
			}
			if parsed.Driver.Name != "kubernetes" {
				t.Fatalf("driver = %q", parsed.Driver.Name)
			}
			var driver map[string]any
			if err := yaml.Unmarshal(parsed.Driver.Section, &driver); err != nil {
				t.Fatal(err)
			}
			if driver["namespace"] != "ordos-runners" {
				t.Fatalf("runner namespace = %v", driver["namespace"])
			}
			for _, field := range []string{"pod", "tags"} {
				if tc.configured && !reflect.DeepEqual(driver[field], values.Runners[field]) {
					t.Errorf("rendered driver.%s = %#v, want %#v", field, driver[field], values.Runners[field])
				} else if !tc.configured && tc.wantError == "" && driver[field] != nil {
					t.Errorf("default driver unexpectedly sets %s", field)
				}
			}
			// Replace only the in-cluster connection with a local kubeconfig.
			// New validates the driver without contacting a Kubernetes server.
			driver["kubeconfig"] = write("kubeconfig", `apiVersion: v1
kind: Config
clusters:
- name: test
  cluster:
    server: http://127.0.0.1:1
contexts:
- name: test
  context:
    cluster: test
    user: test
current-context: test
users:
- name: test
  user: {}
`)
			section, err := yaml.Marshal(driver)
			if err != nil {
				t.Fatal(err)
			}
			_, err = kubernetes.New(section, parsed.ProjectID, 30*time.Second, slog.New(slog.DiscardHandler))
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("driver error = %v, want %q", err, tc.wantError)
				}
			} else if err != nil {
				t.Fatalf("driver rejected rendered settings: %v", err)
			}
		})
	}
}
