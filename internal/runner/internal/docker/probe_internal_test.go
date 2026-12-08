//go:build integration && ordosprobe

// Live Docker probes require a reachable daemon and explicit opt-in:
//
//	go test -tags 'integration,ordosprobe' -count=1 ./internal/runner/internal/docker/
//
// They cover runtime behavior that HTTP fakes cannot establish: identity labels,
// recovery of completed jobs, project isolation, repeated starts and image errors.
// Each probe uses a random project ID and registers cleanup for its containers.

package docker

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"strings"
	"testing"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/client"

	"code.kilantis.com/ordos/internal/compute"
	"code.kilantis.com/ordos/internal/runner/internal/contract"
)

// Select an existing daemon; when unset, use the driver's default socket.
const probeSocketEnv = "ORDOS_PROBE_DOCKER_SOCKET"

// BusyBox provides the shell commands used by the probes without a custom image.
const probeImage = "busybox:latest"

// Exercise the minimum cleanup timeout accepted by project configuration.
const probeCleanupTimeout = 30 * time.Second

// Allow time for startup to pull an uncached image from a public registry.
const probeWait = 90 * time.Second

// Allow the shell's termination trap to finish while bounding probe duration.
const probeGrace = 5 * time.Second

// probe scopes a runner and its cleanup to one project identifier.
type probe struct {
	*Docker
	project string
}

// newProbe registers cleanup under a fresh project identifier.
func newProbe(t *testing.T) *probe {
	t.Helper()
	return newProbeFor(t, randomProjectID())
}

// newProbeFor also supports restarting a runner for the same prober.
func newProbeFor(t *testing.T, project string) *probe {
	t.Helper()
	runner, err := New(section(probeSocket()), project, probeCleanupTimeout, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("New runner for %s: %v", probeSocket(), err)
	}
	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	if err := runner.CheckHealth(ctx); err != nil {
		t.Fatalf("daemon unavailable at %s: %v; set %s to select another endpoint", probeSocket(), err, probeSocketEnv)
	}
	// Register cleanup after health succeeds to avoid duplicate outage failures.
	prober := &probe{Docker: runner, project: project}
	t.Cleanup(func() { prober.sweep(t) })
	return prober
}

// probeSocket applies the optional environment override.
func probeSocket() string {
	if socket := os.Getenv(probeSocketEnv); socket != "" {
		return socket
	}
	return defaultSocket
}

// section creates Docker configuration for the selected socket.
func section(socket string) []byte {
	return fmt.Appendf(nil, "socket: %s\n", socket)
}

// sweep attempts to remove all containers labeled with this probe's project,
// including those left by a test that failed before normal cleanup.
func (p *probe) sweep(t *testing.T) {
	t.Helper()
	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	containers, err := p.daemon.ContainerList(ctx, client.ContainerListOptions{
		All:     true,
		Filters: client.Filters{}.Add("label", projectLabel+"="+p.project),
	})
	if err != nil {
		t.Errorf("list project %s containers for cleanup: %v", p.project, err)
		return
	}
	for _, container := range containers.Items {
		if _, err := p.daemon.ContainerRemove(ctx, container.ID, client.ContainerRemoveOptions{Force: true}); err != nil && !isGone(err) {
			t.Errorf("remove container %s for project %s: %v", container.ID, p.project, err)
		}
	}
}

// start fails the test if the job cannot be started.
func (p *probe) start(t *testing.T, name string, entrypoint []string) contract.Handle {
	t.Helper()
	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	handle, err := p.Start(ctx, contract.Job{ExecutionID: name, Image: probeImage, Entrypoint: entrypoint})
	if err != nil {
		t.Fatalf("Start job %s: %v", name, err)
	}
	return handle
}

// inspect fails the test if the container cannot be inspected.
func (p *probe) inspect(t *testing.T, id string) client.ContainerInspectResult {
	t.Helper()
	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	container, err := p.daemon.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		t.Fatalf("inspect container %s: %v", id, err)
	}
	return container
}

// randomProjectID generates a valid six-letter ID to reduce overlap between probes.
func randomProjectID() string {
	identifier := make([]byte, 6)
	for i := range identifier {
		identifier[i] = byte('a' + rand.IntN(26))
	}
	return string(identifier)
}

// exits creates an entrypoint that immediately exits with code.
func exits(code int) []string {
	return []string{"/bin/sh", "-c", fmt.Sprintf("exit %d", code)}
}

// sleeps keeps a container running for stop and watch probes.
func sleeps() []string {
	return []string{"/bin/sh", "-c", "sleep 3600"}
}

// traps exits with code on SIGTERM. Background sleep plus wait lets the shell
// handle the signal promptly. The trap delays before exiting so its exit status
// demonstrates that the runtime allowed a grace period instead of killing it.
func traps(code int) []string {
	return []string{"/bin/sh", "-c", fmt.Sprintf("trap 'sleep %s; echo ORDOS_TRAPPED; exit %d' TERM; echo ORDOS_READY; sleep 3600 & wait", trapDelaySeconds, code)}
}

// The trap delay fits inside the one-second minimum termination grace.
const trapDelaySeconds = "0.4"

// waitUntilEnded polls runtime state before testing recovery through a new runner.
func waitUntilEnded(ctx context.Context, prober *probe, id string) error {
	for {
		inspected, err := prober.daemon.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
		if err != nil {
			return err
		}
		if inspected.Container.State != nil && inspected.Container.State.Status == "exited" {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func TestNew_UnreachableSocketAccepted(t *testing.T) {
	// Offline construction lets the server start during a daemon outage and
	// report availability through health checks.
	nowhere := "/ordos/unavailable-daemon.sock"
	runner, err := New(section(nowhere), randomProjectID(), probeCleanupTimeout, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("New with unavailable socket: %v", err)
	}
	if runner == nil {
		t.Fatal("New returned nil runner without error")
	}
}

func TestNew_InvalidConfiguration(t *testing.T) {
	// Configuration errors identify the malformed section or socket.
	for _, c := range []struct {
		name        string
		section     string
		wantMessage string
	}{
		{"non-mapping configuration", "- not a mapping\n", "reading Docker configuration"},
		{"invalid socket URL", "socket: \"tcp://[::1\"\n", "tcp://[::1"},
	} {
		_, err := New([]byte(c.section), randomProjectID(), probeCleanupTimeout, slog.New(slog.DiscardHandler))
		if err == nil {
			t.Errorf("%s returned no error", c.name)
			continue
		}
		if !strings.Contains(err.Error(), c.wantMessage) {
			t.Errorf("%s error lacks configuration detail: %v", c.name, err)
		}
	}
}

func TestCheckHealth_UnreachableSocket(t *testing.T) {
	// Classify the outage separately from a job failure and name the socket.
	nowhere := "/ordos/unavailable-daemon.sock"
	runner, err := New(section(nowhere), randomProjectID(), probeCleanupTimeout, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("client construction failed before health check: %v", err)
	}
	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	err = runner.CheckHealth(ctx)
	if err == nil {
		t.Fatal("health check for unavailable socket returned no error")
	}
	if !strings.Contains(err.Error(), nowhere) {
		t.Errorf("health error omits socket: %v", err)
	}
	if !errors.Is(err, contract.ErrRuntimeDown) {
		t.Errorf("health error does not match ErrRuntimeDown: %v", err)
	}
}

func TestCheckHealth_CreatesNoContainers(t *testing.T) {
	runner := newProbe(t)
	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	for range 3 {
		if err := runner.CheckHealth(ctx); err != nil {
			t.Fatalf("CheckHealth at %s: %v", probeSocket(), err)
		}
	}
	containers, err := runner.ListContainers(ctx)
	if err != nil {
		t.Fatalf("ListContainers: %v", err)
	}
	if len(containers) != 0 {
		t.Errorf("health checks created containers: %v", containers)
	}
}

func TestStart_ReturnsRunningContainer(t *testing.T) {
	runner := newProbe(t)
	began := time.Now()
	handle := runner.start(t, "starts", sleeps())
	t.Logf("Start duration: %s", time.Since(began).Round(time.Millisecond))
	if handle == "" {
		t.Fatal("Start returned empty container handle")
	}
	inspection := runner.inspect(t, string(handle))
	if inspection.Container.State == nil {
		t.Fatal("container inspection lacks state")
	}
	if got := inspection.Container.State.Status; got != "running" {
		t.Errorf("container state after Start = %q, want running", got)
	}
	if got := inspection.Container.Name; !strings.Contains(got, runner.project) {
		t.Errorf("container name %q lacks project ID %s", got, runner.project)
	}
}

func TestListContainers_PreservesExecutionID(t *testing.T) {
	// Labels preserve the complete job name even when the container name was
	// sanitized or truncated by the driver's naming policy.
	runner := newProbe(t)
	names := []string{
		"ordinary",
		strings.Repeat("long", 20),
		"Deploy_Web/Front",
	}
	if len(names[1]) != 80 {
		t.Fatalf("long-name fixture length = %d, want 80 characters", len(names[1]))
	}
	for _, name := range names {
		runner.start(t, name, sleeps())
	}
	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	containers, err := runner.ListContainers(ctx)
	if err != nil {
		t.Fatalf("ListContainers: %v", err)
	}
	listedNames := map[string]bool{}
	for _, container := range containers {
		listedNames[container.ExecutionID] = true
	}
	for _, name := range names {
		if !listedNames[name] {
			t.Errorf("listed job names %v omit original name %q", listedNames, name)
		}
	}
}

func TestWatch_ReturnsExitCodeUntilExplicitStop(t *testing.T) {
	runner := newProbe(t)
	handle := runner.start(t, "watched", exits(7))
	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	code, err := runner.Watch(ctx, handle)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	if code != 7 {
		t.Errorf("exit code = %d, want 7", code)
	}
	if _, err := runner.daemon.ContainerInspect(ctx, string(handle), client.ContainerInspectOptions{}); err != nil {
		t.Fatalf("Watch removed completed container: %v", err)
	}
	if err := runner.Stop(ctx, handle, 0); err != nil {
		t.Fatal(err)
	}
	_, err = runner.daemon.ContainerInspect(ctx, string(handle), client.ContainerInspectOptions{})
	if !cerrdefs.IsNotFound(err) {
		t.Errorf("inspect after Stop = %v, want container not found", err)
	}
}

func TestStart_ReusesRunningContainer(t *testing.T) {
	// Recover the existing container after a repeated create or lost response.
	runner := newProbe(t)
	first := runner.start(t, "twice", sleeps())
	began := runner.inspect(t, string(first)).Container.State.StartedAt
	second := runner.start(t, "twice", sleeps())
	if first != second {
		t.Errorf("repeated Start returned different handles: %q and %q", first, second)
	}
	container := runner.inspect(t, string(second)).Container
	if container.State.StartedAt != began {
		t.Errorf("container start timestamp changed from %s to %s",
			began, container.State.StartedAt)
	}
	if container.RestartCount != 0 {
		t.Errorf("restart count = %d, want 0", container.RestartCount)
	}
}

func TestStop_AllowsPreparedTrapToComplete(t *testing.T) {
	runner := newProbe(t)
	handle := runner.start(t, "trapping", traps(42))
	ctx, cancel := context.WithTimeout(t.Context(), probeWait)
	defer cancel()
	logs, err := runner.daemon.ContainerLogs(ctx, string(handle), client.ContainerLogsOptions{ShowStdout: true, Follow: true})
	if err != nil {
		t.Fatal(err)
	}
	defer logs.Close()
	scanner := bufio.NewScanner(logs)
	// Docker multiplexing headers precede the line, so match its marker suffix.
	if !scanner.Scan() || !strings.HasSuffix(scanner.Text(), "ORDOS_READY") {
		t.Fatalf("trap not ready: %v", scanner.Err())
	}
	stopped := make(chan error, 1)
	go func() { stopped <- runner.Stop(ctx, handle, probeGrace) }()
	if !scanner.Scan() || !strings.HasSuffix(scanner.Text(), "ORDOS_TRAPPED") {
		t.Fatalf("trap did not complete: %v", scanner.Err())
	}
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	if _, err := runner.daemon.ContainerInspect(ctx, string(handle), client.ContainerInspectOptions{}); !cerrdefs.IsNotFound(err) {
		t.Fatalf("container remains after stop: %v", err)
	}
}

func TestStop_AlreadyRemovedContainer(t *testing.T) {
	// Reconciliation may repeat an already completed stop.
	runner := newProbe(t)
	handle := runner.start(t, "gone", exits(0))
	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	if _, err := runner.Watch(ctx, handle); err != nil {
		t.Fatalf("Watch: %v", err)
	}
	if err := runner.Stop(ctx, handle, probeGrace); err != nil {
		t.Fatal(err)
	}
	if err := runner.Stop(ctx, handle, probeGrace); err != nil {
		t.Errorf("Stop already removed container: %v", err)
	}
}

func TestWatch_RecoversCompletedJobAfterRunnerRestart(t *testing.T) {
	// Docker retains completed containers and their exit status without Watch.
	project := randomProjectID()
	runner := newProbeFor(t, project)
	handle := runner.start(t, "unfollowed", exits(9))

	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	if err := waitUntilEnded(ctx, runner, string(handle)); err != nil {
		t.Fatalf("wait for unobserved container exit: %v", err)
	}

	// Construct a fresh runner without sharing the original runner's memory.
	restarted := newProbeFor(t, project)
	containers, err := restarted.ListContainers(ctx)
	if err != nil {
		t.Fatalf("ListContainers after runner restart: %v", err)
	}
	var found contract.Handle
	for _, container := range containers {
		if container.ExecutionID == "unfollowed" {
			found = container.Handle
		}
	}
	if found == "" {
		t.Fatalf("restarted runner omitted completed container: %v", containers)
	}
	code, err := restarted.Watch(ctx, found)
	if err != nil {
		t.Fatalf("Watch recovered container: %v", err)
	}
	if code != 9 {
		t.Errorf("recovered exit code = %d, want 9", code)
	}
}

func TestListContainers_IsolatesProjects(t *testing.T) {
	// Cross-project listings could cause reconciliation to stop another job.
	first := newProbe(t)
	other := newProbe(t)
	first.start(t, "of-the-first", sleeps())
	other.start(t, "of-the-second", sleeps())

	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	for _, project := range []struct {
		probe    *probe
		want     string
		otherJob string
	}{
		{first, "of-the-first", "of-the-second"},
		{other, "of-the-second", "of-the-first"},
	} {
		containers, err := project.probe.ListContainers(ctx)
		if err != nil {
			t.Fatalf("ListContainers project %s: %v", project.probe.project, err)
		}
		listedNames := map[string]bool{}
		for _, container := range containers {
			listedNames[container.ExecutionID] = true
		}
		if !listedNames[project.want] {
			t.Errorf("project %s listing %v omits its container %s", project.probe.project, listedNames, project.want)
		}
		if listedNames[project.otherJob] {
			t.Errorf("project %s listing includes foreign container %s", project.probe.project, project.otherJob)
		}
	}
}

func TestWatch_RejectsAnotherProjectsContainer(t *testing.T) {
	// Handles alone do not establish ownership; Watch and Stop check labels.
	owner := newProbe(t)
	other := newProbe(t)
	handle := owner.start(t, "of-the-first", sleeps())

	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	if _, err := other.Watch(ctx, handle); err == nil {
		t.Fatal("Watch accepted foreign project container")
	}
	if err := other.Stop(ctx, handle, probeGrace); err == nil {
		t.Error("Stop accepted foreign project container")
	}
	inspection := owner.inspect(t, string(handle))
	if inspection.Container.State == nil || inspection.Container.State.Status != "running" {
		t.Errorf("foreign container state changed: %v", inspection.Container.State)
	}
}

func TestStart_MissingImage(t *testing.T) {
	// Docker pulls before create and reports a missing image immediately as a
	// CreateError. Kubernetes lets the kubelet retry until startup times out,
	// then classifies known image failures as CreateError too.
	runner := newProbe(t)
	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	image := "ordos-probe-no-registry-gives-this:" + randomProjectID()
	began := time.Now()
	_, err := runner.Start(ctx, contract.Job{ExecutionID: "unpullable", Image: image, Entrypoint: exits(0)})
	took := time.Since(began)
	t.Logf("missing image Start duration: %s; error: %v", took.Round(time.Millisecond), err)
	if err == nil {
		t.Fatal("missing image returned no start error")
	}
	if got := contract.FailureOf(err); got != contract.CreateError {
		t.Errorf("failure stage = %v, want CreateError", got)
	}
	if !strings.Contains(err.Error(), image) {
		t.Errorf("start error omits missing image name: %v", err)
	}
	if took >= probeWait {
		t.Errorf("missing image Start duration = %s, reached caller timeout", took)
	}
	if !strings.Contains(err.Error(), runner.socket) {
		t.Errorf("start error omits daemon socket: %v", err)
	}
	containers, err := runner.ListContainers(ctx)
	if err != nil {
		t.Fatalf("ListContainers: %v", err)
	}
	if len(containers) != 0 {
		t.Errorf("failed start left containers: %v", containers)
	}
}

func TestStart_InvalidMemoryLimit(t *testing.T) {
	// A rejected create is classified without exposing the job environment.
	runner := newProbe(t)
	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	began := time.Now()
	_, err := runner.Start(ctx, contract.Job{
		ExecutionID: "unmakeable",
		Image:       probeImage,
		Entrypoint:  exits(0),
		Limits:      compute.Values{Memory: 1},
		Environment: map[string]string{"ORDOS_TOKEN": "the-secret-of-this-job"},
	})
	took := time.Since(began)
	t.Logf("invalid memory Start duration: %s; error: %v", took.Round(time.Millisecond), err)
	if err == nil {
		t.Fatal("one-byte memory limit returned no start error")
	}
	if got := contract.FailureOf(err); got != contract.CreateError {
		t.Errorf("failure stage = %v, want CreateError", got)
	}
	if strings.Contains(err.Error(), "the-secret-of-this-job") {
		t.Errorf("start error exposes job environment: %v", err)
	}
	containers, err := runner.ListContainers(ctx)
	if err != nil {
		t.Fatalf("ListContainers: %v", err)
	}
	if len(containers) != 0 {
		t.Errorf("failed start left containers: %v", containers)
	}
}

func TestStart_DoesNotRestartCompletedContainer(t *testing.T) {
	// Docker permits restarting exited containers. Inspect before starting to
	// prevent duplicate execution under the same token after a repeated launch.
	runner := newProbe(t)
	first := runner.start(t, "twice-over", exits(3))
	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	if err := waitUntilEnded(ctx, runner, string(first)); err != nil {
		t.Fatalf("wait for container exit: %v", err)
	}
	ended := runner.inspect(t, string(first)).Container

	second := runner.start(t, "twice-over", exits(3))
	if first != second {
		t.Errorf("repeated Start handle = %q, want original %q", second, first)
	}
	container := runner.inspect(t, string(second)).Container
	if container.State.Status != "exited" {
		t.Errorf("completed container state = %q, want exited", container.State.Status)
	}
	if container.State.StartedAt != ended.State.StartedAt {
		t.Errorf("completed container start timestamp = %s, want unchanged %s",
			container.State.StartedAt, ended.State.StartedAt)
	}
	code, err := runner.Watch(ctx, second)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	if code != 3 {
		t.Errorf("exit code = %d, want 3", code)
	}
}

func TestWatch_CancellationPreservesRunningContainer(t *testing.T) {
	runner := newProbe(t)
	handle := runner.start(t, "given-up-on", sleeps())
	ctx, done := context.WithTimeout(context.Background(), time.Second)
	defer done()
	code, err := runner.Watch(ctx, handle)
	if err == nil {
		t.Fatalf("cancelled Watch returned code %d without error", code)
	}
	t.Logf("cancelled Watch error: %v", err)
	cleanupCtx, cancel := context.WithTimeout(context.Background(), probeWait)
	defer cancel()
	containers, err := runner.ListContainers(cleanupCtx)
	if err != nil {
		t.Fatalf("ListContainers after cancelled Watch: %v", err)
	}
	if len(containers) != 1 || containers[0].Handle != handle {
		t.Fatalf("cancelled Watch lost recoverable container: %v", containers)
	}
	if state := runner.inspect(t, string(handle)).Container.State; state == nil || state.Status != "running" {
		t.Fatalf("cancelled Watch changed running container: %+v", state)
	}
}

func TestStop_ZeroGraceUsesOneSecondMinimum(t *testing.T) {
	runner := newProbe(t)
	handle := runner.start(t, "trapping", traps(42))
	ctx, cancel := context.WithTimeout(t.Context(), probeWait)
	defer cancel()
	logs, err := runner.daemon.ContainerLogs(ctx, string(handle), client.ContainerLogsOptions{ShowStdout: true, Follow: true})
	if err != nil {
		t.Fatal(err)
	}
	defer logs.Close()
	scanner := bufio.NewScanner(logs)
	// Docker multiplexing headers precede the line, so match its marker suffix.
	if !scanner.Scan() || !strings.HasSuffix(scanner.Text(), "ORDOS_READY") {
		t.Fatalf("trap not ready: %v", scanner.Err())
	}
	stopped := make(chan error, 1)
	go func() { stopped <- runner.Stop(ctx, handle, 0) }()
	if !scanner.Scan() || !strings.HasSuffix(scanner.Text(), "ORDOS_TRAPPED") {
		t.Fatalf("trap did not complete: %v", scanner.Err())
	}
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	if _, err := runner.daemon.ContainerInspect(ctx, string(handle), client.ContainerInspectOptions{}); !cerrdefs.IsNotFound(err) {
		t.Fatalf("container remains after stop: %v", err)
	}
}

func TestStart_CAEnvironment(t *testing.T) {
	p := newProbe(t)
	ctx, cancel := context.WithTimeout(t.Context(), probeWait)
	defer cancel()
	const ca = "first line\nsecond line\n"
	handle, err := p.Start(ctx, contract.Job{ExecutionID: "ca", Image: probeImage,
		Environment: map[string]string{"ORDOS_CA_PEM": ca},
		Entrypoint:  []string{"/bin/sh", "-c", "test \"$ORDOS_CA_PEM\" = '" + ca + "'"},
	})
	if err != nil {
		t.Fatal(err)
	}
	container := p.inspect(t, string(handle))
	if len(container.Container.Mounts) != 0 {
		t.Fatalf("unexpected mounts: %v", container.Container.Mounts)
	}
	if code, err := p.Watch(ctx, handle); err != nil || code != 0 {
		t.Fatalf("CA environment: exit %d, %v", code, err)
	}
}

// The container reads its own cgroup, so the probe checks the limits Docker
// enforces rather than the request it was sent. Amounts Docker cannot apply are
// named in ordos log.
func TestStart_EnforcesComputeInTheContainerCgroup(t *testing.T) {
	runner := newProbe(t)
	var logs bytes.Buffer
	runner.log = slog.New(slog.NewTextHandler(&logs, nil))
	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	check := `test "$(cat /sys/fs/cgroup/memory.max)" = 67108864 &&
test "$(cat /sys/fs/cgroup/memory.low)" = 33554432 &&
test "$(cat /sys/fs/cgroup/cpu.max)" = "50000 100000"`
	handle, err := runner.Start(ctx, contract.Job{
		ExecutionID: "compute",
		Image:       probeImage,
		Entrypoint:  []string{"/bin/sh", "-c", check},
		Requests:    compute.Values{CPU: 100, Memory: 32 << 20, Disk: 1 << 30},
		Limits:      compute.Values{CPU: 500, Memory: 64 << 20, Disk: 2 << 30},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if code, err := runner.Watch(ctx, handle); err != nil || code != 0 {
		t.Fatalf("cgroup check exited %d (%v); want memory.max 64Mi, memory.low 32Mi and cpu.max 50000 100000", code, err)
	}
	for _, ignored := range []string{"requests.cpu", "requests.disk", "limits.disk"} {
		if !strings.Contains(logs.String(), ignored) {
			t.Errorf("project log does not name ignored %s: %s", ignored, logs.String())
		}
	}
}
