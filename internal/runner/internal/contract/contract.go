// Package contract defines shared runner types without importing the public
// runner package. This lets runner construct drivers without an import cycle.
package contract

import (
	"time"

	"code.kilantis.com/ordos/internal/compute"
)

// Handle identifies a Docker container or a Kubernetes namespace and pod.
// ListContainers can recover it without persisted process state.
type Handle string

// Job describes a container launch and its resource limits.
type Job struct {
	// ExecutionID is generated and persisted by the caller.
	// Drivers derive stable container names from it without assuming its format.
	ExecutionID string
	Image       string
	// Entrypoint replaces the image's entrypoint to download and run the worker.
	Entrypoint []string
	// Environment supplies worker connection details, including ordos URL,
	// job token, and execution identifier. Never include these values in errors.
	Environment map[string]string
	// Requests reserve CPU (thousandths of a core), memory and disk (bytes)
	// when the container is scheduled; Limits bound them. Zero leaves an
	// amount unset. The caller enforces time limits separately.
	Requests compute.Values
	Limits   compute.Values
	// RunnerTags name runtime capabilities the adapter must provide, such as
	// configured mounts. Adapters reject tags they do not know.
	RunnerTags []string
	// Registries authenticate image pulls. They contain credentials: never
	// include them in errors, logs or container specifications. MaskError
	// removes them from runtime diagnostics, as it does the environment.
	Registries []Registry
}

// Confidential returns the values a runtime diagnostic must not disclose:
// the job's environment, which carries its token, and registry passwords.
func (j Job) Confidential() map[string]string {
	values := make(map[string]string, len(j.Environment)+len(j.Registries))
	for name, value := range j.Environment {
		values[name] = value
	}
	for _, registry := range j.Registries {
		if registry.Password != "" {
			values["registry:"+registry.Host] = registry.Password
		}
	}
	return values
}

// Container associates the execution known to the server with its runtime handle.
type Container struct {
	// ExecutionID comes from runtime metadata, not the transformed container name.
	// A container with an empty label value is still listed so the caller can
	// decide how to handle it.
	ExecutionID string
	Handle      Handle
	// Diagnostic describes a current runtime problem, such as image pull backoff.
	// Keep it complete: the application must mask known values before truncating,
	// logging or returning it. Backend messages may contain environment values.
	Diagnostic string
}

// GraceSeconds converts a duration to runtime seconds, truncating fractional
// seconds and enforcing a minimum of one. Both drivers use the same conversion.
// In particular, zero must not force immediate Kubernetes object deletion, which
// can discard the exit status needed by a concurrent watch.
func GraceSeconds(grace time.Duration) int64 {
	return max(int64(grace/time.Second), 1)
}
