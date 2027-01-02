package contract

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
)

// Registry authenticates an image pull for one registry host. A job carries every
// configured credential; they all go into the pull secret the driver maintains.
//
// Password is a credential. It must never appear in an error, a log or a
// container specification; MaskError removes it from runtime diagnostics.
type Registry struct {
	Host     string
	Username string
	Password string
}

// dockerAuth is one registry entry in a Kubernetes dockerconfigjson secret.
type dockerAuth struct {
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	Auth     string `json:"auth,omitempty"`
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
