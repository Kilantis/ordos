package kubernetes

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"gopkg.in/yaml.v3"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

// The configured namespace must already exist; the runner does not create it.
const defaultNamespace = "default"

type settings struct {
	// Kubeconfig selects a file; empty uses in-cluster configuration.
	Kubeconfig string `yaml:"kubeconfig"`
	// Context overrides the file's current context when nonempty.
	Context string `yaml:"context"`
	// Namespace defaults to "default".
	Namespace string `yaml:"namespace"`
	// Pod adds fields to every job pod; Tags add fields to pods whose job
	// requests them.
	Pod  podSettings            `yaml:"pod"`
	Tags map[string]tagSettings `yaml:"tags"`
}

// dial returns a client, effective settings, and the cluster address used in
// diagnostics. It validates configuration without contacting the API server.
func dial(config []byte) (*kubernetes.Clientset, settings, string, error) {
	var parsed settings
	decoder := yaml.NewDecoder(bytes.NewReader(config))
	decoder.KnownFields(true)
	if err := decoder.Decode(&parsed); err != nil && err != io.EOF {
		return nil, parsed, "", fmt.Errorf("parsing Kubernetes configuration: %w", err)
	}
	if parsed.Namespace == "" {
		parsed.Namespace = defaultNamespace
	}

	connection, err := restConfig(parsed)
	if err != nil {
		return nil, parsed, "", err
	}
	client, err := clientFor(connection)
	if err != nil {
		return nil, parsed, "", fmt.Errorf("constructing Kubernetes client for %s: %w", connection.Host, err)
	}
	return client, parsed, connection.Host, nil
}

// clientFor applies the error-body bound to every request. Driver clients must
// be constructed here rather than bypassing this transport wrapper.
func clientFor(config *rest.Config) (*kubernetes.Clientset, error) {
	config.Wrap(func(transport http.RoundTripper) http.RoundTripper { return boundedTransport{transport: transport} })
	return kubernetes.NewForConfig(config)
}

// maxFailureBytes limits memory used to read an API error before client-go
// decodes it. The 1 MiB policy matches the Docker client's error-body limit;
// normal-sized responses remain unchanged. Displayed diagnostics have a smaller,
// separate limit in contract.
const maxFailureBytes = 1 << 20

// boundedTransport bounds HTTP error bodies without limiting successful watch
// streams. Oversized errors become valid Status objects rather than truncated
// JSON, preserving the HTTP code but losing the original reason. An oversized
// AlreadyExists response can therefore become a generic conflict; reconciliation
// must recover a pod whose create succeeded but could not be recognized here.
type boundedTransport struct{ transport http.RoundTripper }

func (r boundedTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := r.transport.RoundTrip(request)
	if err != nil || response.StatusCode < http.StatusBadRequest || response.Body == nil {
		return response, err
	}
	defer response.Body.Close()

	// Read one extra byte to distinguish an exact-limit body from an overflow.
	body, err := io.ReadAll(io.LimitReader(response.Body, maxFailureBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxFailureBytes {
		body = unreadFailure(response)
	}
	response.Body = io.NopCloser(bytes.NewReader(body))
	response.ContentLength = int64(len(body))
	return response, nil
}

// unreadFailure preserves status-code classification while explaining why the
// original oversized diagnostic is unavailable.
func unreadFailure(response *http.Response) []byte {
	body, err := json.Marshal(&metav1.Status{
		TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
		Status:   metav1.StatusFailure,
		Code:     int32(response.StatusCode),
		Message: fmt.Sprintf("cluster returned %s; error body exceeds %d bytes and was omitted",
			response.Status, maxFailureBytes),
	})
	if err != nil {
		// These fields are JSON-serializable. If encoding fails, the HTTP status
		// still identifies the failure even without a body.
		return nil
	}
	return body
}

// restConfig uses an explicit kubeconfig or in-cluster configuration. It does
// not discover a kubeconfig from the runner's environment.
func restConfig(config settings) (*rest.Config, error) {
	if config.Kubeconfig == "" {
		if config.Context != "" {
			return nil, fmt.Errorf("field context: %s requires an explicit kubeconfig file", config.Context)
		}
		connection, err := rest.InClusterConfig()
		if err != nil {
			return nil, fmt.Errorf("loading in-cluster configuration: %w", err)
		}
		return connection, nil
	}
	connection, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		&clientcmd.ClientConfigLoadingRules{ExplicitPath: config.Kubeconfig},
		&clientcmd.ConfigOverrides{CurrentContext: config.Context},
	).ClientConfig()
	if err != nil {
		return nil, fmt.Errorf("loading kubeconfig %s: %w", config.Kubeconfig, err)
	}
	return connection, nil
}
