// Package docker manages job containers through a Docker daemon. Stable names
// and execution labels support recovery after a server restart. Project labels
// isolate deployments sharing a daemon so reconciliation cannot stop another
// project's work.
package docker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"code.kilantis.com/ordos/internal/runner/internal/contract"
)

const (
	// jobLabel preserves the original execution identifier, which cannot be
	// recovered from the sanitized container name.
	jobLabel = "ordos.job"
	// projectLabel must accompany jobLabel in ownership checks and listings.
	projectLabel = "ordos.project"
)

// cleanupContext starts a fresh cleanup budget without inheriting cancellation.
// The job may have exhausted its own context before cleanup begins.
func cleanupContext(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), timeout)
}

// Docker manages one project's containers. Client configuration is immutable;
// the cleanup timeout can change between operations.
type Docker struct {
	log            *slog.Logger
	daemon         *client.Client
	socket         string
	network        string
	cleanupTimeout atomic.Int64
	project        string
	labels         map[string]string
	tags           map[string]tagSettings
}

type settings struct {
	// Socket accepts a daemon path or an address with a connection scheme.
	// Empty selects /var/run/docker.sock, ignoring DOCKER_HOST.
	Socket string `yaml:"socket"`
	// Network selects an existing Docker network; empty uses the daemon default.
	Network string `yaml:"network"`
	// Labels cannot override the runner's ownership labels.
	Labels map[string]string `yaml:"labels"`
	// Tags declare what a job's runner tags add to its container. Jobs select
	// them by name; a tag cannot change the job's identity, environment or
	// entrypoint.
	Tags map[string]tagSettings `yaml:"tags"`
}

// New validates configuration and constructs a client without contacting Docker.
// Runtime availability is checked separately so daemon restarts do not prevent
// server startup.
func New(section []byte, project string, cleanupTimeout time.Duration, log *slog.Logger) (*Docker, error) {
	daemon, config, err := dial(section)
	if err != nil {
		return nil, err
	}
	driver := &Docker{log: log, daemon: daemon, socket: config.Socket, network: config.Network, project: project, labels: config.Labels, tags: config.Tags}
	driver.SetCleanupTimeout(cleanupTimeout)
	return driver, nil
}

func (d *Docker) SetCleanupTimeout(timeout time.Duration) { d.cleanupTimeout.Store(int64(timeout)) }

// CheckHealth probes the daemon and returns a bounded, stage-free error.
func (d *Docker) CheckHealth(ctx context.Context) error {
	daemon, socket := d.daemon, d.socket
	if _, err := daemon.Ping(ctx, client.PingOptions{}); err != nil {
		return contract.Cut(fmt.Errorf("Docker daemon at %s: %w", socket, err))
	}
	return nil
}

// Start pulls the image, creates or recovers the execution's container, and
// starts it. The caller's context bounds startup, including slow image pulls.
// Refusals distinguish creation from startup failures without quoting the job's
// environment. The entrypoint downloads the worker; no files are injected here.
func (d *Docker) Start(ctx context.Context, job contract.Job) (contract.Handle, error) {
	cleanupTimeout := time.Duration(d.cleanupTimeout.Load())
	refused := func(kind contract.Failure, err error) error {
		return contract.Refused(kind, contract.MaskError(err, job.Confidential()))
	}
	daemon, socket := d.daemon, d.socket
	if job.ExecutionID == "" {
		return "", refused(contract.CreateError,
			fmt.Errorf("starting job: field executionID must not be empty"))
	}
	if job.Image == "" {
		return "", refused(contract.CreateError,
			fmt.Errorf("starting job %s: field image must not be empty", job.ExecutionID))
	}
	// Falling back to the image's entrypoint would bypass the worker protocol.
	if len(job.Entrypoint) == 0 {
		return "", refused(contract.CreateError,
			fmt.Errorf("starting job %s: field entrypoint must not be empty", job.ExecutionID))
	}
	// Resolve tags before the pull: an unknown tag is a declaration error, not
	// a runtime failure, and must not wait for image acquisition.
	mounts, err := mountsFor(d.tags, job.RunnerTags)
	if err != nil {
		return "", refused(contract.ConfigurationError,
			fmt.Errorf("starting job %s: %w", job.ExecutionID, err))
	}
	if ignored := unsupportedResources(job); len(ignored) > 0 {
		d.log.Warn("Docker ignores job compute amounts it cannot apply",
			"attempt", job.ExecutionID, "amounts", strings.Join(ignored, ", "))
	}
	if job.Limits.CPU > math.MaxInt64/1_000_000 {
		return "", refused(contract.CreateError,
			fmt.Errorf("starting job %s: CPU limit exceeds Docker's nanocore range", job.ExecutionID))
	}
	if err := pullImage(ctx, daemon, runtimeRetryBudget, job.Image, job.Registries); err != nil {
		return "", refused(contract.CreateError,
			fmt.Errorf("job %s on %s: %w", job.ExecutionID, socket, err))
	}
	name := containerName(d.project, job.ExecutionID)
	// A conflict may indicate that an earlier create succeeded but its response
	// was lost. Stop retrying and inspect ownership before reusing the container.
	var conflict error
	created, err := withRetries(ctx, runtimeRetryBudget, func(ctx context.Context) (client.ContainerCreateResult, error) {
		result, err := daemon.ContainerCreate(ctx, client.ContainerCreateOptions{
			Name: name,
			Config: &container.Config{
				Image:      job.Image,
				Entrypoint: job.Entrypoint,
				Env:        environmentOf(job.Environment),
				Labels:     labelsFor(d.labels, jobLabel, job.ExecutionID, projectLabel, d.project),
			},
			HostConfig: &container.HostConfig{
				NetworkMode: container.NetworkMode(d.network),
				// Avoid inheriting a daemon logging driver that requires options
				// absent from job declarations. Workers send records separately.
				LogConfig: container.LogConfig{Type: "json-file"},
				Resources: resources(job),
				Mounts:    mounts,
			},
		})
		if cerrdefs.IsConflict(err) {
			conflict = err
			return client.ContainerCreateResult{}, nil
		}
		return result, err
	})
	if err != nil {
		// Creation may have succeeded despite the error. Reconciliation checks
		// the resulting container against current engine state.
		return "", refused(contract.CreateError,
			fmt.Errorf("job %s on %s: creating container from %s: %w", job.ExecutionID, socket, job.Image, err))
	}
	if conflict != nil {
		id, found, err := ourContainerID(ctx, daemon, runtimeRetryBudget, name, d.project, job.ExecutionID)
		if err != nil {
			return "", refused(contract.CreateError,
				fmt.Errorf("job %s on %s: container name %s already exists: %w", job.ExecutionID, socket, name, err))
		}
		if !found {
			return "", refused(contract.CreateError,
				fmt.Errorf("job %s on %s: creating container from %s: %w", job.ExecutionID, socket, job.Image, conflict))
		}
		created.ID = id
		// Docker can restart an exited container successfully. Returning its
		// existing handle avoids executing the same attempt twice.
		if started, err := hasStarted(ctx, daemon, runtimeRetryBudget, created.ID); started {
			d.log.Info("reusing previously started container",
				"job", job.ExecutionID, "image", job.Image, "container", created.ID)
			return contract.Handle(created.ID), nil
		} else if err != nil {
			return "", refused(contract.StartError,
				fmt.Errorf("job %s on %s: checking existing container %s before restart: %w: %w", job.ExecutionID, socket, created.ID, contract.ErrRuntimeDown, err))
		}
	}
	startRequested := false
	if _, err := withRetries(ctx, runtimeRetryBudget, func(ctx context.Context) (client.ContainerStartResult, error) {
		// A failed response may follow a successful start and a quick exit.
		// Docker restarts exited containers, so inspect before sending again.
		if startRequested {
			started, err := hasStarted(ctx, daemon, runtimeRetryBudget, created.ID)
			if err != nil || started {
				return client.ContainerStartResult{}, err
			}
		}
		startRequested = true
		return daemon.ContainerStart(ctx, created.ID, client.ContainerStartOptions{})
	}); err != nil {
		if ctx.Err() == context.Canceled {
			return "", refused(contract.StartError,
				fmt.Errorf("job %s on %s: starting container: %w", job.ExecutionID, socket, ctx.Err()))
		}
		// A lost start response does not establish that the container failed to
		// start. Inspect it before refusing the launch. Inspection and removal
		// each get a fresh budget, since the caller's context may have expired.
		inspectCtx, cancelInspect := cleanupContext(ctx, cleanupTimeout)
		defer cancelInspect()
		if started, inspectErr := hasStarted(inspectCtx, daemon, runtimeRetryBudget, created.ID); started {
			d.log.Info("container started despite failed start response",
				"job", job.ExecutionID, "image", job.Image, "container", created.ID, "reason", contract.MaskError(err, job.Confidential()))
			return contract.Handle(created.ID), nil
		} else if inspectErr != nil {
			d.log.Error("could not inspect container after start failure", "container", created.ID, "reason", contract.MaskError(inspectErr, job.Confidential()))
			return "", refused(contract.StartError, fmt.Errorf("container %s startup is unknown: %w: %w", created.ID, contract.ErrRuntimeDown, inspectErr))
		}
		// Inspection established that the container did not start.
		cleanupCtx, cancelCleanup := cleanupContext(ctx, cleanupTimeout)
		defer cancelCleanup()
		if err := remove(cleanupCtx, daemon, runtimeRetryBudget, created.ID); err != nil {
			d.log.Error("could not remove container after start failure", "container", created.ID, "reason", contract.MaskError(err, job.Confidential()))
		}
		return "", refused(contract.StartError,
			fmt.Errorf("job %s on %s: starting container from %s: %w", job.ExecutionID, socket, job.Image, err))
	}
	d.log.Info("container started", "job", job.ExecutionID, "image", job.Image, "container", created.ID)
	return contract.Handle(created.ID), nil
}

// Watch observes an owned container's exit status without removing it.
func (d *Docker) Watch(ctx context.Context, handle contract.Handle) (int32, error) {
	daemon, socket := d.daemon, d.socket
	id := string(handle)

	resolvedID, found, err := ourContainerID(ctx, daemon, runtimeRetryBudget, id, d.project, "")
	if err != nil {
		return 0, contract.Refused(contract.RunError, fmt.Errorf("container %s on %s: %w", id, socket, err))
	}
	if !found {
		return 0, contract.Refused(contract.RunError,
			fmt.Errorf("container %s on %s: container not found", id, socket))
	}
	// Names and abbreviated IDs can resolve differently after replacement.
	id = resolvedID

	d.log.Info("watching container", "container", id)

	// Always receive the client's result or error. Its goroutine sends on an
	// unbuffered channel; selecting ctx.Done separately could abandon that send.
	// Cancellation reaches the HTTP request through waitCtx instead.
	waitCtx, cancelWait := context.WithCancel(ctx)
	defer cancelWait()
	waiting := daemon.ContainerWait(waitCtx, id, client.ContainerWaitOptions{Condition: container.WaitConditionNotRunning})

	select {
	case result := <-waiting.Result:
		if result.Error != nil {
			return 0, contract.Refused(contract.RunError,
				fmt.Errorf("container %s on %s: waiting for exit: %s", id, socket, result.Error.Message))
		}
		return int32(result.StatusCode), nil
	case err := <-waiting.Error:
		return 0, contract.Refused(contract.RunError,
			fmt.Errorf("container %s on %s: waiting for exit: %w", id, socket, err))
	}
}

// ListContainers includes stopped containers so reconciliation can recover outcomes
// missed during downtime. Empty execution labels are returned for the caller to
// handle rather than silently hiding a container it may need to remove.
func (d *Docker) ListContainers(ctx context.Context) ([]contract.Container, error) {
	daemon, socket := d.daemon, d.socket
	result, err := withRetries(ctx, runtimeRetryBudget, func(ctx context.Context) (client.ContainerListResult, error) {
		return daemon.ContainerList(ctx, client.ContainerListOptions{
			All: true,
			// Filtering by project prevents reconciliation from deleting another
			// deployment's containers on a shared daemon.
			Filters: client.Filters{}.Add("label", jobLabel).Add("label", projectLabel+"="+d.project),
		})
	})
	if err != nil {
		return nil, contract.Cut(
			fmt.Errorf("Docker daemon at %s: listing project containers: %w", socket, err))
	}
	containers := make([]contract.Container, 0, len(result.Items))
	for _, item := range result.Items {
		containers = append(containers, contract.Container{
			ExecutionID: item.Labels[jobLabel],
			Handle:      contract.Handle(item.ID),
		})
	}
	return containers, nil
}

// Stop terminates and removes an owned container. Missing containers are already
// stopped. Errors are bounded and carry no launch stage.
func (d *Docker) Stop(ctx context.Context, handle contract.Handle, grace time.Duration) error {
	daemon, socket := d.daemon, d.socket
	id := string(handle)

	// Check the duration before converting to seconds: small negative values
	// would truncate to zero, while Docker interprets negative seconds as forever.
	if grace < 0 {
		return contract.Cut(
			fmt.Errorf("stopping container %s on %s: grace period must be nonnegative, got %s", id, socket, grace))
	}
	seconds := int(contract.GraceSeconds(grace))
	resolvedID, found, err := ourContainerID(ctx, daemon, runtimeRetryBudget, id, d.project, "")
	if err != nil {
		return contract.Cut(fmt.Errorf("container %s on %s: %w", id, socket, err))
	}
	if !found {
		return nil
	}
	id = resolvedID

	d.log.Info("stopping container", "container", id, "grace", grace.String())

	if _, err := withRetries(ctx, runtimeRetryBudget, func(ctx context.Context) (any, error) {
		_, err := daemon.ContainerStop(ctx, id, client.ContainerStopOptions{Timeout: &seconds})
		if isGone(err) {
			return nil, nil
		}
		return nil, err
	}); err != nil {
		return contract.Cut(fmt.Errorf("container %s on %s: stopping: %w", id, socket, err))
	}
	// Removal is part of Stop's result, so it uses the caller's deadline.
	if err := remove(ctx, daemon, runtimeRetryBudget, id); err != nil {
		return contract.Cut(fmt.Errorf("container %s on %s: %w", id, socket, err))
	}
	return nil
}

// resources converts positive CPU and memory limits, and the memory request as
// a soft reservation, to Docker units. Nonpositive values leave the resource
// unbounded, as on Kubernetes.
func resources(job contract.Job) container.Resources {
	limits := container.Resources{}
	if millicores := job.Limits.CPU; millicores > 0 {
		limits.NanoCPUs = millicores * 1e6
	}
	if bytes := job.Limits.Memory; bytes > 0 {
		limits.Memory = bytes
	}
	if bytes := job.Requests.Memory; bytes > 0 {
		limits.MemoryReservation = bytes
	}
	return limits
}

// unsupportedResources names the amounts Docker cannot apply portably. The
// storage driver option for a filesystem size fails on common setups, so disk
// is left to the host.
func unsupportedResources(job contract.Job) []string {
	var names []string
	for _, amount := range []struct {
		name  string
		value int64
	}{{"requests.cpu", job.Requests.CPU}, {"requests.disk", job.Requests.Disk}, {"limits.disk", job.Limits.Disk}} {
		if amount.value > 0 {
			names = append(names, amount.name)
		}
	}
	return names
}

// labelsFor copies configured labels, then applies ownership labels last so
// user configuration cannot redirect ownership to another project.
func labelsFor(declared map[string]string, executionLabel, execution, ownerLabel, project string) map[string]string {
	labels := make(map[string]string, len(declared)+2)
	maps.Copy(labels, declared)
	labels[executionLabel] = execution
	labels[ownerLabel] = project
	return labels
}

func environmentOf(values map[string]string) []string {
	env := make([]string, 0, len(values))
	for name, value := range values {
		env = append(env, name+"="+value)
	}
	sort.Strings(env)
	return env
}

// containerName combines a readable prefix with a digest of the full execution
// name. The digest reduces collisions introduced by sanitizing and truncating
// names; ownership and the original identifier remain in labels.
//
//	ordos-brest-7q3n8fk2wr5tzb9jv6hxc4m0ds-35a284a4
func containerName(project, name string) string {
	sanitized := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			return r
		case r == '_', r == '.', r == '-':
			return r
		default:
			return '-'
		}
	}, name)
	if len(sanitized) > maxNameBytes {
		sanitized = sanitized[:maxNameBytes]
	}
	return namePrefix + project + "-" + sanitized + "-" + fingerprint(name)
}

// namePrefix starts every container name.
const namePrefix = "ordos-"

// maxNameBytes shares the Kubernetes driver's 63-byte naming budget: the
// prefix, up to 6 bytes for the project ID, 2 separators and an 8-character digest.
const maxNameBytes = 63 - len(namePrefix) - 6 - 2 - 8

// fingerprint is a stable suffix derived from the complete unsanitized name.
// Eight hexadecimal characters are the chosen naming budget, not a guarantee
// against collisions. A process-seeded hash would break restart recovery.
func fingerprint(name string) string {
	sum := sha256.Sum256([]byte(name))
	return hex.EncodeToString(sum[:])[:8]
}
