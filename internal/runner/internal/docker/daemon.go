package docker

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"gopkg.in/yaml.v3"

	"code.kilantis.com/ordos/internal/runner/internal/contract"
)

// Ignore DOCKER_HOST: each deployment selects its daemon through configuration.
const defaultSocket = "/var/run/docker.sock"

// dial constructs a client and returns the effective configuration. The Docker
// client already bounds daemon error bodies, so no additional transport wrapper
// is needed here.
func dial(config []byte) (*client.Client, settings, error) {
	var parsed settings
	decoder := yaml.NewDecoder(bytes.NewReader(config))
	decoder.KnownFields(true)
	if err := decoder.Decode(&parsed); err != nil && err != io.EOF {
		return nil, settings{}, fmt.Errorf("reading Docker configuration: %w", err)
	}
	if err := checkTags(parsed.Tags); err != nil {
		return nil, settings{}, err
	}
	if parsed.Socket == "" {
		parsed.Socket = defaultSocket
	}
	daemon, err := client.New(client.WithHost(daemonURL(parsed.Socket)))
	if err != nil {
		return nil, settings{}, fmt.Errorf("Docker daemon at %s: %w", parsed.Socket, err)
	}
	return daemon, parsed, nil
}

func daemonURL(socket string) string {
	if strings.Contains(socket, "://") {
		return socket
	}
	return "unix://" + socket
}

// Retry policy allows five calls with delays of 200, 400, 800, and 1600 ms.
// These are adapter policy values, separate from configured job deadlines.
const maxTries = 5
const firstRetryWait = 200 * time.Millisecond

// runtimeRetryBudget limits when another call may start, not call duration.
const runtimeRetryBudget = 30 * time.Second

// withRetries retries transient failures within an attempt count and delay
// budget. Each call retains the caller's context: the delay budget limits when
// another retry starts, but does not interrupt an in-flight call. The caller bounds the
// complete launch. Create retries are safe because Start recovers name conflicts.
func withRetries[T any](ctx context.Context, within time.Duration, call func(context.Context) (T, error)) (T, error) {
	deadline := time.Now().Add(within)
	delay := firstRetryWait
	for attempt := 1; ; attempt++ {
		result, err := call(ctx)
		if err == nil {
			return result, nil
		}
		if isPermanentError(err) {
			return result, err
		}
		if attempt == maxTries || !time.Now().Add(delay).Before(deadline) {
			return result, err
		}
		select {
		case <-ctx.Done():
			return result, err
		case <-time.After(delay):
		}
		delay *= 2
	}
}

// isPermanentError recognizes request errors through the client's structured
// classification, including image-pull progress errors with status codes.
// Network, server, unknown, and rate-limit errors remain retryable.
//
// Authorization failures remain retryable too: a renewing registry credential
// can produce the same status as a permanent refusal. Avoiding message matching
// trades extra delay on permanent failures for recovery from transient ones.
// Create, stop, and removal calls handle expected conflicts before this check.
func isPermanentError(err error) bool {
	return cerrdefs.IsNotFound(err) ||
		cerrdefs.IsInvalidArgument(err) ||
		cerrdefs.IsConflict(err)
}

// pullImage reuses local images or pulls a missing image to completion.
// A configured credential for the image's registry authenticates the pull;
// without one the daemon pulls anonymously, as it did before credentials
// could be configured.
func pullImage(ctx context.Context, daemon *client.Client, within time.Duration, image string, registries []contract.Registry) error {
	available, err := withRetries(ctx, within, func(ctx context.Context) (bool, error) {
		_, err := daemon.ImageInspect(ctx, image)
		if cerrdefs.IsNotFound(err) {
			return false, nil
		}
		return err == nil, err
	})
	if err != nil {
		return fmt.Errorf("inspecting image %s: %w", image, err)
	}
	if available {
		return nil
	}

	// Retry the complete pull, including consuming and closing its progress
	// stream. A new request cannot resume the previous stream.
	options := client.ImagePullOptions{}
	if credential, found := contract.CredentialFor(registries, image); found {
		header, err := contract.PullHeader(credential)
		if err != nil {
			return err
		}
		options.RegistryAuth = header
	}
	_, err = withRetries(ctx, within, func(ctx context.Context) (any, error) {
		stream, err := daemon.ImagePull(ctx, image, options)
		if err != nil {
			return nil, err
		}
		return nil, stream.Wait(ctx)
	})
	if err != nil {
		return fmt.Errorf("pulling image %s: %w", image, err)
	}
	return nil
}

// hasStarted distinguishes a container still in Created from one that has left
// that state. Inspection failure is separate from a negative answer.
func hasStarted(ctx context.Context, daemon *client.Client, within time.Duration, id string) (bool, error) {
	inspected, err := withRetries(ctx, within, func(ctx context.Context) (client.ContainerInspectResult, error) {
		return daemon.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	})
	if err != nil {
		return false, fmt.Errorf("inspecting container startup state: %w", err)
	}
	if inspected.Container.State == nil {
		return false, fmt.Errorf("container inspection lacks state; cannot determine whether it started")
	}
	return inspected.Container.State.Status != container.StateCreated, nil
}

// ourContainerID resolves a handle or deterministic name and verifies both
// ownership labels. Missing containers return found=false; foreign containers
// return errors so Watch and Stop cannot act on another project's work.
// Start also supplies the expected execution to reject name collisions. Watch
// and Stop leave it empty so reconciliation can clean up orphaned containers.
func ourContainerID(ctx context.Context, daemon *client.Client, within time.Duration, id, project, execution string) (string, bool, error) {
	inspected, err := withRetries(ctx, within, func(ctx context.Context) (*client.ContainerInspectResult, error) {
		result, err := daemon.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
		if cerrdefs.IsNotFound(err) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return &result, nil
	})
	if err != nil {
		return "", false, fmt.Errorf("inspecting container ownership: %w", err)
	}
	if inspected == nil {
		return "", false, nil
	}
	if inspected.Container.Config == nil {
		return "", false, fmt.Errorf("container inspection lacks configuration; cannot verify label %s", jobLabel)
	}
	if _, ok := inspected.Container.Config.Labels[jobLabel]; !ok {
		return "", false, fmt.Errorf("container lacks ownership label %s", jobLabel)
	}
	if owner := inspected.Container.Config.Labels[projectLabel]; owner != project {
		return "", false, fmt.Errorf("container label %s=%s does not match project %s", projectLabel, owner, project)
	}
	if actual := inspected.Container.Config.Labels[jobLabel]; execution != "" && actual != execution {
		return "", false, fmt.Errorf("container execution %q does not match requested execution %q", actual, execution)
	}
	return inspected.Container.ID, true, nil
}

// remove force-removes a container and treats missing or concurrently removed
// containers as success.
func remove(ctx context.Context, daemon *client.Client, within time.Duration, id string) error {
	_, err := withRetries(ctx, within, func(ctx context.Context) (any, error) {
		// Force permits removal while running; a removal conflict can then be
		// treated as another caller already removing the container.
		_, err := daemon.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: true})
		if isGone(err) {
			return nil, nil
		}
		return nil, err
	})
	if err != nil {
		return fmt.Errorf("removing container: %w", err)
	}
	return nil
}

func isGone(err error) bool {
	return cerrdefs.IsNotFound(err) || cerrdefs.IsConflict(err)
}
