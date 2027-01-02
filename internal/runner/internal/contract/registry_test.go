package contract

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// The pull secret must carry the credential in the encoding the kubelet expects,
// or an authenticated pull silently falls back to anonymous and fails at the
// registry.
func TestDockerConfig_CarriesTheCredential(t *testing.T) {
	registry := Registry{Host: "registry.example", Username: "team", Password: "token"}
	document, err := DockerConfig([]Registry{registry})
	if err != nil {
		t.Fatalf("encode the pull secret: %v", err)
	}
	var config struct {
		Auths map[string]struct{ Username, Password, Auth string } `json:"auths"`
	}
	if err := json.Unmarshal(document, &config); err != nil {
		t.Fatalf("decode the pull secret: %v", err)
	}
	entry, found := config.Auths["registry.example"]
	if !found || entry.Username != "team" || entry.Password != "token" {
		t.Fatalf("pull secret entry = %+v found=%t", entry, found)
	}
	pair, err := base64.StdEncoding.DecodeString(entry.Auth)
	if err != nil || string(pair) != "team:token" {
		t.Errorf("auth field = %q (%v), want the encoded user:password pair", entry.Auth, err)
	}
}

// A runtime diagnostic must not disclose a registry password any more than it
// discloses the job token.
func TestConfidential_MasksRegistryPasswords(t *testing.T) {
	job := Job{
		Environment: map[string]string{"ORDOS_TOKEN": "job-token"},
		Registries:  []Registry{{Host: "registry.example", Username: "team", Password: "registry-password"}},
	}
	masked := MaskError(errors.New("pulling image: unauthorized for team using registry-password and job-token"), job.Confidential())
	if strings.Contains(masked.Error(), "registry-password") || strings.Contains(masked.Error(), "job-token") {
		t.Fatalf("diagnostic still discloses a credential: %s", masked)
	}
}
