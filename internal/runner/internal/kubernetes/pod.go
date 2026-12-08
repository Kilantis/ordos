package kubernetes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"

	"code.kilantis.com/ordos/internal/compute"
	"code.kilantis.com/ordos/internal/runner/internal/contract"
)

const (
	// jobLabel supports selection with a sanitized value. The same-named
	// annotation preserves the complete execution identifier for reconciliation.
	jobLabel = "ordos.job"
	// projectLabel isolates ordos projects sharing a namespace.
	projectLabel = "ordos.project"
	jobContainer = "job"
)

// namePrefix starts every pod name.
const namePrefix = "ordos-"

// maxNameBytes keeps pod names within 63 bytes: the prefix, up to 6 bytes for
// the project ID, 2 separators and the 8-byte digest suffix.
const maxNameBytes = 63 - len(namePrefix) - 6 - 2 - 8

// podFor builds a single-container pod. Its entrypoint downloads the worker;
// no helper image or copied files are required.
func podFor(job contract.Job, namespace, project, pullSecret string) *corev1.Pod {
	disabled := false
	var pullSecrets []corev1.LocalObjectReference
	if pullSecret != "" {
		pullSecrets = []corev1.LocalObjectReference{{Name: pullSecret}}
	}
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:        podName(project, job.ExecutionID),
			Namespace:   namespace,
			Labels:      map[string]string{jobLabel: labelValue(job.ExecutionID), projectLabel: project},
			Annotations: map[string]string{jobLabel: job.ExecutionID},
		},
		Spec: corev1.PodSpec{
			// The engine owns job retries.
			RestartPolicy: corev1.RestartPolicyNever,
			// Do not grant implicit cluster credentials or service environment
			// variables. Kubernetes may still supply its API address, which does
			// not grant access by itself.
			AutomountServiceAccountToken: &disabled,
			EnableServiceLinks:           &disabled,
			// The kubelet reads the credential for this image from the secret
			// ordos maintains. Credentials stay in the secret and never
			// appear in the pod specification.
			ImagePullSecrets: pullSecrets,
			Containers: []corev1.Container{{
				Name:            jobContainer,
				Image:           job.Image,
				ImagePullPolicy: corev1.PullIfNotPresent,
				Command:         commandOf(job.Entrypoint),
				Env:             environmentOf(job.Environment),
				Resources:       resources(job),
			}},
		},
	}
}

// resources includes positive amounts only. Omitted resources remain subject to
// any namespace defaults or policies.
func resources(job contract.Job) corev1.ResourceRequirements {
	return corev1.ResourceRequirements{Requests: resourceList(job.Requests), Limits: resourceList(job.Limits)}
}

func resourceList(values compute.Values) corev1.ResourceList {
	list := corev1.ResourceList{}
	if millicores := values.CPU; millicores > 0 {
		list[corev1.ResourceCPU] = *resource.NewMilliQuantity(millicores, resource.DecimalSI)
	}
	if bytes := values.Memory; bytes > 0 {
		list[corev1.ResourceMemory] = *resource.NewQuantity(bytes, resource.BinarySI)
	}
	if bytes := values.Disk; bytes > 0 {
		list[corev1.ResourceEphemeralStorage] = *resource.NewQuantity(bytes, resource.BinarySI)
	}
	if len(list) == 0 {
		return nil
	}
	return list
}

// Retry policy allows five calls with delays of 200, 400, 800, and 1600 ms.
// These adapter policy values are separate from configured job deadlines.
const maxTries = 5
const firstRetryWait = 200 * time.Millisecond

// runtimeRetryBudget limits when another call may start, not call duration.
const runtimeRetryBudget = 30 * time.Second

// withRetries retries transient API failures within an attempt count and delay
// budget. Calls retain the caller's context: within decides whether another
// retry starts, but does not interrupt an in-flight request. Start handles
// AlreadyExists separately so a retried create can recover a lost response.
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

// isPermanentError uses structured API reasons and status codes, never message
// matching. A proxy-generated 404 can therefore be mistaken for a permanent API
// refusal; the common missing-namespace case is intentionally not retried.
//
// Rate limits, conflicts, and forbidden responses remain retryable. In
// particular, temporary quota exhaustion and permanent RBAC denial can share a
// forbidden status. Retrying both avoids consuming attempts on brief quota
// pressure, at the cost of extra delay for permanent authorization failures.
// Kubelet image-pull states are handled by readPod, not by this API-call policy.
func isPermanentError(err error) bool {
	return apierrors.IsNotFound(err) ||
		apierrors.IsBadRequest(err) ||
		apierrors.IsInvalid(err) ||
		apierrors.IsMethodNotSupported(err) ||
		apierrors.IsUnsupportedMediaType(err) ||
		apierrors.IsRequestEntityTooLargeError(err)
}

// ourPod returns an owned pod, found=false for absence, or an error for foreign
// ownership. Both labels are required before Watch or Stop can act on a pod.
func ourPod(ctx context.Context, pods corev1client.PodInterface, within time.Duration, name, project string) (*corev1.Pod, bool, error) {
	pod, err := withRetries(ctx, within, func(ctx context.Context) (*corev1.Pod, error) {
		result, err := pods.Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		return result, err
	})
	if err != nil {
		return nil, false, fmt.Errorf("getting pod %s: %w", name, err)
	}
	if pod == nil {
		return nil, false, nil
	}
	if _, ok := pod.Labels[jobLabel]; !ok {
		return nil, false, fmt.Errorf("pod lacks ownership label %s", jobLabel)
	}
	if owner := pod.Labels[projectLabel]; owner != project {
		return nil, false, fmt.Errorf("pod has %s=%s, expected project %s", projectLabel, owner, project)
	}
	return pod, true, nil
}

// selector must include ordos label. Otherwise reconciliation could stop
// another deployment's pods as unexpected work in a shared namespace.
func selector(project string) string {
	return jobLabel + "," + projectLabel + "=" + project
}

// hasStarted checks whether the job container is running or has terminated.
// Absence or replacement cannot establish startup of this pod; an inspection
// error remains distinct from a negative answer.
func hasStarted(ctx context.Context, pods corev1client.PodInterface, within time.Duration, expected *corev1.Pod) (bool, error) {
	pod, err := withRetries(ctx, within, func(ctx context.Context) (*corev1.Pod, error) {
		return pods.Get(ctx, expected.Name, metav1.GetOptions{})
	})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("checking whether pod %s started: %w", expected.Name, err)
	}
	if pod.UID != expected.UID {
		return false, nil
	}
	state := readPod(pod).state
	return state == running || state == terminated, nil
}

// deletePod requests deletion and waits for object absence. An already absent
// pod counts as removed; failures leave recovery to the caller or reconciliation.
func deletePod(ctx context.Context, pods corev1client.PodInterface, within time.Duration, pod *corev1.Pod) error {
	if err := requestDeletion(ctx, pods, within, pod, metav1.DeleteOptions{}); err != nil {
		return fmt.Errorf("deleting pod %s: %w", pod.Name, err)
	}
	return waitUntilGone(ctx, pods, within, pod)
}

// requestDeletion deletes the inspected pod only. Its UID precondition protects
// a replacement with the same name. After a conflict, inspect the UID before
// treating the pod as gone: a concurrent update can also cause a conflict.
func requestDeletion(ctx context.Context, pods corev1client.PodInterface, within time.Duration, pod *corev1.Pod, options metav1.DeleteOptions) error {
	options.Preconditions = &metav1.Preconditions{UID: &pod.UID}
	_, err := withRetries(ctx, within, func(ctx context.Context) (any, error) {
		err := pods.Delete(ctx, pod.Name, options)
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		if apierrors.IsConflict(err) {
			current, readErr := pods.Get(ctx, pod.Name, metav1.GetOptions{})
			if apierrors.IsNotFound(readErr) || readErr == nil && current.UID != pod.UID {
				return nil, nil
			}
			if readErr != nil {
				return nil, readErr
			}
		}
		return nil, err
	})
	return err
}

// splitHandle reads the namespace and pod name needed to recover a runtime
// handle independently of the process that created it.
func splitHandle(id string) (namespace, name string, err error) {
	namespace, name, found := strings.Cut(id, "/")
	if !found || namespace == "" || name == "" {
		return "", "", fmt.Errorf("invalid pod handle %q: expected namespace/pod", id)
	}
	return namespace, name, nil
}

// podName combines a readable project prefix, sanitized execution name, and a
// stable digest of the full name. The digest reduces sanitization collisions;
// labels and annotations retain ownership and the original execution identifier.
//
//	ordos-brest-7q3n8fk2wr5tzb9jv6hxc4m0ds-35a284a4
func podName(project, name string) string {
	return namePrefix + project + "-" + labelValue(name) + "-" + fingerprint(name)
}

// fingerprint uses the chosen eight-character suffix budget. It is stable across
// processes, unlike a seeded map hash, but does not guarantee collision freedom.
func fingerprint(name string) string {
	sum := sha256.Sum256([]byte(name))
	return hex.EncodeToString(sum[:])[:8]
}

// labelValue produces a lowercase, bounded label value for the readable part of
// a pod name. The original identifier is preserved separately in an annotation.
func labelValue(job string) string {
	sanitized := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			return r
		case r >= 'A' && r <= 'Z':
			return r + ('a' - 'A')
		}
		return '-'
	}, job)
	if len(sanitized) > maxNameBytes {
		sanitized = sanitized[:maxNameBytes]
	}
	sanitized = strings.Trim(sanitized, "-")
	if sanitized == "" {
		return "job"
	}
	return sanitized
}

// environmentOf sorts variables and escapes kubelet expansion to preserve their
// literal values, including credentials containing dollars or variable references.
func environmentOf(values map[string]string) []corev1.EnvVar {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)

	env := make([]corev1.EnvVar, 0, len(names))
	for _, name := range names {
		env = append(env, corev1.EnvVar{Name: name, Value: strings.ReplaceAll(values[name], "$", "$$")})
	}
	return env
}

// commandOf escapes kubelet expansion so the container receives the caller's
// literal arguments. Shell expansion, if requested, belongs to the shell.
func commandOf(arguments []string) []string {
	command := make([]string, len(arguments))
	for i, argument := range arguments {
		command[i] = strings.ReplaceAll(argument, "$", "$$")
	}
	return command
}
