package kubernetes

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/watch"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"
)

// Shared pod fixtures. Watches resume from the resource version read from the pod.
const (
	jobImage            = "alpine:3.22"
	testNodeName        = "a-node"
	testResourceVersion = "1024"
)

// Bound asynchronous assertions with scheduling headroom under load.
const statusTimeout = 30 * time.Second

func TestReadPod_LifecycleStates(t *testing.T) {
	cases := []struct {
		name      string
		pod       *corev1.Pod
		want      podState
		code      int32
		wantError string
	}{
		{
			name: "unscheduled",
			pod:  aPod(),
			want: unstarted,
		},
		{
			name: "container pending",
			pod:  waiting(aPod(), jobContainer, "PodInitializing"),
			want: unstarted,
		},
		{
			name: "running",
			pod:  runs(aPod()),
			want: running,
		},
		{
			name: "terminated",
			pod:  endedOn(aPod(), 7),
			want: terminated,
			code: 7,
		},
		{
			name:      "evicted",
			pod:       failed(runs(aPod()), "Evicted", "The node was low on resource: ephemeral-storage."),
			want:      lost,
			wantError: "Evicted: The node was low on resource: ephemeral-storage.",
		},
		{
			name:      "node lost",
			pod:       failed(runs(aPod()), "NodeLost", "Node a-node which was running pod is unresponsive"),
			want:      lost,
			wantError: testNodeName,
		},
		{
			name:      "failed without reason",
			pod:       failed(runs(aPod()), "", ""),
			want:      lost,
			wantError: string(corev1.PodFailed),
		},
		{
			name:      "missing container status",
			pod:       waiting(aPod(), jobContainer, "CreateContainerError"),
			want:      unstarted,
			wantError: jobImage,
		},
		{
			name:      "deleted before startup",
			pod:       withDeletionTimestamp(aPod()),
			want:      lost,
			wantError: "pod deleted",
		},
		{
			name: "deletion pending while running",
			pod:  withDeletionTimestamp(runs(aPod())),
			want: running,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := readPod(tc.pod)

			if got.state != tc.want {
				t.Fatalf("%s: state = %s (%v), want %s", tc.name, stateNames[got.state], got.cause, stateNames[tc.want])
			}
			if got.code != tc.code {
				t.Errorf("%s: exit code = %d, want %d", tc.name, got.code, tc.code)
			}
			if tc.wantError == "" {
				return
			}
			if got.cause == nil {
				t.Fatalf("%s: missing error, want %q", tc.name, tc.wantError)
			}
			if !strings.Contains(got.cause.Error(), tc.wantError) {
				t.Errorf("%s: error %v does not contain %q", tc.name, got.cause, tc.wantError)
			}
		})
	}
}

// Waiting reasons remain pending while the kubelet retries. Image failures only
// affect timeout classification; all reasons remain available for diagnostics.
func TestReadPod_WaitingReasonsRemainUnstarted(t *testing.T) {
	cases := []struct {
		name         string
		pod          *corev1.Pod
		wantError    string
		imageFailure bool
	}{
		{name: "image pull error", pod: waiting(aPod(), jobContainer, "ErrImagePull"), wantError: "ErrImagePull", imageFailure: true},
		{name: "image pull backoff", pod: waiting(aPod(), jobContainer, "ImagePullBackOff"), wantError: "ImagePullBackOff", imageFailure: true},
		{name: "invalid image name", pod: waiting(aPod(), jobContainer, "InvalidImageName"), wantError: "InvalidImageName", imageFailure: true},
		{name: "registry unavailable", pod: waiting(aPod(), jobContainer, "RegistryUnavailable"), wantError: "RegistryUnavailable", imageFailure: true},
		{name: "image inspection error", pod: waiting(aPod(), jobContainer, "ImageInspectError"), wantError: "ImageInspectError", imageFailure: true},
		{name: "container creating", pod: waiting(aPod(), jobContainer, "ContainerCreating"), wantError: "ContainerCreating"},
		{name: "container configuration error", pod: waiting(aPod(), jobContainer, "CreateContainerConfigError"), wantError: "CreateContainerConfigError"},
		{name: "unknown reason", pod: waiting(aPod(), jobContainer, "SomethingTheKubeletSaid"), wantError: "SomethingTheKubeletSaid"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := readPod(tc.pod)

			if got.state != unstarted {
				t.Fatalf("%s: state = %s, want %s", tc.name, stateNames[got.state], stateNames[unstarted])
			}
			if got.imageFailure != tc.imageFailure {
				t.Errorf("%s: image failure = %v, want %v", tc.name, got.imageFailure, tc.imageFailure)
			}
			if got.cause == nil {
				t.Fatalf("%s: missing kubelet diagnostic", tc.name)
			}
			if !strings.Contains(got.cause.Error(), jobImage) {
				t.Errorf("%s: diagnostic %v omits image %s", tc.name, got.cause, jobImage)
			}
			if !strings.Contains(got.cause.Error(), tc.wantError) {
				t.Errorf("%s: diagnostic %v omits reason %q", tc.name, got.cause, tc.wantError)
			}
		})
	}
}

// A container exit status takes precedence over simultaneous pod failure or
// deletion. Loss reported before any exit status ends the watch as a failure.
func TestAwaitEnd_ExitStatusAndPodLoss(t *testing.T) {
	cases := []struct {
		name      string
		events    []watch.Event
		want      podState
		code      int32
		wantError string
	}{
		{
			name: "failed pod with exit status",
			events: []watch.Event{
				{Type: watch.Modified, Object: failed(endedOn(aPod(), 7), "Evicted", "The node was low on resource: ephemeral-storage.")},
			},
			want: terminated,
			code: 7,
		},
		{
			name: "deleted pod with exit status",
			events: []watch.Event{
				{Type: watch.Deleted, Object: endedOn(aPod(), 7)},
			},
			want: terminated,
			code: 7,
		},
		{
			name: "failed pod without exit status",
			events: []watch.Event{
				{Type: watch.Modified, Object: failed(runs(aPod()), "Evicted", "The node was low on resource: ephemeral-storage.")},
				{Type: watch.Modified, Object: endedOn(aPod(), 7)},
			},
			want:      lost,
			wantError: "Evicted",
		},
		{
			name: "deleted pod without exit status",
			events: []watch.Event{
				{Type: watch.Deleted, Object: runs(aPod())},
			},
			want:      lost,
			wantError: "pod deleted",
		},
		{
			name: "watch error",
			events: []watch.Event{
				{Type: watch.Error, Object: &metav1.Status{Message: "too old resource version: 1024 (2048)"}},
			},
			want:      lost,
			wantError: "too old resource version",
		},
		{
			name: "closed watch",
			events: []watch.Event{
				{Type: watch.Modified, Object: runs(aPod())},
			},
			want:      lost,
			wantError: "watch closed",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := awaitEnd(closedWatch(t, tc.events))

			if got.state != tc.want {
				t.Fatalf("%s: state = %s (%v), want %s", tc.name, stateNames[got.state], got.cause, stateNames[tc.want])
			}
			if got.code != tc.code {
				t.Errorf("%s: exit code = %d, want %d", tc.name, got.code, tc.code)
			}
			if tc.wantError != "" && !strings.Contains(got.cause.Error(), tc.wantError) {
				t.Errorf("%s: error %v does not contain %q", tc.name, got.cause, tc.wantError)
			}
		})
	}
}

// Startup timeout preserves both the last kubelet diagnostic and the context
// error, allowing operators to diagnose delay and callers to classify timeout.
func TestWaitUntilStarted_TimeoutPreservesReasonAndContextError(t *testing.T) {
	cases := []struct {
		name      string
		events    []watch.Event
		wantError string
	}{
		{
			name: "no waiting reason",
		},
		{
			name:      "image pull backoff",
			events:    []watch.Event{{Type: watch.Modified, Object: waiting(aPod(), jobContainer, "ImagePullBackOff")}},
			wantError: "ImagePullBackOff",
		},
		{
			name:      "container creating",
			events:    []watch.Event{{Type: watch.Modified, Object: waiting(aPod(), jobContainer, "ContainerCreating")}},
			wantError: "ContainerCreating",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), startupEventTimeout)
			defer cancel()

			_, err := waitUntilStarted(ctx, watched{events: tc.events, open: true}, aPod(), readPod(aPod()))

			if err == nil {
				t.Fatalf("%s: startup succeeded despite deadline", tc.name)
			}
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("%s: error %v does not wrap context deadline", tc.name, err)
			}
			if tc.wantError != "" && !strings.Contains(err.Error(), tc.wantError) {
				t.Errorf("%s: error %v omits last waiting reason %q", tc.name, err, tc.wantError)
			}
		})
	}
}

// Allow queued watch events to be consumed before the deliberate timeout.
const startupEventTimeout = 500 * time.Millisecond

// Deleted events may carry the only eviction or node-loss diagnostic. Prefer it
// over generic deletion text; a container's waiting reason is not a deletion cause.
func TestReadEvent_DeletionPreservesPodFailureReason(t *testing.T) {
	cases := []struct {
		name string
		pod  *corev1.Pod
		want string
	}{
		{
			name: "evicted and deleted",
			pod:  failed(runs(aPod()), "Evicted", "The node was low on resource: ephemeral-storage."),
			want: "pod failed on node a-node: Evicted: The node was low on resource: ephemeral-storage.",
		},
		{
			name: "node lost and pod deleted",
			pod:  failed(runs(aPod()), "NodeLost", "Node a-node which was running pod is unresponsive"),
			want: "pod failed on node a-node: NodeLost: Node a-node which was running pod is unresponsive",
		},
		{
			name: "running pod deleted without reason",
			pod:  runs(aPod()),
			want: "pod deleted before job completed",
		},
		{
			name: "pod deleted during image pull",
			pod:  waiting(aPod(), jobContainer, "ImagePullBackOff"),
			want: "pod deleted before job completed",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := readEvent(watch.Event{Type: watch.Deleted, Object: tc.pod})

			if got.state != lost {
				t.Fatalf("%s: state = %s (%v), want %s", tc.name, stateNames[got.state], got.cause, stateNames[lost])
			}
			if got.cause == nil {
				t.Fatalf("%s: missing error, want %q", tc.name, tc.want)
			}
			if message := got.cause.Error(); message != tc.want {
				t.Errorf("%s: diagnostic = %q, want %q", tc.name, message, tc.want)
			}
		})
	}
}

func TestOnePodWatch_FiltersByName(t *testing.T) {
	pods := watched{options: make(chan metav1.ListOptions, 1)}

	if _, err := (&onePod{pods: pods, name: "ordos-follow-0f1e2d"}).WatchWithContext(t.Context(), metav1.ListOptions{ResourceVersion: testResourceVersion}); err != nil {
		t.Fatalf("WatchWithContext: %v", err)
	}

	got, want := awaitWatchOptions(t, pods.options), "metadata.name=ordos-follow-0f1e2d"
	if got.FieldSelector != want {
		t.Errorf("watch field selector = %q, want %q", got.FieldSelector, want)
	}
}

// A watch needs the pod's resource version to resume without skipping events.
func TestAwaitPodEnd_RequiresResourceVersion(t *testing.T) {
	pod := aPod()
	pod.ResourceVersion = ""
	if _, err := awaitPodEnd(t.Context(), watched{}, pod); err == nil {
		t.Error("awaitPodEnd accepted an empty resource version")
	}
}

// Read terminal state from the initial pod without waiting for another event.
func TestAwaitPodEnd_InitialTerminalState(t *testing.T) {
	cases := []struct {
		name      string
		pod       *corev1.Pod
		want      podState
		code      int32
		wantError string
	}{
		{
			name: "already terminated",
			pod:  endedOn(aPod(), 7),
			want: terminated,
			code: 7,
		},
		{
			name:      "already failed",
			pod:       failed(runs(aPod()), "Evicted", "The node was low on resource: ephemeral-storage."),
			want:      lost,
			wantError: "Evicted",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Conflicting watch data detects ignoring the initial state.
			conflictingWatch := watched{events: []watch.Event{
				{Type: watch.Modified, Object: failed(runs(aPod()), "NodeLost", "Node a-node which was running pod is unresponsive")},
			}}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			got, err := awaitPodEnd(ctx, conflictingWatch, tc.pod)
			if err != nil {
				t.Fatalf("%s: awaitPodEnd: %v", tc.name, err)
			}
			if got.state != tc.want {
				t.Fatalf("%s: state = %s (%v), want %s", tc.name, stateNames[got.state], got.cause, stateNames[tc.want])
			}
			if got.code != tc.code {
				t.Errorf("%s: exit code = %d, want %d", tc.name, got.code, tc.code)
			}
			if tc.wantError != "" && !strings.Contains(got.cause.Error(), tc.wantError) {
				t.Errorf("%s: error %v does not contain %q", tc.name, got.cause, tc.wantError)
			}
		})
	}
}

// Include node, reason and message when available, falling back to pod phase.
func TestPodFailure_DiagnosticFields(t *testing.T) {
	cases := []struct {
		name    string
		reason  string
		message string
		node    string
		want    string
	}{
		{
			name:    "reason and message",
			reason:  "Evicted",
			message: "The node was low on resource: ephemeral-storage.",
			node:    testNodeName,
			want:    "pod failed on node a-node: Evicted: The node was low on resource: ephemeral-storage.",
		},
		{
			name:   "reason only",
			reason: "Evicted",
			node:   testNodeName,
			want:   "pod failed on node a-node: Evicted",
		},
		{
			name:    "message only",
			message: "Node a-node which was running pod is unresponsive",
			node:    testNodeName,
			want:    "pod failed on node a-node: Node a-node which was running pod is unresponsive",
		},
		{
			name: "phase only",
			node: testNodeName,
			want: "pod failed on node a-node: Failed",
		},
		{
			name:    "no node assigned",
			reason:  "Evicted",
			message: "The node was low on resource: ephemeral-storage.",
			want:    "pod failed: Evicted: The node was low on resource: ephemeral-storage.",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pod := failed(runs(aPod()), tc.reason, tc.message)
			pod.Spec.NodeName = tc.node

			if got := podFailure(pod).Error(); got != tc.want {
				t.Errorf("%s: pod failure = %q, want %q", tc.name, got, tc.want)
			}
		})
	}
}

// Preserve waiting reasons and messages with the container image. Running
// containers have no waiting diagnostic.
func TestWaitingReason_DiagnosticFields(t *testing.T) {
	cases := []struct {
		name      string
		container string
		reason    string
		message   string
		running   bool
		want      string
	}{
		{
			name:      "image pull reason and message",
			container: jobContainer,
			reason:    "ErrImagePull",
			message:   "what the kubelet said about it",
			want:      "container job (image alpine:3.22): ErrImagePull: what the kubelet said about it",
		},
		{
			name:      "image pull reason only",
			container: jobContainer,
			reason:    "ImagePullBackOff",
			want:      "container job (image alpine:3.22): ImagePullBackOff",
		},
		{
			name:      "container configuration error",
			container: jobContainer,
			reason:    "CreateContainerConfigError",
			message:   "what the kubelet said about it",
			want:      "container job (image alpine:3.22): CreateContainerConfigError: what the kubelet said about it",
		},
		{
			name:      "container creating",
			container: jobContainer,
			reason:    "PodInitializing",
			want:      "container job (image alpine:3.22): PodInitializing",
		},
		{
			name:      "running container",
			container: jobContainer,
			running:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status := corev1.ContainerStatus{Name: tc.container}
			if tc.running {
				status.State.Running = &corev1.ContainerStateRunning{}
			} else {
				status.State.Waiting = &corev1.ContainerStateWaiting{Reason: tc.reason, Message: tc.message}
			}

			err := waitingReason(aPod(), status)

			if tc.want == "" {
				if err != nil {
					t.Errorf("%s: container %s waiting reason = %v, want nil", tc.name, tc.container, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("%s: container %s has no waiting reason, want %q", tc.name, tc.container, tc.want)
			}
			if got := err.Error(); got != tc.want {
				t.Errorf("%s: container %s waiting reason = %q, want %q", tc.name, tc.container, got, tc.want)
			}
		})
	}
}

func TestImageOf_KnownAndMissingContainer(t *testing.T) {
	cases := []struct {
		name      string
		container string
		want      string
	}{
		{name: "known container", container: jobContainer, want: jobImage},
		{name: "missing container", container: "elsewhere", want: "unknown"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := imageOf(aPod(), tc.container); got != tc.want {
				t.Errorf("%s: container %s image = %q, want %q", tc.name, tc.container, got, tc.want)
			}
		})
	}
}

// awaitWatchOptions bounds receipt so a missing watch request fails locally.
func awaitWatchOptions(t *testing.T, from <-chan metav1.ListOptions) metav1.ListOptions {
	t.Helper()
	select {
	case got := <-from:
		return got
	case <-time.After(watchOptionsTimeout):
		t.Fatal("timed out waiting for watch options")
	}
	return metav1.ListOptions{}
}

// Allow scheduling headroom when waiting for watch setup.
const watchOptionsTimeout = 30 * time.Second

// watched supplies queued events and optionally records the watch options.
type watched struct {
	corev1client.PodInterface
	options chan metav1.ListOptions
	events  []watch.Event
	// Keep the stream open to exercise caller timeout; closing instead reports
	// an interrupted watch, a different failure.
	open bool
}

func (w watched) Watch(_ context.Context, options metav1.ListOptions) (watch.Interface, error) {
	select {
	case w.options <- options:
	default:
	}
	sending := watch.NewFakeWithChanSize(len(w.events), false)
	for _, event := range w.events {
		sending.Action(event.Type, event.Object)
	}
	if !w.open {
		sending.Stop()
	}
	return sending, nil
}

// Readable state names for assertion diagnostics.
var stateNames = map[podState]string{
	unstarted:  "unstarted",
	running:    "running",
	terminated: "completed",
	lost:       "lost",
}

// closedWatch returns a closed watch containing the supplied events.
func closedWatch(t *testing.T, events []watch.Event) watch.Interface {
	t.Helper()
	watcher := watch.NewFakeWithChanSize(len(events), false)
	for _, event := range events {
		watcher.Action(event.Type, event.Object)
	}
	// Closing ensures an inconclusive event sequence does not block the test.
	watcher.Stop()
	return watcher
}

// aPod returns a pending pod with a resource version and no container status.
func aPod() *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "ordos-follow-0f1e2d", Namespace: "default", ResourceVersion: testResourceVersion},
		Spec: corev1.PodSpec{
			NodeName:   testNodeName,
			Containers: []corev1.Container{{Name: jobContainer, Image: jobImage}},
		},
		Status: corev1.PodStatus{Phase: corev1.PodPending},
	}
}

// runs returns the pod with its job container running.
func runs(p *corev1.Pod) *corev1.Pod {
	p.Status.Phase = corev1.PodRunning
	p.Status.ContainerStatuses = []corev1.ContainerStatus{{
		Name:  jobContainer,
		Image: jobImage,
		State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
	}}
	return p
}

// endedOn records the job container's exit code in a completed pod.
func endedOn(p *corev1.Pod, code int32) *corev1.Pod {
	p.Status.Phase = corev1.PodSucceeded
	p.Status.ContainerStatuses = []corev1.ContainerStatus{{
		Name:  jobContainer,
		Image: jobImage,
		State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: code, Reason: "Completed"}},
	}}
	return p
}

// waiting sets a regular or init container's waiting reason.
func waiting(p *corev1.Pod, container, reason string) *corev1.Pod {
	status := corev1.ContainerStatus{
		Name:  container,
		Image: jobImage,
		State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: reason, Message: "what the kubelet said about it"}},
	}
	if container == jobContainer {
		p.Status.ContainerStatuses = []corev1.ContainerStatus{status}
		return p
	}
	p.Status.InitContainerStatuses = []corev1.ContainerStatus{status}
	return p
}

// failed sets the pod failure phase, reason and message.
func failed(p *corev1.Pod, reason, message string) *corev1.Pod {
	p.Status.Phase = corev1.PodFailed
	p.Status.Reason, p.Status.Message = reason, message
	return p
}

// withDeletionTimestamp preserves the container status.
func withDeletionTimestamp(p *corev1.Pod) *corev1.Pod {
	now := metav1.Now()
	p.DeletionTimestamp = &now
	return p
}
