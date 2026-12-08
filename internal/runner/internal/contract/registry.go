package contract

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Registry authenticates an image pull for one registry host. A job carries
// every configured credential: Docker sends the one matching its image, while
// Kubernetes projects them all into the pull secret it maintains.
//
// Password is a credential. It must never appear in an error, a log or a
// container specification; MaskError removes it from runtime diagnostics.
type Registry struct {
	Host     string
	Username string
	Password string
}

// DefaultRegistryHost is the host of an image reference without one, matching
// what container runtimes assume for names such as busybox:latest.
const DefaultRegistryHost = "docker.io"

// defaultRegistryAliases are alternative names for the default registry. A
// credential stored under any of them authenticates the same images.
var defaultRegistryAliases = []string{"index.docker.io", "registry-1.docker.io", "registry.hub.docker.com"}

// RegistryHost returns the registry an image reference is pulled from.
//
// A reference's first path component is a host only when it looks like one:
// it carries a dot or a port, is localhost, or contains uppercase letters.
// Otherwise the reference names a repository on the default registry, so
// "team/tool" is a Docker Hub image while "registry.example/tool" is not.
func RegistryHost(image string) string {
	name := strings.TrimSpace(image)
	if name == "" {
		return DefaultRegistryHost
	}
	first, _, found := strings.Cut(name, "/")
	if !found {
		return DefaultRegistryHost
	}
	if first == "localhost" || strings.ContainsAny(first, ".:") || first != strings.ToLower(first) {
		return strings.ToLower(first)
	}
	return DefaultRegistryHost
}

// CredentialFor returns the credential authenticating an image's registry,
// or false when the pull is anonymous. Alternative names of the default
// registry resolve to the same credential.
func CredentialFor(registries []Registry, image string) (Registry, bool) {
	host := RegistryHost(image)
	wanted := []string{host}
	if host == DefaultRegistryHost || slices.Contains(defaultRegistryAliases, host) {
		wanted = append([]string{DefaultRegistryHost}, defaultRegistryAliases...)
	}
	for _, registry := range registries {
		for _, name := range wanted {
			if strings.EqualFold(registry.Host, name) {
				return registry, true
			}
		}
	}
	return Registry{}, false
}

// dockerAuth is the credential encoding both the Docker daemon's pull header
// and a Kubernetes dockerconfigjson secret use.
type dockerAuth struct {
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	Auth     string `json:"auth,omitempty"`
}

// PullHeader encodes one credential for the Docker daemon's registry
// authentication header. The daemon expects base64url-encoded JSON.
func PullHeader(registry Registry) (string, error) {
	encoded, err := json.Marshal(struct {
		Username      string `json:"username"`
		Password      string `json:"password"`
		ServerAddress string `json:"serveraddress"`
	}{Username: registry.Username, Password: registry.Password, ServerAddress: registry.Host})
	if err != nil {
		return "", fmt.Errorf("encoding the credential for %s: %w", registry.Host, err)
	}
	return base64.URLEncoding.EncodeToString(encoded), nil
}

// DockerConfig encodes credentials as the dockerconfigjson document a
// Kubernetes image-pull secret holds. Entries are keyed by host so the kubelet
// selects the one matching each image.
func DockerConfig(registries []Registry) ([]byte, error) {
	auths := make(map[string]dockerAuth, len(registries))
	for _, registry := range registries {
		auths[registry.Host] = dockerAuth{
			Username: registry.Username,
			Password: registry.Password,
			Auth:     base64.StdEncoding.EncodeToString([]byte(registry.Username + ":" + registry.Password)),
		}
	}
	document, err := json.Marshal(struct {
		Auths map[string]dockerAuth `json:"auths"`
	}{Auths: auths})
	if err != nil {
		return nil, fmt.Errorf("encoding registry credentials: %w", err)
	}
	return document, nil
}
