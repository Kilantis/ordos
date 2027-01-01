package kubernetes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"

	"code.kilantis.com/ordos/internal/compute"
	"code.kilantis.com/ordos/internal/runner/internal/contract"
)

// A valid project identifier used in pod names and ownership labels.
const testProjectID = "brest"

// Shared fake cluster address and namespace.
const (
	testClusterURL = "https://cluster.example"
	testNamespace  = "jobs"
)

// Default job exit status.
const testExitCode = 7

// Default timeout with scheduling headroom; timeout tests override it.
const testTimeout = 30 * time.Second

// The first call consumes part of this budget, leaving too little for its retry
// delay. Use it when testing error content rather than retry behavior.
const noRetryBudget = firstRetryWait

// Buffer watch notifications so unexpected extra watches do not block the fake.
const watchNotificationCapacity = 8

// cluster pairs a runner with a controllable fake client and watch notifications.
type cluster struct {
	*Cluster
	client *fake.Clientset
	// The fake does not replay resource-version history. Wait for this signal
	// before changing a pod so its event cannot precede watch registration.
	watches chan struct{}
	// Confirm watches are stopped independently of pod completion.
	stops chan struct{}
}

// ended carries an asynchronous Watch result.
type ended struct {
	code int32
	err  error
}

// newTestCluster constructs a runner directly without making setup requests.
func newTestCluster(t *testing.T) *cluster {
	t.Helper()
	client := fake.NewClientset()

	// Resource versions are required on both creates and updates. Omitting them
	// on updates causes the retrying watcher to fail, masquerading as pod loss.
	var version atomic.Int64
	numbering := func(action k8stesting.Action) (bool, runtime.Object, error) {
		objectAction, ok := action.(interface{ GetObject() runtime.Object })
		if !ok {
			return false, nil, nil
		}
		if pod, is := objectAction.GetObject().(*corev1.Pod); is {
			pod.ResourceVersion = strconv.FormatInt(version.Add(1), 10)
		}
		return false, nil, nil
	}
	client.PrependReactor("create", "pods", numbering)
	client.PrependReactor("update", "pods", numbering)

	// Keep a deleted pod visible for one more Get to verify cleanup waits for
	// absence instead of treating an accepted Delete as completed removal.
	pods := corev1.SchemeGroupVersion.WithResource("pods")
	deletions := &pendingDeletions{remainingReads: map[string]int{}}
	client.PrependReactor("delete", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		deletions.accept(action.(k8stesting.DeleteAction).GetName())
		return true, nil, nil
	})
	client.PrependReactor("get", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		name := action.(k8stesting.GetAction).GetName()
		switch pod, err := client.Tracker().Get(pods, testNamespace, name); {
		case err != nil:
			return false, nil, nil
		case deletions.keepVisible(name):
			// Simulate a pod still terminating after Delete was accepted.
			return true, pod, nil
		case deletions.accepted(name):
			// Subsequent reads observe completed removal.
			_ = client.Tracker().Delete(pods, testNamespace, name)
		}
		return false, nil, nil
	})

	watches, stops := make(chan struct{}, watchNotificationCapacity), make(chan struct{}, watchNotificationCapacity)
	client.PrependWatchReactor("pods", func(action k8stesting.Action) (bool, watch.Interface, error) {
		// Notify only after registration so the next pod update is observable.
		watching, err := client.Tracker().Watch(corev1.SchemeGroupVersion.WithResource("pods"), action.GetNamespace())
		if err != nil {
			return true, nil, err
		}
		select {
		case watches <- struct{}{}:
		default:
		}
		return true, &notifyingWatch{Interface: watching, stopped: stops}, nil
	})

	result := &cluster{
		Cluster: &Cluster{
			log:    slog.New(slog.DiscardHandler),
			config: clusterConfig{client: contextClient{client}, namespace: testNamespace, project: testProjectID, address: testClusterURL},
		},
		client:  client,
		watches: watches,
		stops:   stops,
	}
	result.SetCleanupTimeout(testTimeout)
	return result
}

// notifyingWatch reports the first Stop call while forwarding every call.
type notifyingWatch struct {
	watch.Interface
	once    sync.Once
	stopped chan struct{}
}

func (f *notifyingWatch) Stop() {
	f.once.Do(func() {
		select {
		case f.stopped <- struct{}{}:
		default:
		}
	})
	f.Interface.Stop()
}

// pods accesses the test namespace through the fake client.
func (c *cluster) pods() corev1client.PodInterface {
	return c.client.CoreV1().Pods(testNamespace)
}

// withOwnership assigns the test namespace and both ownership labels.
func withOwnership(p *corev1.Pod) *corev1.Pod {
	p.Namespace = testNamespace
	p.Labels = map[string]string{jobLabel: "build", projectLabel: testProjectID}
	return p
}

// starts runs asynchronously so the test can advance pod state during startup.
func (c *cluster) starts(t *testing.T, ctx context.Context, job contract.Job) <-chan started {
	t.Helper()
	done := make(chan started, 1)
	go func() {
		handle, err := c.Start(ctx, job)
		done <- started{handle: handle, err: err}
	}()
	return done
}

// started carries an asynchronous Start result.
type started struct {
	handle contract.Handle
	err    error
}

// follows runs Watch asynchronously so the test can publish pod events.
func (c *cluster) follows(t *testing.T, of contract.Handle) <-chan ended {
	t.Helper()
	done := make(chan ended, 1)
	go func() {
		code, err := c.Watch(t.Context(), of)
		done <- ended{code: code, err: err}
	}()
	return done
}

// watchBegan synchronizes pod updates with fake watch registration.
func (c *cluster) watchBegan(t *testing.T) {
	t.Helper()
	select {
	case <-c.watches:
	case <-time.After(watchSetupTimeout):
		t.Fatal("timed out waiting for pod watch registration")
	}
}

// Bound watch setup assertions with scheduling headroom.
const watchSetupTimeout = 30 * time.Second

// watchEnded waits because the retrying watcher may stop its underlying watch
// asynchronously after the runner call returns.
func (c *cluster) watchEnded(t *testing.T) {
	t.Helper()
	select {
	case <-c.stops:
	case <-time.After(watchCleanupTimeout):
		t.Errorf("pod watch did not stop within %s after runner call returned", watchCleanupTimeout)
	}
}

// Bound asynchronous watch cleanup assertions.
const watchCleanupTimeout = 30 * time.Second

// awaitResult bounds an asynchronous call and names it in timeout diagnostics.
func awaitResult[T any](t *testing.T, results <-chan T, operation string) T {
	t.Helper()
	select {
	case got := <-results:
		return got
	case <-time.After(resultTimeout):
		t.Fatalf("timed out waiting for %s", operation)
	}
	var none T
	return none
}

// Default wait for asynchronous test results.
const resultTimeout = 30 * time.Second

// moves updates pod state and emits an event to registered watches.
func (c *cluster) moves(t *testing.T, p *corev1.Pod) {
	t.Helper()
	if _, err := c.pods().Update(t.Context(), withOwnership(p), metav1.UpdateOptions{}); err != nil {
		t.Fatalf("updating pod %s: %v", p.Name, err)
	}
}

// findPod returns a pod or reports its absence.
func (c *cluster) findPod(t *testing.T, name string) (*corev1.Pod, bool) {
	t.Helper()
	pod, err := c.pods().Get(t.Context(), name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, false
	}
	if err != nil {
		t.Fatalf("getting pod %s: %v", name, err)
	}
	return pod, true
}

// createPod creates an owned pod and returns its namespace/name handle.
func (c *cluster) createPod(t *testing.T, p *corev1.Pod) contract.Handle {
	t.Helper()
	pod, err := c.pods().Create(t.Context(), withOwnership(p), metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("creating pod %s: %v", p.Name, err)
	}
	return contract.Handle(testNamespace + "/" + pod.Name)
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

func TestStart_ReturnsNamespaceAndPodHandle(t *testing.T) {
	cluster := newTestCluster(t)
	starting := cluster.starts(t, t.Context(), testJob())
	cluster.watchBegan(t)
	pod := onePodOf(t, cluster)
	cluster.moves(t, runs(pod))

	got := awaitResult(t, starting, "starting the job build")

	if got.err != nil {
		t.Fatalf("Start: %v", got.err)
	}
	// Deterministic naming supports recovery across runner processes.
	if named := podName(testProjectID, testJob().ExecutionID); pod.Name != named {
		t.Fatalf("pod name = %q, want deterministic name %q", pod.Name, named)
	}
	want := contract.Handle(testNamespace + "/" + pod.Name)
	if got.handle != want {
		t.Fatalf("Start handle = %q, want namespace/name %q", got.handle, want)
	}
	// Verify the handle addresses a later Watch call.
	ending := cluster.follows(t, got.handle)
	cluster.watchBegan(t)
	cluster.moves(t, endedOn(runs(pod), testExitCode))

	if end := awaitResult(t, ending, "following the pod of the job build"); end.err != nil || end.code != testExitCode {
		t.Errorf("Watch(%s) = (%d, %v), want (%d, nil)", got.handle, end.code, end.err, testExitCode)
	}
}

// The job entrypoint fetches the worker without volumes or init containers.
func TestStart_NoVolumesOrInitContainers(t *testing.T) {
	cluster := newTestCluster(t)
	job := testJob()
	job.Environment["ORDOS_CA_PEM"] = "public CA\n"
	cluster.client.PrependReactor("*", "configmaps", func(action k8stesting.Action) (bool, runtime.Object, error) {
		t.Error("CA distribution contacted ConfigMaps")
		return true, nil, errors.New("ConfigMaps forbidden")
	})
	starting := cluster.starts(t, t.Context(), job)
	cluster.watchBegan(t)
	pod := onePodOf(t, cluster)
	cluster.moves(t, runs(pod))
	if got := awaitResult(t, starting, "starting the job build"); got.err != nil {
		t.Fatalf("Start: %v", got.err)
	}

	if len(pod.Spec.Containers) != 1 {
		t.Fatalf("pod has %d containers, want 1", len(pod.Spec.Containers))
	}
	only := pod.Spec.Containers[0]
	for _, resource := range []struct {
		name  string
		count int
	}{
		{name: "volumes", count: len(pod.Spec.Volumes)},
		{name: "volume mounts", count: len(only.VolumeMounts)},
		{name: "init containers", count: len(pod.Spec.InitContainers)},
	} {
		if resource.count != 0 {
			t.Errorf("pod has %d %s, want none", resource.count, resource.name)
		}
	}
}

// Check the submitted pod configuration, including the command that replaces the
// image entrypoint and bootstraps the worker.
func TestStart_PodMatchesJob(t *testing.T) {
	cluster := newTestCluster(t)
	// Nonzero values detect omitted resource fields.
	job := testJob()
	job.Limits = compute.Values{CPU: 1500, Memory: 536870912, Disk: 2147483648}
	job.Requests = compute.Values{Memory: 268435456}
	starting := cluster.starts(t, t.Context(), job)
	cluster.watchBegan(t)
	pod := onePodOf(t, cluster)
	cluster.moves(t, runs(pod))
	if got := awaitResult(t, starting, "starting the job build"); got.err != nil {
		t.Fatalf("Start: %v", got.err)
	}

	if len(pod.Spec.Containers) != 1 {
		t.Fatalf("pod has %d containers, want 1", len(pod.Spec.Containers))
	}
	only := pod.Spec.Containers[0]
	if !slices.Equal(only.Command, job.Entrypoint) {
		t.Errorf("container command = %q, want worker entrypoint %q",
			only.Command, job.Entrypoint)
	}
	if only.Image != job.Image {
		t.Errorf("container image = %q, want %q", only.Image, job.Image)
	}
	// The follower locates container status by this reserved name.
	if only.Name != jobContainer {
		t.Errorf("container name = %q, want %q for status lookup", only.Name, jobContainer)
	}
	wantEnv := []corev1.EnvVar{{Name: "ORDOS_JOB", Value: "build"}, {Name: "ORDOS_TOKEN", Value: "a-token"}}
	if !slices.Equal(only.Env, wantEnv) {
		t.Errorf("container environment = %v, want %v", only.Env, wantEnv)
	}
	bounds := map[corev1.ResourceName]string{}
	for name, quantity := range only.Resources.Limits {
		bounds[name] = quantity.String()
	}
	wantBounds := map[corev1.ResourceName]string{
		corev1.ResourceCPU:              "1500m",
		corev1.ResourceMemory:           "512Mi",
		corev1.ResourceEphemeralStorage: "2Gi",
	}
	if !maps.Equal(bounds, wantBounds) {
		t.Errorf("container resource limits = %v, want %v", bounds, wantBounds)
	}
	if got := only.Resources.Requests.Memory().String(); len(only.Resources.Requests) != 1 || got != "256Mi" {
		t.Errorf("container resource requests = %v, want memory 256Mi", only.Resources.Requests)
	}
}

// Rejected creates and terminal pod failures return the corresponding lifecycle
// classification and diagnostic without waiting for the startup deadline.
func TestStart_CreateAndTerminalPodFailures(t *testing.T) {
	cases := []struct {
		name      string
		refuse    func(*cluster)
		moves     func(*corev1.Pod) *corev1.Pod
		want      contract.Failure
		wantError string
	}{
		{
			name: "pod failed before startup",
			moves: func(p *corev1.Pod) *corev1.Pod {
				return failed(p, "Evicted", "The node was low on resource: ephemeral-storage.")
			},
			want:      contract.StartError,
			wantError: "Evicted",
		},
		{
			name: "pod creation failed",
			refuse: func(c *cluster) {
				c.client.PrependReactor("create", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
					return true, nil, errors.New("no quota left in the namespace")
				})
			},
			want:      contract.CreateError,
			wantError: "no quota left",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cluster := newTestCluster(t)
			if tc.refuse != nil {
				tc.refuse(cluster)
			}
			starting := cluster.starts(t, t.Context(), testJob())
			var pod *corev1.Pod
			if tc.moves != nil {
				cluster.watchBegan(t)
				pod = onePodOf(t, cluster)
				cluster.moves(t, tc.moves(pod))
			}

			got := awaitResult(t, starting, "starting the job build")

			if got.err == nil {
				t.Fatalf("%s: Start returned handle %s, want error", tc.name, got.handle)
			}
			if cause := contract.FailureOf(got.err); cause != tc.want {
				t.Errorf("%s: error %v has kind %s, want %s", tc.name, got.err, cause, tc.want)
			}
			if !strings.Contains(got.err.Error(), tc.wantError) {
				t.Errorf("%s: error %v does not contain %q", tc.name, got.err, tc.wantError)
			}
			// Start owns cleanup when no subsequent Watch will run.
			if pod != nil {
				if _, found := cluster.findPod(t, pod.Name); found {
					t.Errorf("%s: startup failure left pod %s", tc.name, pod.Name)
				}
			}
		})
	}
}

// runnerWithTransport exercises client-go response handling and the production transport
// wrapper using an in-process RoundTripper instead of a socket.
func runnerWithTransport(t *testing.T, answers roundTrip) *Cluster {
	t.Helper()
	client, err := clientFor(&rest.Config{Host: testClusterURL, Transport: answers})
	if err != nil {
		t.Fatalf("constructing client for %s: %v", testClusterURL, err)
	}
	result := &Cluster{
		log:    slog.New(slog.DiscardHandler),
		config: clusterConfig{client: client, namespace: testNamespace, project: testProjectID, address: testClusterURL},
	}
	result.SetCleanupTimeout(testTimeout)
	return result
}

// roundTrip adapts a function to http.RoundTripper.
type roundTrip func(*http.Request) (*http.Response, error)

func (r roundTrip) RoundTrip(request *http.Request) (*http.Response, error) { return r(request) }

// statusErrorResponse returns a Kubernetes Status error response.
func statusErrorResponse(code int32, reason metav1.StatusReason, message string) roundTrip {
	return func(request *http.Request) (*http.Response, error) {
		body, err := json.Marshal(&metav1.Status{
			TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
			Status:   metav1.StatusFailure,
			Code:     code,
			Reason:   reason,
			Message:  message,
		})
		if err != nil {
			return nil, err
		}
		return &http.Response{
			StatusCode: int(code),
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(bytes.NewReader(body)),
			Request:    request,
		}, nil
	}
}

func TestWatch_PreservesExitCodeUntilExplicitStop(t *testing.T) {
	cluster := newTestCluster(t)
	handle := cluster.createPod(t, runs(aPod()))
	ending := cluster.follows(t, handle)
	cluster.watchBegan(t)
	cluster.moves(t, endedOn(runs(aPod()), testExitCode))

	got := awaitResult(t, ending, "following the pod of the job build")

	if got.err != nil {
		t.Fatalf("Watch(%s): %v", handle, got.err)
	}
	if got.code != testExitCode {
		t.Errorf("Watch(%s) exit code = %d, want %d", handle, got.code, testExitCode)
	}
	if _, found := cluster.findPod(t, aPod().Name); !found {
		t.Fatal("Watch removed the pod before its outcome was acknowledged")
	}
	if code, err := cluster.Watch(t.Context(), handle); err != nil || code != got.code {
		t.Fatalf("recovered Watch = (%d, %v), want (%d, nil)", code, err, got.code)
	}
	if err := cluster.Stop(t.Context(), handle, 0); err != nil {
		t.Fatal(err)
	}
	if _, found := cluster.findPod(t, aPod().Name); found {
		t.Fatal("explicit Stop did not remove completed pod")
	}
}

// Stop the underlying watch after completion to release its stream and reader.
func TestWatch_StopsUnderlyingWatch(t *testing.T) {
	cluster := newTestCluster(t)
	handle := cluster.createPod(t, runs(aPod()))
	ending := cluster.follows(t, handle)
	cluster.watchBegan(t)
	cluster.moves(t, endedOn(runs(aPod()), testExitCode))

	got := awaitResult(t, ending, "following the pod of the job build")

	if got.err != nil {
		t.Fatalf("Watch(%s): %v", handle, got.err)
	}
	cluster.watchEnded(t)
}

func TestWatch_InterruptedObservationLeavesPodForReconciliation(t *testing.T) {
	cases := []struct {
		name  string
		moves func(*testing.T, *cluster, contract.Handle) <-chan ended
	}{
		{
			name: "pod failed before completion",
			moves: func(t *testing.T, c *cluster, handle contract.Handle) <-chan ended {
				ending := c.follows(t, handle)
				c.watchBegan(t)
				c.moves(t, failed(runs(aPod()), "Evicted", "The node was low on resource: ephemeral-storage."))
				return ending
			},
		},
		{
			name: "caller cancelled",
			moves: func(t *testing.T, c *cluster, handle contract.Handle) <-chan ended {
				stopping, stop := context.WithCancel(t.Context())
				t.Cleanup(stop)
				done := make(chan ended, 1)
				go func() {
					code, err := c.Watch(stopping, handle)
					done <- ended{code: code, err: err}
				}()
				c.watchBegan(t)
				stop()
				return done
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cluster := newTestCluster(t)
			handle := cluster.createPod(t, runs(aPod()))

			got := awaitResult(t, tc.moves(t, cluster, handle), tc.name)

			if got.err == nil {
				t.Fatalf("%s: Watch(%s) returned code %d, want error", tc.name, handle, got.code)
			}
			if cause := contract.FailureOf(got.err); cause != contract.RunError {
				t.Errorf("%s: error %v has kind %s, want %s after startup",
					tc.name, got.err, cause, contract.RunError)
			}
			if _, found := cluster.findPod(t, aPod().Name); !found {
				t.Errorf("%s: Watch removed pod %s without an observed exit", tc.name, handle)
			}
		})
	}
}

// Delete uses whole seconds with a one-second minimum. Stop waits for the pod
// object to disappear instead of returning on accepted deletion alone.
func TestStop_GraceAndRemoval(t *testing.T) {
	cases := []struct {
		name  string
		grace time.Duration
		want  int64
	}{
		{name: "whole seconds", grace: 30 * time.Second, want: 30},
		{name: "subsecond grace", grace: 900 * time.Millisecond, want: 1},
		{name: "zero grace", grace: 0, want: 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cluster := newTestCluster(t)
			handle := cluster.createPod(t, runs(aPod()))
			var gracePeriods []int64
			cluster.client.PrependReactor("delete", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
				grace := action.(k8stesting.DeleteAction).GetDeleteOptions().GracePeriodSeconds
				if grace != nil {
					gracePeriods = append(gracePeriods, *grace)
				}
				return false, nil, nil
			})

			if err := cluster.Stop(t.Context(), handle, tc.grace); err != nil {
				t.Fatalf("%s: Stop(%s): %v", tc.name, handle, err)
			}

			if len(gracePeriods) != 1 || gracePeriods[0] != tc.want {
				t.Errorf("%s: delete grace periods for %s = %v seconds, want [%d]", tc.name, handle, gracePeriods, tc.want)
			}
			if _, found := cluster.findPod(t, aPod().Name); found {
				t.Errorf("%s: Stop left pod %s", tc.name, handle)
			}
		})
	}
}

// Ownership is required for Watch and Stop. Missing pods fail Watch but need no
// further Stop action, as another cleanup may already have removed them.
func TestCluster_OwnershipAndMissingPod(t *testing.T) {
	cases := []struct {
		name     string
		puts     func(*testing.T, *cluster) contract.Handle
		followed string
		stopped  string
	}{
		{
			name: "unowned pod",
			puts: func(t *testing.T, c *cluster) contract.Handle {
				p := runs(aPod())
				p.Namespace = testNamespace
				if _, err := c.pods().Create(t.Context(), p, metav1.CreateOptions{}); err != nil {
					t.Fatalf("creating unowned pod: %v", err)
				}
				return contract.Handle(testNamespace + "/" + p.Name)
			},
			followed: jobLabel,
			stopped:  jobLabel,
		},
		{
			name: "missing pod",
			puts: func(*testing.T, *cluster) contract.Handle {
				return contract.Handle(testNamespace + "/ordos-build-0f1e2d")
			},
			followed: "pod not found",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cluster := newTestCluster(t)
			handle := tc.puts(t, cluster)

			_, err := cluster.Watch(t.Context(), handle)

			if err == nil || !strings.Contains(err.Error(), tc.followed) {
				t.Fatalf("%s: Watch error = %v, want containing %q", tc.name, err, tc.followed)
			}

			err = cluster.Stop(t.Context(), handle, time.Second)

			if tc.stopped == "" {
				// An absent pod needs no stop.
				if err != nil {
					t.Errorf("%s: Stop error = %v, want nil for missing pod", tc.name, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.stopped) {
				t.Errorf("%s: Stop error = %v, want containing %q", tc.name, err, tc.stopped)
			}
		})
	}
}

// onePodOf requires exactly one pod and returns a copy safe for test updates.
func onePodOf(t *testing.T, c *cluster) *corev1.Pod {
	t.Helper()
	pods, err := c.pods().List(t.Context(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("listing created pods: %v", err)
	}
	if len(pods.Items) != 1 {
		t.Fatalf("runner created %d pods, want 1", len(pods.Items))
	}
	return pods.Items[0].DeepCopy()
}

// Short startup timeout for tests that deliberately exhaust it.
const shortTimeout = 250 * time.Millisecond

// startupContext registers cancellation for a caller-controlled startup deadline.
func startupContext(t *testing.T, timeout time.Duration) context.Context {
	t.Helper()
	ctx, stop := context.WithTimeout(context.Background(), timeout)
	t.Cleanup(stop)
	return ctx
}

// Startup timeout reports the latest kubelet diagnostic and attempts cleanup.
func TestStart_TimeoutDiagnosticAndCleanup(t *testing.T) {
	cluster := newTestCluster(t)
	starting := cluster.starts(t, startupContext(t, shortTimeout), testJob())
	cluster.watchBegan(t)
	pod := onePodOf(t, cluster)
	cluster.moves(t, waiting(pod, jobContainer, "ImagePullBackOff"))

	began := time.Now()
	got := awaitResult(t, starting, "starting the job build")

	if got.err == nil {
		t.Fatalf("Start returned handle %s, want timeout error", got.handle)
	}
	if !strings.Contains(got.err.Error(), "ImagePullBackOff") {
		t.Errorf("startup error omits latest kubelet reason: %v", got.err)
	}
	// Error content alone would not detect an excessive wait.
	if took := time.Since(began); took > maxTestDuration {
		t.Errorf("startup timeout took %s, want within scheduling allowance %s", took, maxTestDuration)
	}
	// Start owns cleanup when no subsequent Watch will run.
	if _, found := cluster.findPod(t, pod.Name); found {
		t.Errorf("startup timeout left pod %s", pod.Name)
	}
}

// At timeout, known image failures become CreateError to match Docker's pull
// failures despite Kubernetes creating the pod first. Other waiting reasons
// remain StartError, and all retain the kubelet diagnostic.
func TestStart_TimeoutClassificationByWaitingReason(t *testing.T) {
	cases := []struct {
		name   string
		reason string
		want   contract.Failure
	}{
		{name: "image pull error", reason: "ErrImagePull", want: contract.CreateError},
		{name: "container creating", reason: "ContainerCreating", want: contract.StartError},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cluster := newTestCluster(t)
			starting := cluster.starts(t, startupContext(t, shortTimeout), testJob())
			cluster.watchBegan(t)
			pod := onePodOf(t, cluster)
			cluster.moves(t, waiting(pod, jobContainer, tc.reason))

			got := awaitResult(t, starting, "starting the job build")

			if got.err == nil {
				t.Fatalf("Start returned handle %s, want timeout error", got.handle)
			}
			if cause := contract.FailureOf(got.err); cause != tc.want {
				t.Errorf("reason %s classified as %s, want %s", tc.reason, cause, tc.want)
			}
			if !errors.Is(got.err, context.DeadlineExceeded) {
				t.Errorf("startup error = %v, want deadline exceeded", got.err)
			}
			if !strings.Contains(got.err.Error(), tc.reason) {
				t.Errorf("error %v omits kubelet reason %s", got.err, tc.reason)
			}
		})
	}
}

// Distinguish the short configured timeout from the default with timing headroom.
const maxTestDuration = 5 * time.Second

// A final Get can recover startup whose watch event was not observed in time.
func TestStart_RecoversUnobservedStartup(t *testing.T) {
	cluster := newTestCluster(t)
	// Install the reactor before concurrent calls begin. The atomic switch
	// makes Get report running without publishing a watch event.
	var podRunning atomic.Bool
	cluster.client.PrependReactor("get", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if !podRunning.Load() {
			return false, nil, nil
		}
		pod := aPod()
		pod.Name = action.(k8stesting.GetAction).GetName()
		return true, runs(pod), nil
	})
	starting := cluster.starts(t, startupContext(t, shortTimeout), testJob())
	cluster.watchBegan(t)
	pod := onePodOf(t, cluster)
	podRunning.Store(true)

	got := awaitResult(t, starting, "starting the job build")

	if got.err != nil {
		t.Fatalf("Start after final lookup found running pod: %v", got.err)
	}
	if got.handle != contract.Handle(testNamespace+"/"+pod.Name) {
		t.Errorf("Start returned unexpected running pod handle %q", got.handle)
	}
	// The Get reactor always returns a running pod, even after a delete.
	for _, action := range cluster.client.Actions() {
		if action.Matches("delete", "pods") {
			t.Errorf("Start requested deletion of running pod %s", pod.Name)
		}
	}
}

// contextClient rejects already-cancelled contexts, which the fake clientset ignores.
// This lets cleanup tests detect reused expired budgets. It wraps runner calls
// only; test setup uses the fake directly. In-flight reactors remain synchronous.
type contextClient struct{ kubernetes.Interface }

func (m contextClient) CoreV1() corev1client.CoreV1Interface {
	return contextCore{m.Interface.CoreV1()}
}

type contextCore struct{ corev1client.CoreV1Interface }

func (m contextCore) Pods(namespace string) corev1client.PodInterface {
	return contextPods{m.CoreV1Interface.Pods(namespace)}
}

type contextPods struct{ corev1client.PodInterface }

func (m contextPods) Get(ctx context.Context, name string, options metav1.GetOptions) (*corev1.Pod, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return m.PodInterface.Get(ctx, name, options)
}

func (m contextPods) Create(ctx context.Context, p *corev1.Pod, options metav1.CreateOptions) (*corev1.Pod, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return m.PodInterface.Create(ctx, p, options)
}

func (m contextPods) Delete(ctx context.Context, name string, options metav1.DeleteOptions) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return m.PodInterface.Delete(ctx, name, options)
}

func (m contextPods) Watch(ctx context.Context, options metav1.ListOptions) (watch.Interface, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return m.PodInterface.Watch(ctx, options)
}

func (m contextPods) List(ctx context.Context, options metav1.ListOptions) (*corev1.PodList, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return m.PodInterface.List(ctx, options)
}

// A terminal container status proves startup even without an observed running event.
func TestStart_CompletedJobCountsAsStarted(t *testing.T) {
	cluster := newTestCluster(t)
	var finalLookup atomic.Bool
	cluster.client.PrependReactor("get", "pods", func(k8stesting.Action) (bool, runtime.Object, error) { finalLookup.Store(true); return false, nil, nil })
	starting := cluster.starts(t, startupContext(t, maxTestDuration), testJob())
	cluster.watchBegan(t)
	pod := onePodOf(t, cluster)
	// Publish completion directly without a running event.
	cluster.moves(t, endedOn(pod, testExitCode))

	got := awaitResult(t, starting, "starting the job build")

	if got.err != nil {
		t.Fatalf("Start with terminal event before running event: %v", got.err)
	}
	if got.handle != contract.Handle(testNamespace+"/"+pod.Name) {
		t.Errorf("Start returned unexpected completed pod handle %q", got.handle)
	}
	if finalLookup.Load() {
		t.Fatal("completion required a final inspection instead of the watch event")
	}
}

// pendingDeletions keeps a deleted pod visible for one extra Get before removing it.
type pendingDeletions struct {
	mutex          sync.Mutex
	remainingReads map[string]int
}

// accept records a deletion with one remaining successful Get.
func (l *pendingDeletions) accept(name string) {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	l.remainingReads[name] = 1
}

// keepVisible consumes one remaining successful Get, if any.
func (l *pendingDeletions) keepVisible(name string) bool {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	if l.remainingReads[name] <= 0 {
		return false
	}
	l.remainingReads[name]--
	return true
}

// accepted reports whether Delete was accepted for this pod.
func (l *pendingDeletions) accepted(name string) bool {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	_, deleted := l.remainingReads[name]
	return deleted
}

// Preserve a completed pod returned by Get even when that request is cancelled.
func TestWatch_ObservedExitCodeWinsOverCancellation(t *testing.T) {
	cluster := newTestCluster(t)
	handle := cluster.createPod(t, endedOn(runs(aPod()), testExitCode))
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	cluster.client.PrependReactor("get", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
		stop()
		return false, nil, nil
	})
	code, err := cluster.Watch(ctx, handle)
	if err != nil || code != testExitCode {
		t.Errorf("Watch = (%d, %v), want observed exit code %d", code, err, testExitCode)
	}
}

// Use the latest waiting reason for message and classification. Once image pull
// succeeds, a later container-creation delay must not remain an image failure.
func TestStart_TimeoutUsesLatestWaitingReason(t *testing.T) {
	cluster := newTestCluster(t)
	starting := cluster.starts(t, startupContext(t, shortTimeout), testJob())
	cluster.watchBegan(t)
	pod := onePodOf(t, cluster)
	cluster.moves(t, waiting(pod, jobContainer, "ErrImagePull"))
	cluster.moves(t, waiting(pod, jobContainer, "ContainerCreating"))

	got := awaitResult(t, starting, "starting the job build")

	if got.err == nil {
		t.Fatalf("Start returned handle %s, want timeout error", got.handle)
	}
	if !strings.Contains(got.err.Error(), "ContainerCreating") {
		t.Errorf("startup error omits latest kubelet reason: %v", got.err)
	}
	if strings.Contains(got.err.Error(), "ErrImagePull") {
		t.Errorf("startup error retains superseded kubelet reason: %v", got.err)
	}
	// Classification must advance with the diagnostic.
	if cause := contract.FailureOf(got.err); cause != contract.StartError {
		t.Errorf("error %v classified as %s, want %s after image pull completed", got.err, cause, contract.StartError)
	}
}

// A failed final inspection preserves the pod until startup can be recovered.
func TestStart_UnknownStartupIsRetainedAndRecovered(t *testing.T) {
	cluster := newTestCluster(t)
	cluster.SetCleanupTimeout(shortTimeout)
	var unavailable atomic.Bool
	unavailable.Store(true)
	cluster.client.PrependReactor("get", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
		if unavailable.Load() {
			return true, nil, errors.New("runtime unavailable")
		}
		return false, nil, nil
	})
	starting := cluster.starts(t, startupContext(t, shortTimeout), testJob())
	cluster.watchBegan(t)
	pod := onePodOf(t, cluster)
	got := awaitResult(t, starting, "starting job")
	if !errors.Is(got.err, contract.ErrRuntimeDown) {
		t.Fatalf("unknown startup: %v", got.err)
	}
	unavailable.Store(false)
	if _, found := cluster.findPod(t, pod.Name); !found {
		t.Fatal("unknown startup was deleted")
	}
	pod = runs(pod)
	if _, err := cluster.client.CoreV1().Pods(testNamespace).Update(t.Context(), pod, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	handle, err := cluster.Start(t.Context(), testJob())
	if err != nil || handle != contract.Handle(testNamespace+"/"+pod.Name) {
		t.Fatalf("recovered handle=%s error=%v", handle, err)
	}
}

// Preserve caller cancellation instead of reporting an interrupted cluster stream.
func TestWatch_CancellationPreservesContextError(t *testing.T) {
	cluster := newTestCluster(t)
	handle := cluster.createPod(t, runs(aPod()))
	ctx, stop := context.WithCancel(t.Context())
	ending := make(chan ended, 1)
	go func() {
		code, err := cluster.Watch(ctx, handle)
		ending <- ended{code: code, err: err}
	}()
	cluster.watchBegan(t)
	stop()

	got := awaitResult(t, ending, "following the pod of the job build")

	if got.err == nil {
		t.Fatalf("cancelled Watch returned code %d, want error", got.code)
	}
	if !errors.Is(got.err, context.Canceled) {
		t.Errorf("Watch error does not wrap caller cancellation: %v", got.err)
	}
	if _, found := cluster.findPod(t, aPod().Name); !found {
		t.Fatal("watch cancellation removed running pod")
	}
	recovered := cluster.follows(t, handle)
	cluster.watchBegan(t)
	cluster.moves(t, endedOn(runs(aPod()), testExitCode))
	if result := awaitResult(t, recovered, "recovered watch"); result.err != nil || result.code != testExitCode {
		t.Fatalf("recovered Watch = (%d, %v), want (%d, nil)", result.code, result.err, testExitCode)
	}
	if _, found := cluster.findPod(t, aPod().Name); !found {
		t.Fatal("completed recovery removed pod before acknowledgement")
	}
}

func TestStart_CancellationLeavesCreatedPodForRecovery(t *testing.T) {
	cluster := newTestCluster(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	starting := cluster.starts(t, ctx, testJob())
	cluster.watchBegan(t)
	pod := onePodOf(t, cluster)
	cancel()
	if result := awaitResult(t, starting, "cancelled startup"); !errors.Is(result.err, context.Canceled) {
		t.Fatalf("Start = %v, want cancellation", result.err)
	}
	if _, found := cluster.findPod(t, pod.Name); !found {
		t.Fatal("startup cancellation removed pending pod")
	}
	recovered := cluster.starts(t, t.Context(), testJob())
	cluster.watchBegan(t)
	cluster.moves(t, runs(pod))
	result := awaitResult(t, recovered, "resumed startup")
	if result.err != nil || result.handle != contract.Handle(testNamespace+"/"+pod.Name) {
		t.Fatalf("resumed Start = (%s, %v), want original pod", result.handle, result.err)
	}
}

// Timeout diagnostics identify the pod whose deletion has not completed.
func TestStop_TimeoutNamesPod(t *testing.T) {
	cluster := newTestCluster(t)
	handle := cluster.createPod(t, runs(aPod()))
	// Simulate a finalizer retaining the pod after accepted deletion.
	cluster.client.PrependReactor("delete", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, nil
	})
	stopping, stop := context.WithTimeout(context.Background(), shortTimeout)
	t.Cleanup(stop)

	err := cluster.Stop(stopping, handle, time.Second)

	if err == nil {
		t.Fatalf("Stop succeeded despite deletion timeout")
	}
	if !strings.Contains(err.Error(), string(handle)) {
		t.Errorf("Stop error %v does not identify pod %s", err, handle)
	}
}

// Another Stop may delete the pod after ownership inspection.
func TestStop_PodRemovedAfterInspection(t *testing.T) {
	cluster := newTestCluster(t)
	handle := cluster.createPod(t, runs(aPod()))
	pods := corev1.SchemeGroupVersion.WithResource("pods")
	cluster.client.PrependReactor("delete", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		// Simulate concurrent removal after the ownership read.
		name := action.(k8stesting.DeleteAction).GetName()
		_ = cluster.client.Tracker().Delete(pods, testNamespace, name)
		return true, nil, apierrors.NewNotFound(corev1.Resource("pods"), name)
	})

	if err := cluster.Stop(t.Context(), handle, time.Second); err != nil {
		t.Errorf("Stop after concurrent deletion: %v", err)
	}
}

func TestDeletePod_AlreadyAbsent(t *testing.T) {
	cluster := newTestCluster(t)
	cluster.client.PrependReactor("delete", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewNotFound(corev1.Resource("pods"), action.(k8stesting.DeleteAction).GetName())
	})

	if err := deletePod(t.Context(), cluster.pods(), testTimeout, podFor(testJob(), testNamespace, testProjectID, "")); err != nil {
		t.Errorf("deletePod for missing pod: %v", err)
	}
}

// Existing running state must return immediately, without waiting for another
// event or the final timeout Get. The HTTP fake supplies an idle watch explicitly
// so replay behavior cannot hide a failure to inspect the initial state.
func TestStart_ExistingRunningPodReturnsImmediately(t *testing.T) {
	runner := runnerWithTransport(t, existingPodTransport(t, runs(aPod()), func(request *http.Request) *http.Response {
		t.Error("existing running pod opened a startup watch")
		return &http.Response{StatusCode: http.StatusBadRequest, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("unexpected watch")), Request: request}
	}))
	ctx, cancel := context.WithTimeout(t.Context(), maxTestDuration)
	defer cancel()

	handle, err := runner.Start(ctx, testJob())

	if err != nil {
		t.Fatalf("Start with existing running pod: %v", err)
	}
	if want := contract.Handle(testNamespace + "/" + podName(testProjectID, testJob().ExecutionID)); handle != want {
		t.Errorf("Start handle = %q, want existing pod %q", handle, want)
	}
}

func TestStart_ExistingPodRequiresMatchingExecution(t *testing.T) {
	for _, actual := range []string{"", "another-job"} {
		pod := runs(aPod())
		pod.Annotations = map[string]string{jobLabel: actual}
		transport := existingPodTransport(t, pod, idleWatchResponse)
		var changed atomic.Bool
		runner := runnerWithTransport(t, func(request *http.Request) (*http.Response, error) {
			if request.Method == http.MethodDelete || request.URL.Query().Get("watch") == "true" {
				changed.Store(true)
			}
			return transport(request)
		})
		if _, err := runner.Start(t.Context(), testJob()); err == nil || !strings.Contains(err.Error(), "does not match requested execution") {
			t.Fatalf("existing execution %q: Start = %v, want mismatch", actual, err)
		}
		if changed.Load() {
			t.Fatal("mismatched pod was watched or deleted")
		}
	}
}

// After AlreadyExists, retain the initial Get's waiting reason even if the watch
// emits no events before timeout. Use HTTP responses to ensure no event replay.
func TestStart_ExistingPodPreservesInitialWaitingReason(t *testing.T) {
	runner := runnerWithTransport(t, existingPodTransport(t, waiting(aPod(), jobContainer, "ImagePullBackOff"), idleWatchResponse))
	ctx, cancel := context.WithTimeout(t.Context(), shortTimeout)
	defer cancel()

	handle, err := runner.Start(ctx, testJob())

	if err == nil {
		t.Fatalf("Start returned handle %s, want timeout error", handle)
	}
	if !strings.Contains(err.Error(), "ImagePullBackOff") {
		t.Errorf("startup error omits initial image pull reason: %v", err)
	}
	if cause := contract.FailureOf(err); cause != contract.CreateError {
		t.Errorf("image pull failure classified as %s, want %s", cause, contract.CreateError)
	}
}

// existingPodTransport simulates an owned pod: create conflicts, Get returns its
// state, watches use watchResponse, and Get returns not found after deletion.
func existingPodTransport(t *testing.T, initialPod *corev1.Pod, watchResponse func(*http.Request) *http.Response) roundTrip {
	t.Helper()
	pod := withOwnership(initialPod)
	if pod.Annotations == nil {
		pod.Annotations = map[string]string{jobLabel: testJob().ExecutionID}
	}
	pod.Name = podName(testProjectID, testJob().ExecutionID)
	pod.ResourceVersion = testResourceVersion
	body, err := json.Marshal(pod)
	if err != nil {
		t.Fatalf("encoding existing pod response: %v", err)
	}
	refused := statusErrorResponse(http.StatusConflict, metav1.StatusReasonAlreadyExists,
		`pods "`+pod.Name+`" already exists`)
	gone := statusErrorResponse(http.StatusNotFound, metav1.StatusReasonNotFound,
		`pods "`+pod.Name+`" not found`)
	var deleted atomic.Bool
	return func(request *http.Request) (*http.Response, error) {
		switch {
		case request.Method == http.MethodPost:
			return refused(request)
		case request.Method == http.MethodDelete:
			deleted.Store(true)
		case request.URL.Query().Get("watch") == "true":
			return watchResponse(request), nil
		case deleted.Load():
			return gone(request)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(bytes.NewReader(body)),
			Request:    request,
		}, nil
	}
}

// idleWatchResponse opens a watch without events until its context ends.
func idleWatchResponse(request *http.Request) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       idleWatchBody{done: request.Context().Done()},
		Request:    request,
	}
}

// idleWatchBody is an idle response body closed by context cancellation.
type idleWatchBody struct{ done <-chan struct{} }

func (w idleWatchBody) Read([]byte) (int, error) { <-w.done; return 0, io.EOF }

func (w idleWatchBody) Close() error { return nil }
