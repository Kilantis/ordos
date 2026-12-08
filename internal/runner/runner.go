// Package runner creates, watches, and removes job containers through Docker or
// Kubernetes. Launch failures identify the stage and preserve runtime error
// details. Health, listing, and stop errors have no launch stage.
//
// Errors must not include the launch environment. Runtime details may contain
// sensitive text, so callers must also mask them before recording them.
//
// The caller enforces job creation, startup, and execution deadlines. The runner
// uses its configured cleanup timeout after startup failure. Adapter retries
// have a separate fixed budget and retain the caller's context.
//
// Container names derive deterministically from execution identifiers, and labels
// preserve those identifiers for reconciliation after a server restart. Watches
// reduce completion latency; reconciliation recovers containers without relying
// on process-local watch state.
//
// Runners neither install files nor collect command output. The entrypoint
// downloads the worker, which sends its records directly to the server.
package runner

import (
	"context"
	"time"

	"code.kilantis.com/ordos/internal/runner/internal/contract"
)

// Binary is the shell-expanded worker installation path. A dedicated directory
// avoids adding unrelated home-directory files to PATH. The home directory also
// avoids requiring writes to /usr/bin or execution from a possibly noexec /tmp;
// the job image must provide a writable, executable home directory.
const Binary = "$HOME/.bin/ordosw"

// Runner manages job containers in one configured runtime.
type Runner interface {
	// CheckHealth probes the runtime without creating containers. It respects
	// ctx and returns bounded errors without a launch stage.
	CheckHealth(ctx context.Context) error

	// Start creates or recovers the container identified by job.ExecutionID and waits
	// for it to start. Repeated calls for that execution reuse the same container.
	// Name transformations must preserve distinct execution identities, and the
	// execution identifier must be available to ListContainers through runtime metadata.
	//
	// Transient runtime states, such as an image pull retry, remain pending until
	// the runtime gives up or ctx ends. The caller owns the startup deadline.
	// Errors identify the failure stage and must not quote job.Environment.
	// Cancellation leaves any created resource for reconciliation; Stop owns
	// explicit termination. A later Start resumes an incomplete creation.
	Start(ctx context.Context, job Job) (Handle, error)

	// Watch observes the container's exit code without removing it. The caller
	// persists the outcome before calling Stop to release the resource. This
	// preserves the exit status for recovery if the caller shuts down or fails.
	// Cancellation stops observation, not the job. Workers send output directly.
	Watch(ctx context.Context, handle Handle) (int32, error)

	// Stop requests termination with a nonnegative grace period. Both drivers
	// convert it to whole seconds with a minimum of one second, including for
	// zero grace. This avoids immediate deletion that can lose the exit status
	// needed by Watch. The effective value is defined by contract.GraceSeconds.
	// Errors are bounded and have no launch stage.
	Stop(ctx context.Context, handle Handle, grace time.Duration) error

	// ListContainers includes this project's stopped containers whose status has
	// not yet been collected. Runtime metadata provides execution identifiers;
	// handles allow subsequent Watch and Stop calls.
	//
	// Reconciliation must list containers BEFORE reading expected attempts. The
	// reverse order could classify a newly created, valid container as an orphan
	// and stop it. Errors are bounded and have no launch stage.
	ListContainers(ctx context.Context) ([]Container, error)
}

// Handle identifies a container in its runtime. ListContainers recovers handles
// after a server restart, so they need not be persisted separately.
type Handle = contract.Handle

// Job describes a container launch and its resource limits.
type Job = contract.Job

// Container associates an execution identifier with a runtime handle.
type Container = contract.Container

// Registry authenticates image pulls for one registry host.
type Registry = contract.Registry
