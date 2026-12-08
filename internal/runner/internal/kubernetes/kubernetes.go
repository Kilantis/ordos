// Package kubernetes manages one pod per job. The entrypoint downloads the worker;
// the runner watches its outcome and attempts pod cleanup. Stable names, labels,
// and annotations allow recovery without persisted process-local handles.
//
// Ownership filters include both execution and project labels. Namespace isolation
// alone is insufficient when two ordos projects share a namespace.
//
// The service account needs these pod permissions in the configured namespace:
//
//	create   launch jobs
//	get      verify ownership and observe deletion
//	watch    observe startup and completion
//	delete   stop jobs and clean up
//	list     reconcile containers and check health
//
// Health checks exercise list permission because missing it can leave ordinary
// launches working while restart recovery fails. RBAC grants list access to all
// pods in the namespace, even though this runner filters by ownership labels;
// a dedicated namespace narrows the credentials' authority.
package kubernetes

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"

	"code.kilantis.com/ordos/internal/runner/internal/contract"
)

// Cluster manages one project's pods. Client configuration is immutable;
// the cleanup timeout can change between operations.
type Cluster struct {
	log            *slog.Logger
	config         clusterConfig
	cleanupTimeout atomic.Int64
}

type clusterConfig struct {
	client    kubernetes.Interface
	namespace string
	project   string
	address   string
	overlays  overlays
}

// New validates configuration and constructs a client without contacting the
// cluster. Runtime availability is checked separately.
func New(section []byte, project string, cleanupTimeout time.Duration, log *slog.Logger) (*Cluster, error) {
	// The project ID is used verbatim in pod and image-pull secret names.
	if faults := validation.IsDNS1123Label(project); len(faults) != 0 {
		return nil, fmt.Errorf("field project-id: Kubernetes resource names require a DNS label: %s", strings.Join(faults, "; "))
	}
	client, settings, address, err := dial(section)
	if err != nil {
		return nil, err
	}
	overlays, err := compileOverlays(settings.Pod, settings.Tags)
	if err != nil {
		return nil, fmt.Errorf("parsing Kubernetes configuration: %w", err)
	}
	cluster := &Cluster{
		log:    log,
		config: clusterConfig{client: client, namespace: settings.Namespace, project: project, address: address, overlays: overlays},
	}
	cluster.SetCleanupTimeout(cleanupTimeout)
	return cluster, nil
}

func (c *Cluster) SetCleanupTimeout(timeout time.Duration) { c.cleanupTimeout.Store(int64(timeout)) }

// CheckHealth probes API availability and pod-list permission with a one-item
// limit. It does not prove that the namespace exists: listing an absent namespace
// can return an empty result. Checking namespace existence would require broader
// permissions; Start reports that configuration error when creating a pod.
func (c *Cluster) CheckHealth(ctx context.Context) error {
	config := c.config
	_, err := config.client.CoreV1().Pods(config.namespace).List(ctx, metav1.ListOptions{LabelSelector: selector(config.project), Limit: 1})
	if err != nil {
		return contract.Cut(
			fmt.Errorf("cluster %s: listing pods in namespace %s: %w", config.address, config.namespace, err))
	}
	return nil
}

// ListContainers lists owned pods, including terminal pods whose outcomes may need
// recovery. Execution identifiers come from annotations, not sanitized labels.
// Missing annotations are returned as empty execution IDs for the caller to handle.
func (c *Cluster) ListContainers(ctx context.Context) ([]contract.Container, error) {
	config := c.config
	result, err := withRetries(ctx, runtimeRetryBudget, func(ctx context.Context) (*corev1.PodList, error) {
		return config.client.CoreV1().Pods(config.namespace).List(ctx, metav1.ListOptions{LabelSelector: selector(config.project)})
	})
	if err != nil {
		return nil, contract.Cut(
			fmt.Errorf("cluster %s: listing owned pods in namespace %s: %w", config.address, config.namespace, err))
	}
	containers := make([]contract.Container, 0, len(result.Items))
	for _, pod := range result.Items {
		diagnostic := ""
		if reading := readPod(&pod); reading.cause != nil {
			diagnostic = contract.Diagnostic(reading.cause)
		}
		containers = append(containers, contract.Container{
			ExecutionID: pod.Annotations[jobLabel],
			Handle:      contract.Handle(config.namespace + "/" + pod.Name),
			Diagnostic:  diagnostic,
		})
	}
	return containers, nil
}

// Start creates or recovers a pod and waits until its job runs or has already
// terminated. The caller bounds startup; kubelet pull retries remain pending.
// Image acquisition failures are CreateError on both drivers, while other
// failures after pod creation are StartError. Runtime details remain in errors.
func (c *Cluster) Start(ctx context.Context, job contract.Job) (contract.Handle, error) {
	config := c.config
	refused := func(kind contract.Failure, err error) error {
		return contract.Refused(kind, contract.MaskError(err, job.Confidential()))
	}
	cleanupTimeout := time.Duration(c.cleanupTimeout.Load())
	if job.ExecutionID == "" {
		return "", refused(contract.CreateError,
			fmt.Errorf("starting job: field executionID: execution identifier is required"))
	}
	if job.Image == "" {
		return "", refused(contract.CreateError,
			fmt.Errorf("starting job %s: field image: container image is required", job.ExecutionID))
	}
	// Falling back to the image's command would bypass the worker protocol.
	if len(job.Entrypoint) == 0 {
		return "", refused(contract.CreateError,
			fmt.Errorf("starting job %s: field entrypoint: command is required", job.ExecutionID))
	}

	// Resolve tags before any side effect: an unknown tag is a declaration
	// error, not a runtime failure.
	layers, err := config.overlays.layers(job.RunnerTags)
	if err != nil {
		return "", refused(contract.ConfigurationError, fmt.Errorf("starting job %s: %w", job.ExecutionID, err))
	}

	// Publish the credentials before the pod exists, so the kubelet finds them
	// when it pulls. A failure here is an image-acquisition failure like any
	// other refused pull.
	pullSecret, err := ensurePullSecret(ctx, config.client.CoreV1().Secrets(config.namespace),
		runtimeRetryBudget, config.project, job.Registries)
	if err != nil {
		return "", refused(contract.CreateError,
			fmt.Errorf("job %s on %s: %w", job.ExecutionID, config.address, err))
	}

	spec := podFor(job, config.namespace, config.project, pullSecret)
	if err := apply(spec, layers); err != nil {
		return "", refused(contract.ConfigurationError, fmt.Errorf("starting job %s: %w", job.ExecutionID, err))
	}
	pods := config.client.CoreV1().Pods(config.namespace)
	// AlreadyExists may follow a successful create whose response was lost.
	// Stop retrying, then verify ownership before recovering that pod.
	var conflict error
	pod, err := withRetries(ctx, runtimeRetryBudget, func(ctx context.Context) (*corev1.Pod, error) {
		result, err := pods.Create(ctx, spec, metav1.CreateOptions{})
		if apierrors.IsAlreadyExists(err) {
			conflict = err
			return nil, nil
		}
		return result, err
	})
	if err != nil {
		// The create may have succeeded. Reconciliation checks any resulting
		// pod against current engine state before deciding what to do with it.
		return "", refused(contract.CreateError,
			fmt.Errorf("job %s on %s: creating pod with image %s: %w", job.ExecutionID, config.address, job.Image, err))
	}
	var opening podReading
	if conflict != nil {
		name := podName(config.project, job.ExecutionID)
		existing, found, err := ourPod(ctx, pods, runtimeRetryBudget, name, config.project)
		if err != nil {
			return "", refused(contract.CreateError,
				fmt.Errorf("job %s on %s: inspecting existing pod %s: %w", job.ExecutionID, config.address, name, err))
		}
		if !found {
			return "", refused(contract.CreateError,
				fmt.Errorf("job %s on %s: creating pod with image %s: %w", job.ExecutionID, config.address, job.Image, conflict))
		}
		if actual := existing.Annotations[jobLabel]; actual != job.ExecutionID {
			return "", refused(contract.CreateError,
				fmt.Errorf("pod %s execution %q does not match requested execution %q", name, actual, job.ExecutionID))
		}
		pod = existing
		// Watches replay changes after this version, not the current state.
		// Preserve current waiting diagnostics and return already-started pods
		// immediately rather than waiting for a startup event that already passed.
		opening = readPod(pod)
		if state := opening.state; state == running || state == terminated {
			c.log.Info("recovered existing job pod",
				"job", job.ExecutionID, "image", job.Image, "pod", config.namespace+"/"+pod.Name)
			return contract.Handle(config.namespace + "/" + pod.Name), nil
		}
	}
	handle := contract.Handle(config.namespace + "/" + pod.Name)

	if imageFailure, err := waitUntilStarted(ctx, pods, pod, opening); err != nil {
		if ctx.Err() == context.Canceled {
			return "", refused(contract.StartError,
				fmt.Errorf("starting job %s on %s: %w", job.ExecutionID, config.address, err))
		}
		// Startup may have completed before its watch event arrived. Inspect
		// before refusing the launch. Inspection and deletion each get a fresh
		// budget because the caller's context may already have expired.
		inspectCtx, cancelInspect := cleanupContext(ctx, cleanupTimeout)
		defer cancelInspect()
		if started, inspectErr := hasStarted(inspectCtx, pods, runtimeRetryBudget, pod); started {
			c.log.Info("pod started before startup watch completed",
				"job", job.ExecutionID, "image", job.Image, "pod", string(handle), "reason", contract.MaskError(err, job.Confidential()))
			return handle, nil
		} else if inspectErr != nil {
			c.log.Error("failed to inspect pod after startup wait failed", "pod", string(handle), "reason", contract.MaskError(inspectErr, job.Confidential()))
			return "", refused(contract.StartError, fmt.Errorf("pod %s startup is unknown: %w: %w", handle, contract.ErrRuntimeDown, inspectErr))
		}
		// No startup could be recovered for this pod.
		cleanupCtx, cancelCleanup := cleanupContext(ctx, cleanupTimeout)
		defer cancelCleanup()
		if err := deletePod(cleanupCtx, pods, runtimeRetryBudget, pod); err != nil {
			c.log.Error("failed to remove pod after startup failure", "pod", string(handle), "reason", contract.MaskError(err, job.Confidential()))
		}
		failure := contract.StartError
		if imageFailure {
			failure = contract.CreateError
		}
		return "", refused(failure,
			fmt.Errorf("starting job %s on %s: %w", job.ExecutionID, config.address, err))
	}
	c.log.Info("pod started", "job", job.ExecutionID, "image", job.Image, "pod", string(handle))
	return handle, nil
}

// Watch reports an owned pod's exit code without removing it. Workers
// send command output directly; this method does not read pod logs.
func (c *Cluster) Watch(ctx context.Context, handle contract.Handle) (int32, error) {
	config := c.config
	id := string(handle)

	namespace, name, err := splitHandle(id)
	if err != nil {
		return 0, contract.Refused(contract.RunError, fmt.Errorf("watching pod %s on %s: %w", id, config.address, err))
	}
	pods := config.client.CoreV1().Pods(namespace)

	pod, found, err := ourPod(ctx, pods, runtimeRetryBudget, name, config.project)
	if err != nil {
		return 0, contract.Refused(contract.RunError, fmt.Errorf("inspecting pod %s on %s: %w", id, config.address, err))
	}
	if !found {
		return 0, contract.Refused(contract.RunError,
			fmt.Errorf("pod %s on %s: pod not found", id, config.address))
	}

	c.log.Info("watching pod", "pod", id)

	result, err := awaitPodEnd(ctx, pods, pod)
	if err != nil {
		return 0, contract.Refused(contract.RunError, fmt.Errorf("watching pod %s on %s: %w", id, config.address, err))
	}
	if result.state != terminated {
		cause := result.cause
		if err := ctx.Err(); err != nil {
			cause = fmt.Errorf("watching job: %w", err)
		}
		return 0, contract.Refused(contract.RunError, fmt.Errorf("watching pod %s on %s: %w", id, config.address, cause))
	}
	return result.code, nil
}

// Stop deletes an owned pod with the shared grace conversion and waits for
// object absence. Already absent pods count as stopped. Errors have no stage.
func (c *Cluster) Stop(ctx context.Context, handle contract.Handle, grace time.Duration) error {
	config := c.config
	id := string(handle)

	// Validate before truncating to seconds so small negative values are rejected.
	if grace < 0 {
		return contract.Cut(
			fmt.Errorf("stopping pod %s on %s: grace period must be nonnegative, got %s", id, config.address, grace))
	}
	seconds := contract.GraceSeconds(grace)
	namespace, name, err := splitHandle(id)
	if err != nil {
		return contract.Cut(fmt.Errorf("stopping pod %s on %s: %w", id, config.address, err))
	}
	pods := config.client.CoreV1().Pods(namespace)

	pod, found, err := ourPod(ctx, pods, runtimeRetryBudget, name, config.project)
	if err != nil {
		return contract.Cut(fmt.Errorf("inspecting pod %s on %s: %w", id, config.address, err))
	}
	if !found {
		return nil
	}

	c.log.Info("stopping pod", "pod", id, "grace", grace.String())

	if err := requestDeletion(ctx, pods, runtimeRetryBudget, pod, metav1.DeleteOptions{GracePeriodSeconds: &seconds}); err != nil {
		return contract.Cut(fmt.Errorf("stopping pod %s on %s: %w", id, config.address, err))
	}
	// Accepted deletion is not yet object removal. Keep the caller's deadline
	// while waiting, including any delay caused by grace or finalizers.
	if err := waitUntilGone(ctx, pods, runtimeRetryBudget, pod); err != nil {
		return contract.Cut(fmt.Errorf("waiting for pod %s on %s to stop: %w", id, config.address, err))
	}
	return nil
}
