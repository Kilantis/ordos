package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/watch"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"
	watchtools "k8s.io/client-go/tools/watch"
)

// deletionPollInterval controls checks for completion after a delete request.
const deletionPollInterval = 100 * time.Millisecond

// cleanupContext starts a fresh budget without inheriting cancellation. Cleanup
// must still run after a job deadline, but finalizers or an unavailable API must
// not delay reporting the outcome indefinitely. Stop uses its caller's context.
func cleanupContext(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), timeout)
}

// podState distinguishes a known exit status from a pod that can no longer
// report one. Waiting indefinitely for a lost pod would prevent run completion.
type podState int

const (
	unstarted podState = iota + 1
	running
	terminated
	lost
)

// podReading describes the job container, including its exit code when terminated or
// runtime diagnostic when waiting or lost.
type podReading struct {
	state podState
	code  int32
	cause error
	// imageFailure classifies a startup failure after waiting ends. It does not stop
	// the kubelet's image retries or determine the startup deadline.
	imageFailure bool
}

// readPod prioritizes a known container exit status over pod failure. Pod failure
// then takes precedence over Running, because eviction can leave stale running
// container status. Waiting states remain pending while the kubelet retries;
// their details are retained for a possible startup-timeout diagnostic.
func readPod(p *corev1.Pod) podReading {
	job, found := jobStatus(p)
	if found {
		if done := job.State.Terminated; done != nil {
			return podReading{state: terminated, code: done.ExitCode}
		}
	}
	if p.Status.Phase == corev1.PodFailed {
		return podReading{state: lost, cause: podFailure(p)}
	}
	if found && job.State.Running != nil {
		return podReading{state: running}
	}
	if p.DeletionTimestamp != nil {
		return podReading{state: lost, cause: errors.New("pod deleted before job started")}
	}
	if found {
		return podReading{state: unstarted, cause: waitingReason(p, job), imageFailure: hasImageFailure(job)}
	}
	return podReading{state: unstarted}
}

// readEvent preserves an exit status or pod failure delivered with deletion.
// Otherwise deletion means the outcome is lost; an earlier image-pull diagnostic
// does not explain why the pod was removed.
func readEvent(event watch.Event) podReading {
	if event.Type == watch.Error {
		return podReading{state: lost, cause: fmt.Errorf("pod watch: %w", apierrors.FromObject(event.Object))}
	}
	reading := podReading{state: unstarted}
	if p, ok := event.Object.(*corev1.Pod); ok {
		reading = readPod(p)
	}
	if event.Type == watch.Deleted && reading.state != terminated && reading.state != lost {
		return podReading{state: lost, cause: errors.New("pod deleted before job completed")}
	}
	return reading
}

// jobStatus returns the job container's status when the kubelet has reported it.
func jobStatus(p *corev1.Pod) (corev1.ContainerStatus, bool) {
	for _, status := range p.Status.ContainerStatuses {
		if status.Name == jobContainer {
			return status, true
		}
	}
	return corev1.ContainerStatus{}, false
}

// podFailure includes the runtime's reason, message, and node for diagnosis.
func podFailure(p *corev1.Pod) error {
	message := p.Status.Reason
	if p.Status.Message != "" {
		if message != "" {
			message += ": "
		}
		message += p.Status.Message
	}
	if message == "" {
		message = string(p.Status.Phase)
	}
	if p.Spec.NodeName == "" {
		return fmt.Errorf("pod failed: %s", message)
	}
	return fmt.Errorf("pod failed on node %s: %s", p.Spec.NodeName, message)
}

// waitingReason preserves kubelet details without deciding whether to stop.
// Ordinary states such as ContainerCreating also help diagnose a timeout.
func waitingReason(p *corev1.Pod, status corev1.ContainerStatus) error {
	waiting := status.State.Waiting
	if waiting == nil {
		return nil
	}
	message := waiting.Reason
	if waiting.Message != "" {
		message += ": " + waiting.Message
	}
	return fmt.Errorf("container %s (image %s): %s", status.Name, imageOf(p, status.Name), message)
}

// hasImageFailure identifies image acquisition states so a timed-out launch receives
// the same failure stage as Docker. Unknown reasons remain startup failures.
// This classification never shortens the kubelet's retry period.
func hasImageFailure(status corev1.ContainerStatus) bool {
	waiting := status.State.Waiting
	if waiting == nil {
		return false
	}
	switch waiting.Reason {
	case "ErrImagePull", "ImagePullBackOff", "InvalidImageName", "RegistryUnavailable", "ImageInspectError":
		return true
	}
	return false
}

func imageOf(p *corev1.Pod, name string) string {
	for _, container := range p.Spec.Containers {
		if container.Name == name {
			return container.Image
		}
	}
	return "unknown"
}

// onePod restricts a watch to one pod while preserving the requested resource
// version when the retry watcher resumes it.
type onePod struct {
	pods corev1client.PodInterface
	name string
}

func (o *onePod) WatchWithContext(ctx context.Context, options metav1.ListOptions) (watch.Interface, error) {
	options.FieldSelector = "metadata.name=" + o.name
	return o.pods.Watch(ctx, options)
}

// waitUntilStarted waits for running or terminated container status. On timeout,
// it preserves both the caller's error and the latest kubelet diagnostic.
// imageFailure reflects the latest state, not an image-pull failure already recovered.
//
// opening supplies the state at the pod's resource version: watches replay later
// changes, not the object at that version. Reusing the caller's reading avoids an
// extra API request and retains waiting details that may not be emitted again.
func waitUntilStarted(ctx context.Context, pods corev1client.PodInterface, pod *corev1.Pod, opening podReading) (imageFailure bool, err error) {
	if opening.state == lost {
		return false, fmt.Errorf("the pod %s: %w", pod.Name, opening.cause)
	}
	source := &onePod{pods: pods, name: pod.Name}
	// Resume after ordinary server-side watch timeouts without losing events.
	watcher, err := watchtools.NewRetryWatcherWithContext(ctx, pod.ResourceVersion, source)
	if err != nil {
		return false, fmt.Errorf("watching pod %s: %w", pod.Name, err)
	}
	defer watcher.Stop()

	lastReason := opening.cause
	imageFailure = opening.imageFailure
	for {
		select {
		case <-ctx.Done():
			return imageFailure, neverStartedError(pod.Name, lastReason, ctx.Err())
		case event, open := <-watcher.ResultChan():
			if !open {
				if ctx.Err() != nil {
					return imageFailure, neverStartedError(pod.Name, lastReason, ctx.Err())
				}
				// A retry watcher can stop independently of caller cancellation,
				// for example after an unrecoverable watch error.
				return false, fmt.Errorf("pod %s: watch closed before job started", pod.Name)
			}
			switch reading := readEvent(event); reading.state {
			case running, terminated:
				return false, nil
			case lost:
				return false, fmt.Errorf("the pod %s: %w", pod.Name, reading.cause)
			case unstarted:
				// Clear stale diagnostics too when the latest state has none.
				lastReason, imageFailure = reading.cause, reading.imageFailure
			}
		}
	}
}

// neverStartedError wraps both the last runtime diagnostic and the cause that
// ended waiting, so callers can still identify cancellation or a deadline.
func neverStartedError(name string, lastReason, cause error) error {
	if lastReason != nil {
		return fmt.Errorf("pod %s did not start: %w: %w", name, lastReason, cause)
	}
	return fmt.Errorf("pod %s did not start: %w", name, cause)
}

// awaitPodEnd waits for a terminal reading and releases the watch before returning.
func awaitPodEnd(ctx context.Context, pods corev1client.PodInterface, pod *corev1.Pod) (podReading, error) {
	// A watch cannot replay a terminal state already present at this version.
	if reading := readPod(pod); reading.state == terminated || reading.state == lost {
		return reading, nil
	}

	watcher, err := watchtools.NewRetryWatcherWithContext(ctx, pod.ResourceVersion, &onePod{pods: pods, name: pod.Name})
	if err != nil {
		return podReading{}, fmt.Errorf("starting pod watch: %w", err)
	}
	defer watcher.Stop()
	// Cancellation closes the watch. Reading it to completion preserves an exit
	// status already received instead of racing it against ctx.Done.
	return awaitEnd(watcher), nil
}

// awaitEnd returns an exit status or the reason it can no longer be observed.
func awaitEnd(watcher watch.Interface) podReading {
	for event := range watcher.ResultChan() {
		switch reading := readEvent(event); reading.state {
		case terminated, lost:
			return reading
		}
	}
	return podReading{state: lost, cause: errors.New("watch closed before job completed")}
}

func waitUntilGone(ctx context.Context, pods corev1client.PodInterface, within time.Duration, expected *corev1.Pod) error {
	tick := time.NewTicker(deletionPollInterval)
	defer tick.Stop()
	for {
		gone, err := withRetries(ctx, within, func(ctx context.Context) (bool, error) {
			pod, err := pods.Get(ctx, expected.Name, metav1.GetOptions{})
			if apierrors.IsNotFound(err) {
				return true, nil
			}
			if err != nil {
				return false, err
			}
			return pod.UID != expected.UID, nil
		})
		if gone {
			return nil
		}
		if err != nil {
			return fmt.Errorf("waiting for pod deletion: %w", err)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("waiting for pod deletion: %w", ctx.Err())
		case <-tick.C:
		}
	}
}
