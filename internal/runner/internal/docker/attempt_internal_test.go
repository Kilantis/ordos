package docker

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"code.kilantis.com/ordos/internal/compute"
	"code.kilantis.com/ordos/internal/runner/internal/contract"
)

// A valid project identifier used in container names and ownership labels.
const testProjectID = "brest"

// The daemon's container ID, distinct from the name requested at creation.
const testContainerID = "9f8e7d6c5b4a3f2e1d0c9b8a7f6e5d4c3b2a1f0e9d8c7b6a5f4e3d2c1b0a9f8e"

// Default exit status returned by the fake daemon.
const testExitCode = 7

// daemon records HTTP requests and provides replaceable handlers for Docker API
// routes, letting tests inspect the actual serialized create request.
type daemon struct {
	mutex sync.Mutex
	// Requests in arrival order.
	requests []request
	// Last decoded create request.
	createRequest container.CreateRequest

	// Known container IDs and accepted create names. Reject unknown names so
	// identity errors cannot pass through permissive handlers. Removal does not
	// update this map; tests simulate absent containers through route responses.
	containers map[string]bool
	// Generate distinct names for creates without an explicit name.
	unnamed int

	// Override individual routes to exercise failures and lifecycle transitions.
	image   http.HandlerFunc
	pull    http.HandlerFunc
	list    http.HandlerFunc
	create  http.HandlerFunc
	start   http.HandlerFunc
	inspect http.HandlerFunc
	wait    http.HandlerFunc
	stop    http.HandlerFunc
	remove  http.HandlerFunc
}

// request records a method, normalized route and query parameters.
type request struct {
	method string
	route  string
	query  url.Values
}

// Routes omit the API version prefix and, for container operations, the ID/name.
const (
	pinging         = "/_ping"
	pulling         = "/images/create"
	listing         = "/containers/json"
	creating        = "/containers/create"
	inspectingImage = "/images/" + jobImage + "/json"
	starting        = "/start"
	inspecting      = "/json"
	waiting         = "/wait"
	stopping        = "/stop"
	removing        = ""
)

// newTestRunner constructs a runner directly, without sending setup requests.
func newTestRunner(t *testing.T) (*Docker, *daemon) {
	t.Helper()
	fake := newFakeDaemon()
	runner := &Docker{log: slog.New(slog.DiscardHandler), daemon: newPipeClient(t, fake), socket: testSocket, project: testProjectID}
	runner.SetCleanupTimeout(testTimeout)
	return runner, fake
}

// newDisconnectingRunner fails dialing after count successful connections.
func newDisconnectingRunner(t *testing.T, count int) (*Docker, *daemon) {
	t.Helper()
	fake := newFakeDaemon()
	runner := &Docker{log: slog.New(slog.DiscardHandler), daemon: newDisconnectingClient(t, fake, count), socket: testSocket, project: testProjectID}
	runner.SetCleanupTimeout(testTimeout)
	return runner, fake
}

// newFakeDaemon initializes successful handlers and one known container, allowing
// Watch and Stop tests to model recovery without a preceding Start.
func newFakeDaemon() *daemon {
	return &daemon{
		containers: map[string]bool{testContainerID: true},
		image:      answers(http.StatusOK, map[string]string{"Id": "sha256:" + testContainerID}),
		pull:       pulled(),
		list:       answers(http.StatusOK, []container.Summary{}),
		create:     answers(http.StatusCreated, container.CreateResponse{ID: testContainerID}),
		start:      answers(http.StatusNoContent, nil),
		// Default to never started; tests set running/exited states explicitly.
		inspect: inspected(container.StateCreated, map[string]string{jobLabel: "build", projectLabel: testProjectID}),
		wait:    answers(http.StatusOK, container.WaitResponse{StatusCode: testExitCode}),
		stop:    answers(http.StatusNoContent, nil),
		remove:  answers(http.StatusNoContent, nil),
	}
}

// Default timeout with scheduling headroom; timeout tests override it.
const testTimeout = 30 * time.Second

// The first call consumes part of this budget, leaving too little for the first
// retry delay. Use it when testing error content rather than retry behavior.
const noRetryBudget = firstRetryWait

// Diagnostic address only; the fake daemon is reached through net.Pipe.
const testSocket = "/ordos/none.sock"

// newPipeClient uses HTTP over net.Pipe to exercise streaming and cancellation without
// opening a listening socket.
func newPipeClient(t *testing.T, handler http.Handler) *client.Client {
	t.Helper()
	apiClient, err := client.New(client.WithHost("unix://"+testSocket), client.WithDialContext(pipeDialer(t, handler)))
	if err != nil {
		t.Fatalf("create client for %s: %v", testSocket, err)
	}
	t.Cleanup(func() { _ = apiClient.Close() })
	return apiClient
}

// newDisconnectingClient fails dialing after count connections. Disabling keep-alives makes
// the cutoff correspond to requests. A real dial failure exercises the Docker
// client's private connection-error classification.
func newDisconnectingClient(t *testing.T, handler http.Handler, count int) *client.Client {
	t.Helper()
	dial := pipeDialer(t, handler)
	var dials atomic.Int64
	// Set the host before the HTTP client: WithHost configures the existing
	// transport and would otherwise replace our custom dialer.
	apiClient, err := client.New(
		client.WithHost("unix://"+testSocket),
		client.WithHTTPClient(&http.Client{Transport: &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				if dials.Add(1) > int64(count) {
					// Simulate a missing Unix socket.
					return nil, fmt.Errorf("dial unix %s: connect: %w", testSocket, fs.ErrNotExist)
				}
				return dial(ctx, network, addr)
			},
		}}),
	)
	if err != nil {
		t.Fatalf("create client for %s with %d allowed connections: %v", testSocket, count, err)
	}
	t.Cleanup(func() { _ = apiClient.Close() })
	return apiClient
}

// pipeDialer serves the handler on in-process pipe connections.
func pipeDialer(t *testing.T, handler http.Handler) func(context.Context, string, string) (net.Conn, error) {
	t.Helper()
	opened := make(chan net.Conn)
	closing := make(chan struct{})
	server := &http.Server{Handler: handler}
	served := make(chan struct{})
	t.Cleanup(func() {
		close(closing)
		_ = server.Close()
		<-served
	})
	go func() {
		defer close(served)
		_ = server.Serve(piped{opened: opened, closing: closing})
	}()
	return func(ctx context.Context, _, _ string) (net.Conn, error) {
		clientConn, serverConn := net.Pipe()
		select {
		case opened <- serverConn:
			return clientConn, nil
		case <-ctx.Done():
			clientConn.Close()
			serverConn.Close()
			return nil, ctx.Err()
		case <-closing:
			clientConn.Close()
			serverConn.Close()
			return nil, net.ErrClosed
		}
	}
}

// piped adapts accepted pipe ends to net.Listener until test cleanup.
type piped struct {
	opened  chan net.Conn
	closing chan struct{}
}

func (p piped) Accept() (net.Conn, error) {
	select {
	case connection := <-p.opened:
		return connection, nil
	case <-p.closing:
		return nil, net.ErrClosed
	}
}

func (p piped) Close() error { return nil }

func (p piped) Addr() net.Addr { return pipeAddress{} }

// pipeAddress supplies the listener address required by net/http.
type pipeAddress struct{}

func (pipeAddress) Network() string { return "pipe" }

func (pipeAddress) String() string { return testSocket }

func (d *daemon) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	operation, containerID := route(r.URL.Path)

	d.mutex.Lock()
	d.requests = append(d.requests, request{method: r.Method, route: operation, query: r.URL.Query()})
	if operation == creating {
		_ = json.NewDecoder(r.Body).Decode(&d.createRequest)
	}
	exists := d.containers[containerID]
	handler := map[string]http.HandlerFunc{
		pinging:         answers(http.StatusOK, nil),
		inspectingImage: d.image,
		pulling:         d.pull,
		listing:         d.list,
		creating:        d.create,
		starting:        d.start,
		inspecting:      d.inspect,
		waiting:         d.wait,
		stopping:        d.stop,
		removing:        d.remove,
	}[operation]
	d.mutex.Unlock()

	if handler == nil {
		answers(http.StatusNotFound, errorBody("no such route: "+operation))(w, r)
		return
	}
	// Reject unknown identities before dispatching a test's route handler.
	if containerID != "" && !exists {
		answers(http.StatusNotFound, errorBody("no such container: "+containerID))(w, r)
		return
	}
	if operation == creating {
		d.handleCreate(r.URL.Query().Get("name"), handler, w, r)
		return
	}
	handler(w, r)
}

// handleCreate reserves a create name and reports conflicts. Accepted creates keep the
// name even if the connection fails; rejected creates release it after the
// handler returns. This models recovery after a lost create response.
func (d *daemon) handleCreate(name string, handler http.HandlerFunc, w http.ResponseWriter, r *http.Request) {
	d.mutex.Lock()
	if name == "" {
		// Generate a name when the request omitted one.
		d.unnamed++
		name = "the-daemons-own-" + strconv.Itoa(d.unnamed)
	}
	if d.containers[name] {
		d.mutex.Unlock()
		answers(http.StatusConflict, errorBody(`Conflict. The container name "/`+name+`" is already in use`))(w, r)
		return
	}
	d.containers[name] = true
	d.mutex.Unlock()

	response := &status{ResponseWriter: w}
	handler(response, r)
	if response.code < http.StatusBadRequest {
		return
	}
	d.mutex.Lock()
	defer d.mutex.Unlock()
	delete(d.containers, name)
}

// status records the response code while preserving Flusher and Hijacker for
// handlers that simulate stalled streams or disconnected clients.
type status struct {
	http.ResponseWriter
	code int
}

func (s *status) WriteHeader(code int) {
	s.code = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *status) Flush() {
	if flusher, ok := s.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (s *status) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hijacker, ok := s.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, fmt.Errorf("create response writer does not support hijacking")
	}
	return hijacker.Hijack()
}

// route strips the API version and separates container names/IDs from operations.
func route(path string) (operation, containerID string) {
	if versionedPath, found := strings.CutPrefix(path, "/v1."); found {
		if _, after, cut := strings.Cut(versionedPath, "/"); cut {
			path = "/" + after
		}
	}
	containerPath, found := strings.CutPrefix(path, "/containers/")
	if !found {
		return path, ""
	}
	// These collection endpoints contain no container identity.
	if containerPath == "create" || containerPath == "json" {
		return path, ""
	}
	named, rest, more := strings.Cut(containerPath, "/")
	if !more {
		return removing, named
	}
	return "/" + rest, named
}

// Derive the default create name from the shared job fixture.
var testContainerName = containerName(testProjectID, testJob().ExecutionID)

// sent returns recorded requests for a normalized route.
func (d *daemon) sent(route string) []request {
	d.mutex.Lock()
	defer d.mutex.Unlock()
	var requests []request
	for _, request := range d.requests {
		if request.route == route {
			requests = append(requests, request)
		}
	}
	return requests
}

// allRequests copies the request log for assertion diagnostics.
func (d *daemon) allRequests() []request {
	d.mutex.Lock()
	defer d.mutex.Unlock()
	return append([]request(nil), d.requests...)
}

// creation returns the last decoded create request.
func (d *daemon) creation() container.CreateRequest {
	d.mutex.Lock()
	defer d.mutex.Unlock()
	return d.createRequest
}

// removalRequested reports whether a remove request was received.
func (d *daemon) removalRequested() bool {
	return len(d.sent(removing)) > 0
}

// answers writes a Docker API response with an optional JSON body.
func answers(status int, body any) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Api-Version", "1.51")
		if body == nil {
			w.WriteHeader(status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
}

// pulled streams progress followed by optional registry errors.
func pulled(messages ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Api-Version", "1.51")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"Pulling from library/alpine"}` + "\n"))
		for _, message := range messages {
			_, _ = w.Write([]byte(`{"errorDetail":{"code":404,"message":"` + message + `"},"error":"` + message + `"}` + "\n"))
		}
	}
}

// inspected creates a response with the requested state and ownership labels.
func inspected(status container.ContainerState, labels map[string]string) http.HandlerFunc {
	return inspectResponse(container.InspectResponse{
		State:  &container.State{Status: status},
		Config: &container.Config{Image: jobImage, Labels: labels},
	})
}

// inspectResponse permits partial inspect responses, including missing State or Config.
func inspectResponse(response container.InspectResponse) http.HandlerFunc {
	response.ID = testContainerID
	return answers(http.StatusOK, response)
}

// errorBody creates a Docker error response body.
func errorBody(message string) map[string]string {
	return map[string]string{"message": message}
}

// testJob supplies a valid launch request.
func testJob() contract.Job {
	return contract.Job{
		ExecutionID: "build",
		Image:       jobImage,
		Entrypoint:  []string{"sh", "-c", "the shell that fetches the worker"},
		Environment: map[string]string{"ORDOS_JOB": "build", "ORDOS_TOKEN": "a-token"},
	}
}

func TestStart_ReturnsContainerID(t *testing.T) {
	runner, daemon := newTestRunner(t)

	handle, err := runner.Start(t.Context(), testJob())

	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if string(handle) != testContainerID {
		t.Fatalf("handle = %q, want daemon container ID %q", handle, testContainerID)
	}
	requests := daemon.sent(creating)
	if len(requests) != 1 {
		t.Fatalf("create requests = %d, want 1", len(requests))
	}
	// The deterministic create name recovers lost responses; the returned
	// handle is the daemon ID used by subsequent Watch and Stop calls.
	name := requests[0].query.Get("name")
	if name != testContainerName {
		t.Errorf("requested container name = %q, want %q", name, testContainerName)
	}
	if string(handle) == name {
		t.Errorf("handle = requested name %q, want daemon container ID", name)
	}
	// Verify the returned ID can address a later operation.
	if _, err := runner.Watch(t.Context(), handle); err != nil {
		t.Fatalf("Watch container %s: %v", handle, err)
	}
	if len(daemon.sent(waiting)) != 1 {
		t.Errorf("Watch %s requests = %v, want one wait for %s", handle, daemon.allRequests(), testContainerID)
	}
}

// The entrypoint fetches the worker; launch needs no mounts or archive upload.
func TestStart_NoMountsOrFileInjection(t *testing.T) {
	runner, daemon := newTestRunner(t)

	job := testJob()
	job.Environment["ORDOS_CA_PEM"] = "public CA\n"
	if _, err := runner.Start(t.Context(), job); err != nil {
		t.Fatalf("Start: %v", err)
	}

	config := daemon.creation()
	for _, mount := range []struct {
		name  string
		count int
	}{
		{name: "bind mounts", count: len(config.HostConfig.Binds)},
		{name: "mounts", count: len(config.HostConfig.Mounts)},
		{name: "inherited volumes", count: len(config.HostConfig.VolumesFrom)},
	} {
		if mount.count != 0 {
			t.Errorf("%s = %d, want none", mount.name, mount.count)
		}
	}
	for _, request := range daemon.allRequests() {
		if strings.HasSuffix(request.route, "/archive") {
			t.Errorf("Start injected files with %s %s", request.method, request.route)
		}
	}
}

// Check the serialized launch configuration, especially the entrypoint that
// replaces the image default and bootstraps the worker.
func TestStart_CreateRequestMatchesJob(t *testing.T) {
	runner, daemon := newTestRunner(t)
	runner.network = "ordos-board_default"
	// Nonzero values detect omitted resource fields.
	job := testJob()
	job.Limits = compute.Values{CPU: 1500, Memory: 536870912, Disk: 2147483648}
	job.Requests = compute.Values{Memory: 268435456}

	if _, err := runner.Start(t.Context(), job); err != nil {
		t.Fatalf("Start: %v", err)
	}

	config := daemon.creation()
	if !slices.Equal(config.Entrypoint, job.Entrypoint) {
		t.Errorf("entrypoint = %q, want worker bootstrap %q",
			config.Entrypoint, job.Entrypoint)
	}
	if config.Image != job.Image {
		t.Errorf("image = %q, want %q", config.Image, job.Image)
	}
	if config.HostConfig.NetworkMode != "ordos-board_default" {
		t.Fatalf("network = %q, want ordos-board_default", config.HostConfig.NetworkMode)
	}
	wantEnv := []string{"ORDOS_JOB=build", "ORDOS_TOKEN=a-token"}
	if !slices.Equal(config.Env, wantEnv) {
		t.Errorf("environment = %q, want %q", config.Env, wantEnv)
	}
	wantLabels := map[string]string{jobLabel: "build", projectLabel: testProjectID}
	if !maps.Equal(config.Labels, wantLabels) {
		t.Errorf("labels = %v, want ownership labels %v", config.Labels, wantLabels)
	}
	// Convert millicores to Docker NanoCPUs.
	const inBillionths = 1500000000
	if got := config.HostConfig.NanoCPUs; got != inBillionths {
		t.Errorf("NanoCPUs = %d, want %d for %d millicores",
			got, inBillionths, job.Limits.CPU)
	}
	if got := config.HostConfig.Memory; got != job.Limits.Memory {
		t.Errorf("memory limit = %d bytes, want %d", got, job.Limits.Memory)
	}
	if got := config.HostConfig.MemoryReservation; got != job.Requests.Memory {
		t.Errorf("memory reservation = %d bytes, want %d", got, job.Requests.Memory)
	}
	// Docker applies no disk size: the storage option fails on common setups.
	if config.HostConfig.StorageOpt != nil {
		t.Errorf("storage options = %v, want none", config.HostConfig.StorageOpt)
	}
}

// Pin json-file so launch does not inherit a daemon logging driver that needs
// configuration unavailable in the job request.
func TestStart_UsesJSONFileLogging(t *testing.T) {
	runner, daemon := newTestRunner(t)

	if _, err := runner.Start(t.Context(), testJob()); err != nil {
		t.Fatalf("Start: %v", err)
	}

	const want = "json-file"
	if got := daemon.creation().HostConfig.LogConfig.Type; got != want {
		t.Errorf("logging driver = %q, want %q", got, want)
	}
}

// Classify failures by lifecycle stage while retaining the runtime diagnostic.
func TestStart_FailureClassificationAndMessage(t *testing.T) {
	// Image failures exercise pull only when the image is absent locally.
	pulls := func(d *daemon) { d.image = answers(http.StatusNotFound, errorBody("no such image")) }
	cases := []struct {
		name             string
		configureFailure func(*daemon)
		want             contract.Failure
		wantMessage      string
	}{
		{
			name:             "missing registry image",
			configureFailure: func(d *daemon) { pulls(d); d.pull = pulled("manifest for " + jobImage + " not found") },
			want:             contract.CreateError,
			wantMessage:      "manifest for",
		},
		{
			name: "pull request failure",
			configureFailure: func(d *daemon) {
				pulls(d)
				d.pull = answers(http.StatusInternalServerError, errorBody("daemon unavailable"))
			},
			want:        contract.CreateError,
			wantMessage: "daemon unavailable",
		},
		{
			name:             "image inspection failure",
			configureFailure: func(d *daemon) { d.image = answers(http.StatusInternalServerError, errorBody("daemon unavailable")) },
			want:             contract.CreateError,
			wantMessage:      "daemon unavailable",
		},
		{
			name: "container start failure",
			configureFailure: func(d *daemon) {
				d.start = answers(http.StatusInternalServerError, errorBody("no space left on device"))
			},
			want:        contract.StartError,
			wantMessage: "no space left on device",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runner, daemon := newTestRunner(t)
			tc.configureFailure(daemon)

			handle, err := runner.Start(t.Context(), testJob())

			if err == nil {
				t.Fatalf("failed operation returned handle %s without error", handle)
			}
			if got := contract.FailureOf(err); got != tc.want {
				t.Errorf("error %v has stage %s, want %s", err, got, tc.want)
			}
			if tc.wantMessage != "" && !strings.Contains(err.Error(), tc.wantMessage) {
				t.Errorf("error = %v, want substring %q", err, tc.wantMessage)
			}
		})
	}
}

// Connection failures retain the lifecycle stage at which they occurred.
func TestStart_ConnectionFailureClassification(t *testing.T) {
	// Requests proceed through API negotiation, image inspection and create.
	// Cut connectivity before create or before start to exercise both stages.
	const (
		beforeNegotiation = 0
		beforeCreate      = 2
		beforeStart       = 3
	)
	cases := []struct {
		name        string
		connections int
		want        contract.Failure
	}{
		{
			name:        "unavailable before first request",
			connections: beforeNegotiation,
			want:        contract.CreateError,
		},
		{
			name:        "connection lost before create",
			connections: beforeCreate,
			want:        contract.CreateError,
		},
		{
			name:        "connection lost before start",
			connections: beforeStart,
			want:        contract.StartError,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runner, _ := newDisconnectingRunner(t, tc.connections)

			handle, err := runner.Start(t.Context(), testJob())

			if err == nil {
				t.Fatalf("connection failure returned handle %s without error", handle)
			}
			if got := contract.FailureOf(err); got != tc.want {
				t.Errorf("error %v has stage %s, want %s", err, got, tc.want)
			}
		})
	}
}

// Local images need no registry access, including images built by ordos.
func TestStart_UsesLocalImage(t *testing.T) {
	runner, daemon := newTestRunner(t)

	if _, err := runner.Start(t.Context(), testJob()); err != nil {
		t.Fatalf("Start: %v", err)
	}

	if requests := daemon.sent(pulling); len(requests) != 0 {
		t.Errorf("Start pulled locally available image %s", jobImage)
	}
}

func TestWatch_PreservesExitCodeUntilExplicitStop(t *testing.T) {
	runner, daemon := newTestRunner(t)

	code, err := runner.Watch(t.Context(), contract.Handle(testContainerID))

	if err != nil {
		t.Fatalf("Watch container %s: %v", testContainerID, err)
	}
	if code != testExitCode {
		t.Errorf("container %s exit code = %d, want %d", testContainerID, code, testExitCode)
	}
	if daemon.removalRequested() {
		t.Fatal("Watch removed the container before its outcome was acknowledged")
	}
	if recovered, err := runner.Watch(t.Context(), contract.Handle(testContainerID)); err != nil || recovered != code {
		t.Fatalf("recovered Watch = (%d, %v), want (%d, nil)", recovered, err, code)
	}
	if err := runner.Stop(t.Context(), contract.Handle(testContainerID), 0); err != nil {
		t.Fatal(err)
	}
	if !daemon.removalRequested() {
		t.Fatal("explicit Stop did not remove completed container")
	}
}

func TestWatch_InterruptedObservationLeavesContainerForRecovery(t *testing.T) {
	cancelled, cancel := context.WithCancel(t.Context())
	defer cancel()
	cases := []struct {
		name       string
		waits      http.HandlerFunc
		newContext func(*testing.T) context.Context
	}{
		{
			name:  "wait HTTP failure",
			waits: answers(http.StatusInternalServerError, errorBody("daemon unavailable")),
		},
		{
			name:  "wait response error",
			waits: answers(http.StatusOK, container.WaitResponse{Error: &container.WaitExitError{Message: "the container is gone"}}),
		},
		{
			name: "caller cancellation",
			waits: func(_ http.ResponseWriter, r *http.Request) {
				cancel()
				<-r.Context().Done()
			},
			newContext: func(t *testing.T) context.Context {
				return cancelled
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runner, daemon := newTestRunner(t)
			daemon.wait = tc.waits
			ctx := t.Context()
			if tc.newContext != nil {
				ctx = tc.newContext(t)
			}

			code, err := runner.Watch(ctx, contract.Handle(testContainerID))

			if err == nil {
				t.Fatalf("failed Watch returned exit code %d without error", code)
			}
			if got := contract.FailureOf(err); got != contract.RunError {
				t.Errorf("%s: error %v has stage %s, want %s",
					tc.name, err, got, contract.RunError)
			}
			if daemon.removalRequested() {
				t.Fatalf("interrupted Watch removed container: %v", daemon.allRequests())
			}
			if len(daemon.sent(waiting)) != 1 {
				t.Fatal("Watch did not reach the wait operation")
			}
			daemon.wait = answers(http.StatusOK, container.WaitResponse{StatusCode: testExitCode})
			if code, err := runner.Watch(t.Context(), contract.Handle(testContainerID)); err != nil || code != testExitCode {
				t.Fatalf("recovered Watch = (%d, %v), want (%d, nil)", code, err, testExitCode)
			}
			if daemon.removalRequested() {
				t.Fatal("completed recovery removed container before acknowledgement")
			}
		})
	}
}

func TestStart_CancellationLeavesCreatedContainerForRecovery(t *testing.T) {
	runner, daemon := newTestRunner(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	daemon.start = func(_ http.ResponseWriter, r *http.Request) {
		cancel()
		<-r.Context().Done()
	}
	if _, err := runner.Start(ctx, testJob()); !errors.Is(err, context.Canceled) {
		t.Fatalf("Start = %v, want cancellation", err)
	}
	if daemon.removalRequested() || len(daemon.sent(starting)) != 1 {
		t.Fatalf("cancelled startup requests = %v", daemon.allRequests())
	}
	daemon.start = answers(http.StatusNoContent, nil)
	if _, err := runner.Start(t.Context(), testJob()); err != nil {
		t.Fatalf("resume created container: %v", err)
	}
	if len(daemon.sent(starting)) != 2 || daemon.removalRequested() {
		t.Fatalf("recovery requests = %v", daemon.allRequests())
	}
}

// Cancel the wait request after receiving an exit status so an open response
// cannot retain a connection and reader goroutine for every completed job.
func TestWatch_CancelsWaitAfterExitStatus(t *testing.T) {
	runner, daemon := newTestRunner(t)
	// Send the status but leave the response open until the client cancels it.
	requestClosed := make(chan struct{})
	daemon.wait = func(w http.ResponseWriter, r *http.Request) {
		answers(http.StatusOK, container.WaitResponse{StatusCode: testExitCode})(w, r)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(requestClosed)
	}

	code, err := watchWithTimeout(t, runner, contract.Handle(testContainerID))

	if err != nil {
		t.Fatalf("Watch container %s: %v", testContainerID, err)
	}
	if code != testExitCode {
		t.Errorf("container %s exit code = %d, want %d", testContainerID, code, testExitCode)
	}
	select {
	case <-requestClosed:
	case <-time.After(requestTimeout):
		t.Errorf("container %s wait request remained open %s after exit status was read",
			testContainerID, requestTimeout)
	}
}

// Bound the cancellation assertion with scheduling headroom.
const requestTimeout = testTimeout

// Watch and Stop require ownership labels. Missing containers fail Watch but
// need no further Stop action, as another cleanup may already have removed them.
func TestDocker_OwnershipAndMissingContainer(t *testing.T) {
	cases := []struct {
		name     string
		inspects http.HandlerFunc
		followed string
		stopped  string
	}{
		{
			name:     "missing execution label",
			inspects: inspected(container.StateRunning, map[string]string{"team": "platform"}),
			followed: jobLabel,
			stopped:  jobLabel,
		},
		{
			name: "foreign project label",
			inspects: inspected(container.StateRunning,
				map[string]string{jobLabel: "build", projectLabel: "rouen"}),
			followed: projectLabel + "=rouen",
			stopped:  projectLabel + "=rouen",
		},
		{
			name:     "missing container",
			inspects: answers(http.StatusNotFound, errorBody("no such container")),
			followed: "container not found",
		},
		{
			name:     "inspection failure",
			inspects: answers(http.StatusInternalServerError, errorBody("daemon unavailable")),
			followed: "daemon unavailable",
			stopped:  "daemon unavailable",
		},
		{
			// Missing Config provides no evidence of ownership.
			name:     "missing inspection configuration",
			inspects: inspectResponse(container.InspectResponse{State: &container.State{Status: container.StateRunning}}),
			followed: jobLabel,
			stopped:  jobLabel,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runner, daemon := newTestRunner(t)
			daemon.inspect = tc.inspects

			_, err := runner.Watch(t.Context(), contract.Handle(testContainerID))

			if err == nil || !strings.Contains(err.Error(), tc.followed) {
				t.Fatalf("Watch error = %v, want substring %q", err, tc.followed)
			}
			if requests := daemon.sent(waiting); len(requests) != 0 {
				t.Error("wait requested without verified ownership")
			}
			// Failure to establish ownership must leave the container untouched.
			if daemon.removalRequested() {
				t.Errorf("removal requested without verified ownership: %v", daemon.allRequests())
			}

			err = runner.Stop(t.Context(), contract.Handle(testContainerID), time.Second)

			if tc.stopped == "" {
				// An already removed container needs no stop.
				if err != nil {
					t.Errorf("Stop missing container: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.stopped) {
				t.Errorf("Stop error = %v, want substring %q", err, tc.stopped)
			}
		})
	}
}

// Stop passes whole seconds with a one-second minimum, then removes the container.
func TestStop_GraceAndRemoval(t *testing.T) {
	cases := []struct {
		name  string
		grace time.Duration
		want  string
	}{
		{name: "whole seconds", grace: 30 * time.Second, want: "30"},
		{name: "subsecond minimum", grace: 900 * time.Millisecond, want: "1"},
		{name: "zero minimum", grace: 0, want: "1"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runner, daemon := newTestRunner(t)

			if err := runner.Stop(t.Context(), contract.Handle(testContainerID), tc.grace); err != nil {
				t.Fatalf("Stop container %s: %v", testContainerID, err)
			}

			requests := daemon.sent(stopping)
			if len(requests) != 1 {
				t.Fatalf("Stop %s requests = %v, want one stop request", testContainerID, daemon.allRequests())
			}
			if got := requests[0].query.Get("t"); got != tc.want {
				t.Errorf("container %s stop timeout = %s seconds, want %s", testContainerID, got, tc.want)
			}
			if !daemon.removalRequested() {
				t.Errorf("container %s removal not requested: %v", testContainerID, daemon.allRequests())
			}
		})
	}
}

// Unlike Watch after an exit status, explicit Stop reports removal failures.
func TestStop_RemovalFailure(t *testing.T) {
	runner, daemon := newTestRunner(t)
	daemon.remove = answers(http.StatusInternalServerError, errorBody("container removal failed"))

	err := runner.Stop(t.Context(), contract.Handle(testContainerID), time.Second)

	if err == nil || !strings.Contains(err.Error(), "container removal failed") {
		t.Errorf("Stop %s error = %v, want substring %q", testContainerID, err, "container removal failed")
	}
}

// Short timeout for tests that deliberately exhaust the start or cleanup budget.
const shortTimeout = 250 * time.Millisecond

// mute sends no response headers. Use it to stall endpoints whose clients read
// no body, such as start, stop and remove: silent would make those calls succeed.
// Endpoints that decode a body can also be stalled with silent.
func mute(_ http.ResponseWriter, r *http.Request) {
	<-r.Context().Done()
}

// silent flushes successful headers, then stalls the body until cancellation.
func silent(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Api-Version", "1.51")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	w.(http.Flusher).Flush()
	<-r.Context().Done()
}

// watchWithTimeout bounds a Watch call independently so a timeout regression reports a
// local test failure instead of waiting for the package timeout.
func watchWithTimeout(t *testing.T, runner *Docker, handle contract.Handle) (int32, error) {
	t.Helper()
	type answer struct {
		code int32
		err  error
	}
	done := make(chan answer, 1)
	go func() {
		code, err := runner.Watch(t.Context(), handle)
		done <- answer{code: code, err: err}
	}()
	select {
	case got := <-done:
		return got.code, got.err
	case <-time.After(watchTimeout):
		t.Fatalf("Watch container %s did not return within %s",
			handle, watchTimeout)
	}
	return 0, nil
}

// Watch test timeout with scheduling headroom.
const watchTimeout = testTimeout

// Recover a lost start response by inspecting the container. Return its handle
// when it is running so the server can follow and stop the job.
func TestStart_RecoversLostStartResponse(t *testing.T) {
	runner, daemon := newTestRunner(t)
	ctx, stop := context.WithTimeout(context.Background(), shortTimeout)
	t.Cleanup(stop)
	// The start response stalls, but later inspection confirms it ran.
	daemon.start = mute
	daemon.inspect = inspected(container.StateRunning, map[string]string{jobLabel: "build", projectLabel: testProjectID})

	handle, err := runner.Start(ctx, testJob())

	if err != nil {
		t.Fatalf("Start after lost start response: %v", err)
	}
	if string(handle) != testContainerID {
		t.Errorf("recovered handle = %q, want %q", handle, testContainerID)
	}
	if daemon.removalRequested() {
		t.Errorf("recovered running container %s was removed", testContainerID)
	}
}

// Start must clean up an unstarted container because no Watch will follow it.
func TestStart_UnstartedContainerRemoved(t *testing.T) {
	runner, daemon := newTestRunner(t)
	ctx, stop := context.WithTimeout(context.Background(), shortTimeout)
	t.Cleanup(stop)
	daemon.start = mute
	daemon.inspect = inspected(container.StateCreated, map[string]string{jobLabel: "build", projectLabel: testProjectID})

	handle, err := runner.Start(ctx, testJob())

	if err == nil {
		t.Fatalf("failed start returned handle %s without error", handle)
	}
	if got := contract.FailureOf(err); got != contract.StartError {
		t.Errorf("error %v has stage %s, want %s", err, got, contract.StartError)
	}
	if !daemon.removalRequested() {
		t.Errorf("unstarted container %s removal not requested: %v", testContainerID, daemon.allRequests())
	}
}

// Missing State leaves startup uncertain; preserve the container for recovery.
func TestStart_MissingContainerState(t *testing.T) {
	runner, daemon := newTestRunner(t)
	ctx, stop := context.WithTimeout(context.Background(), shortTimeout)
	t.Cleanup(stop)
	// The start response stalls and inspection omits State.
	daemon.start = mute
	daemon.inspect = inspectResponse(container.InspectResponse{
		Config: &container.Config{Image: jobImage, Labels: map[string]string{jobLabel: "build", projectLabel: testProjectID}},
	})

	handle, err := runner.Start(ctx, testJob())

	if err == nil {
		t.Fatalf("unknown startup state returned handle %s without error", handle)
	}
	if got := contract.FailureOf(err); got != contract.StartError {
		t.Errorf("error %v has stage %s, want %s", err, got, contract.StartError)
	}
	if daemon.removalRequested() {
		t.Errorf("container %s removed despite unknown startup: %v", testContainerID, daemon.allRequests())
	}
}

// Force removal also handles containers that remain running after Stop.
func TestStop_ForcesRemoval(t *testing.T) {
	runner, daemon := newTestRunner(t)

	if err := runner.Stop(t.Context(), contract.Handle(testContainerID), time.Second); err != nil {
		t.Fatalf("Stop container %s: %v", testContainerID, err)
	}

	requests := daemon.sent(removing)
	if len(requests) != 1 {
		t.Fatalf("Stop %s requests = %v, want one removal", testContainerID, daemon.allRequests())
	}
	if got := requests[0].query.Get("force"); got != "1" {
		t.Errorf("container %s removal force = %q, want %q",
			testContainerID, got, "1")
	}
}

func TestStop_ConcurrentRemovalConflictAccepted(t *testing.T) {
	runner, daemon := newTestRunner(t)
	daemon.remove = answers(http.StatusConflict, errorBody("removal of container is already in progress"))

	err := runner.Stop(t.Context(), contract.Handle(testContainerID), time.Second)

	if err != nil {
		t.Errorf("Stop during concurrent removal: %v", err)
	}
}

// Another Stop may remove the container after ownership inspection.
func TestStop_ContainerRemovedAfterInspection(t *testing.T) {
	runner, daemon := newTestRunner(t)
	// Inspection succeeds; subsequent stop and remove return not found.
	daemon.stop = answers(http.StatusNotFound, errorBody("no such container"))
	daemon.remove = answers(http.StatusNotFound, errorBody("no such container"))

	err := runner.Stop(t.Context(), contract.Handle(testContainerID), time.Second)

	if err != nil {
		t.Errorf("Stop after concurrent removal: %v", err)
	}
}

// Failed startup inspection must preserve a container whose result can be
// recovered by the next Start call.
func TestStart_UnknownStartupIsRetainedAndRecovered(t *testing.T) {
	runner, daemon := newTestRunner(t)
	runner.SetCleanupTimeout(shortTimeout)
	ctx, cancel := context.WithTimeout(t.Context(), shortTimeout)
	defer cancel()
	daemon.start = mute
	daemon.inspect = mute
	if _, err := runner.Start(ctx, testJob()); !errors.Is(err, contract.ErrRuntimeDown) {
		t.Fatalf("unknown startup: %v", err)
	}
	if daemon.removalRequested() {
		t.Fatal("unknown startup was removed")
	}
	daemon.create = answers(http.StatusConflict, errorBody("already exists"))
	daemon.inspect = inspected(container.StateExited, map[string]string{jobLabel: "build", projectLabel: testProjectID})
	daemon.wait = answers(http.StatusOK, container.WaitResponse{StatusCode: 17})
	handle, err := runner.Start(t.Context(), testJob())
	if err != nil || handle != testContainerID {
		t.Fatalf("recovered handle=%s error=%v", handle, err)
	}
	if len(daemon.sent(starting)) != 1 {
		t.Fatal("recovery restarted container")
	}
	code, err := runner.Watch(t.Context(), handle)
	if err != nil || code != 17 {
		t.Fatalf("recovered outcome=%d error=%v", code, err)
	}
}

// On a repeated create, inspect the conflicting name and continue from the
// owned container. This fake remains in Created, so both calls request start.
func TestStart_CreateConflictResumesOwnedContainer(t *testing.T) {
	runner, daemon := newTestRunner(t)
	first, err := runner.Start(t.Context(), testJob())
	if err != nil {
		t.Fatalf("first Start: %v", err)
	}

	second, err := runner.Start(t.Context(), testJob())

	if err != nil {
		t.Fatalf("repeated Start: %v", err)
	}
	if second != first {
		t.Errorf("repeated Start handle = %s, want original %s", second, first)
	}
	if requests := daemon.sent(removing); len(requests) != 0 {
		t.Errorf("removal requests after repeated Start = %d, want none", len(requests))
	}
	if requests := daemon.sent(starting); len(requests) != 2 {
		t.Errorf("start requests = %d, want 2 for container still in Created state", len(requests))
	}
}

// Docker can restart exited containers; recovery must return the old handle
// without executing the same attempt again.
func TestStart_CompletedContainerNotRestarted(t *testing.T) {
	runner, daemon := newTestRunner(t)
	if _, err := runner.Start(t.Context(), testJob()); err != nil {
		t.Fatalf("first Start: %v", err)
	}
	daemon.inspect = inspected(container.StateExited, map[string]string{jobLabel: "build", projectLabel: testProjectID})
	initialStartRequests := len(daemon.sent(starting))

	handle, err := runner.Start(t.Context(), testJob())

	if err != nil {
		t.Fatalf("recover completed container: %v", err)
	}
	if string(handle) != testContainerID {
		t.Errorf("recovered handle = %s, want %s", handle, testContainerID)
	}
	if additionalRequests := len(daemon.sent(starting)) - initialStartRequests; additionalRequests != 0 {
		t.Errorf("completed container received %d additional start requests, want none", additionalRequests)
	}
}

func TestStart_ExistingContainerRequiresKnownStateAndExecution(t *testing.T) {
	for _, test := range []struct {
		name     string
		response container.InspectResponse
		want     string
	}{
		{
			name:     "unknown startup state",
			response: container.InspectResponse{Config: &container.Config{Labels: map[string]string{jobLabel: "build", projectLabel: testProjectID}}},
			want:     "lacks state",
		},
		{
			name:     "another execution",
			response: container.InspectResponse{State: &container.State{Status: container.StateExited}, Config: &container.Config{Labels: map[string]string{jobLabel: "another-job", projectLabel: testProjectID}}},
			want:     "does not match requested execution",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			runner, daemon := newTestRunner(t)
			if _, err := runner.Start(t.Context(), testJob()); err != nil {
				t.Fatal(err)
			}
			daemon.inspect = inspectResponse(test.response)
			initialStarts := len(daemon.sent(starting))
			if _, err := runner.Start(t.Context(), testJob()); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("repeated Start = %v, want %q", err, test.want)
			} else if test.name == "unknown startup state" && !errors.Is(err, contract.ErrRuntimeDown) {
				t.Fatalf("unknown startup must remain recoverable: %v", err)
			}
			if len(daemon.sent(starting)) != initialStarts || daemon.removalRequested() {
				t.Fatal("uncertain or mismatched container was restarted or removed")
			}
		})
	}
}

// Preserve the create error when inspection finds no container to recover.
func TestStart_CreateConflictWithoutContainer(t *testing.T) {
	runner, daemon := newTestRunner(t)
	daemon.create = answers(http.StatusConflict, errorBody(`Conflict. The container name "/`+testContainerName+`" is already in use`))
	daemon.inspect = answers(http.StatusNotFound, errorBody("no such container"))

	handle, err := runner.Start(t.Context(), testJob())

	if err == nil {
		t.Fatalf("unrecoverable name conflict returned handle %v without error", handle)
	}
	if stage := contract.FailureOf(err); stage != contract.CreateError {
		t.Errorf("error %v has stage %s, want %s", err, stage, contract.CreateError)
	}
	if !strings.Contains(err.Error(), "already in use") {
		t.Errorf("error %v lacks original name-conflict diagnostic", err)
	}
	if requests := daemon.sent(starting); len(requests) != 0 {
		t.Errorf("unrecoverable name conflict sent %d start requests, want none", len(requests))
	}
}
