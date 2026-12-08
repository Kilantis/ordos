package execution

import "code.kilantis.com/ordos/internal/compute"

// Launch describes the container configuration prepared before a job starts.
// The application passes it to the runner; execution does not create containers.
// Container identity comes from the persisted execution ID, not this
// configuration, so a manifest change cannot hide running work during recovery.
type Launch struct {
	// Image is the container image.
	Image string
	// Entrypoint overrides the image's entrypoint.
	Entrypoint []string
	// Environment includes the job identity and the host connection settings.
	Environment map[string]string
	// Requests reserve CPU, memory and disk when the container is scheduled;
	// Limits bound them. Zero leaves an amount unset. Job timeouts are managed
	// separately by the application state machine.
	Requests compute.Values
	Limits   compute.Values
	// RunnerTags name runtime capabilities the runner must provide. They are
	// opaque here; the runner's adapter resolves or rejects them.
	RunnerTags []string
}
