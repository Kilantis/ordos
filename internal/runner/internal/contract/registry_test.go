package contract

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

// An image reference names its registry only when its first component looks
// like a host. Treating "team/tool" as a host would send Docker Hub
// credentials to a registry that does not exist.
func TestRegistryHost_DistinguishesHostsFromRepositories(t *testing.T) {
	for image, want := range map[string]string{
		"busybox:latest":                   DefaultRegistryHost,
		"team/tool:1":                      DefaultRegistryHost,
		"":                                 DefaultRegistryHost,
		"registry.example/tools/build:2":   "registry.example",
		"registry.example:5000/build":      "registry.example:5000",
		"localhost:5000/build":             "localhost:5000",
		"localhost/build":                  "localhost",
		"REGISTRY.Example/build":           "registry.example",
		"ghcr.io/owner/tool@sha256:abcdef": "ghcr.io",
	} {
		if got := RegistryHost(image); got != want {
			t.Errorf("RegistryHost(%q) = %q, want %q", image, got, want)
		}
	}
}

// A credential stored under any name of the default registry authenticates
// unqualified images, which is how operators write them.
func TestCredentialFor_MatchesTheDefaultRegistryByAnyName(t *testing.T) {
	registries := []Registry{{Host: "index.docker.io", Username: "team", Password: "token"}}
	credential, found := CredentialFor(registries, "busybox:latest")
	if !found || credential.Username != "team" {
		t.Fatalf("credential for an unqualified image = %+v found=%t", credential, found)
	}
	if _, found := CredentialFor(registries, "registry.example/build"); found {
		t.Error("a credential for one registry was offered to another")
	}
	if _, found := CredentialFor(nil, "busybox"); found {
		t.Error("an anonymous pull found a credential")
	}
}

// The pull header and the pull secret must carry the credential in the encoding
// each runtime expects, or an authenticated pull silently falls back to
// anonymous and fails at the registry.
func TestPullHeaderAndDockerConfig_CarryTheCredential(t *testing.T) {
	registry := Registry{Host: "registry.example", Username: "team", Password: "token"}
	header, err := PullHeader(registry)
	if err != nil {
		t.Fatalf("encode the pull header: %v", err)
	}
	decoded, err := base64.URLEncoding.DecodeString(header)
	if err != nil {
		t.Fatalf("the daemon expects base64url: %v", err)
	}
	var sent struct{ Username, Password, ServerAddress string }
	if err := json.Unmarshal(decoded, &sent); err != nil {
		t.Fatalf("decode the pull header: %v", err)
	}
	if sent.Username != "team" || sent.Password != "token" || sent.ServerAddress != "registry.example" {
		t.Errorf("pull header = %+v, want the stored credential", sent)
	}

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
	masked := MaskError(errorString("pulling image: unauthorized for team using registry-password and job-token"), job.Confidential())
	if strings.Contains(masked.Error(), "registry-password") || strings.Contains(masked.Error(), "job-token") {
		t.Fatalf("diagnostic still discloses a credential: %s", masked)
	}
}

type errorString string

func (e errorString) Error() string { return string(e) }

func TestCredentialForExplicitHubAliases(t *testing.T) {
	hosts := []string{"docker.io", "index.docker.io", "registry-1.docker.io", "registry.hub.docker.com"}
	for _, imageHost := range hosts {
		for _, credentialHost := range hosts {
			credential := Registry{Host: credentialHost, Username: "team", Password: "token"}
			got, found := CredentialFor([]Registry{credential}, imageHost+"/team/private:latest")
			if !found || got != credential {
				t.Errorf("image host %s did not match credential host %s", imageHost, credentialHost)
			}
		}
	}
}

func TestCredentialForUppercaseSingleLabelRegistry(t *testing.T) {
	// Docker treats uppercase first components as hosts, because repository
	// namespaces must be lowercase. Never send Hub credentials to that host.
	hub := Registry{Host: "docker.io", Password: "hub-private-password"}
	private := Registry{Host: "registry", Password: "private-registry-password"}
	if _, found := CredentialFor([]Registry{hub}, "REGISTRY/team/image"); found {
		t.Fatal("Docker Hub credential selected for a different registry")
	}
	got, found := CredentialFor([]Registry{hub, private}, "REGISTRY/team/image")
	if !found || got.Host != private.Host {
		t.Fatalf("single-label registry credential not selected: host=%q found=%t", got.Host, found)
	}
}
