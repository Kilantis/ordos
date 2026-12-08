//go:build integration

package kubernetes

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDial_DefaultNamespace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kubeconfig")
	const config = `apiVersion: v1
kind: Config
current-context: here
clusters:
- name: here
  cluster:
    server: https://127.0.0.1:1
contexts:
- name: here
  context:
    cluster: here
    user: nobody
users:
- name: nobody
  user: {}
`
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatalf("writing kubeconfig: %v", err)
	}

	// dial reads the file without contacting the cluster.
	_, settings, _, err := dial([]byte("kubeconfig: " + path + "\n"))

	if err != nil {
		t.Fatalf("dial without namespace: %v", err)
	}
	if settings.Namespace != defaultNamespace {
		t.Errorf("default namespace = %q, want %q", settings.Namespace, defaultNamespace)
	}
}
