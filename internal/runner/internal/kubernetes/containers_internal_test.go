package kubernetes

import (
	"context"
	"errors"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8stesting "k8s.io/client-go/testing"

	"code.kilantis.com/ordos/internal/runner/internal/contract"
)

// Reconciliation matches job names and uses namespace/name handles for later
// Watch and Stop calls, including after a server restart.
func TestListContainers_ReturnsExecutionIDsAndHandles(t *testing.T) {
	cluster := newTestCluster(t)
	cluster.createPod(t, named("17/0/build#1"))
	cluster.createPod(t, named("17/0/test#2"))

	running, err := cluster.ListContainers(t.Context())

	if err != nil {
		t.Fatalf("ListContainers: %v", err)
	}
	want := map[string]contract.Handle{
		"17/0/build#1": contract.Handle(testNamespace + "/" + podName(testProjectID, "17/0/build#1")),
		"17/0/test#2":  contract.Handle(testNamespace + "/" + podName(testProjectID, "17/0/test#2")),
	}
	if len(running) != len(want) {
		t.Fatalf("ListContainers returned %v, want names and handles %v", running, want)
	}
	for _, container := range running {
		if want[container.ExecutionID] != container.Handle {
			t.Errorf("container %s has handle %s, want %s", container.ExecutionID, container.Handle, want[container.ExecutionID])
		}
	}
}

// Annotations preserve the full job name; sanitized labels cannot match the
// server's expected execution identity.
func TestListContainers_UsesFullNameAnnotation(t *testing.T) {
	const jobName = "17/0/Build Site#1"
	cluster := newTestCluster(t)
	cluster.createPod(t, named(jobName))

	running, err := cluster.ListContainers(t.Context())

	if err != nil {
		t.Fatalf("ListContainers: %v", err)
	}
	if len(running) != 1 {
		t.Fatalf("ListContainers returned %v, want one pod", running)
	}
	if running[0].ExecutionID != jobName {
		t.Errorf("job name = %q, want full annotation %q; sanitized label is %q",
			running[0].ExecutionID, jobName, labelValue(jobName))
	}
}

// Both labels are needed to keep unrelated workloads and other ordos projects' jobs
// out of orphan cleanup in a shared namespace.
func TestListContainers_FiltersByProjectAndJobLabels(t *testing.T) {
	cluster := newTestCluster(t)
	cluster.createPod(t, named("17/0/build#1"))
	strangers := map[string]*corev1.Pod{
		"unrelated pod": {ObjectMeta: metav1.ObjectMeta{Name: "a-database", Namespace: testNamespace}},
		"another project's pod": {ObjectMeta: metav1.ObjectMeta{
			Name:        "ordos-rouen-17-0-build-1-0f1e2d3c",
			Namespace:   testNamespace,
			Labels:      map[string]string{jobLabel: "build", projectLabel: "rouen"},
			Annotations: map[string]string{jobLabel: "17/0/build#1"},
		}},
	}
	for what, pod := range strangers {
		if _, err := cluster.pods().Create(t.Context(), pod, metav1.CreateOptions{}); err != nil {
			t.Fatalf("creating %s: %v", what, err)
		}
	}

	running, err := cluster.ListContainers(t.Context())

	if err != nil {
		t.Fatalf("ListContainers: %v", err)
	}
	for what, stranger := range strangers {
		for _, container := range running {
			if strings.HasSuffix(string(container.Handle), "/"+stranger.Name) {
				t.Errorf("ListContainers included %s: %v", what, container)
			}
		}
	}
	if len(running) != 1 {
		t.Errorf("ListContainers returned %v, want this project's one pod", running)
	}
}

// Keep owned pods without a job annotation discoverable for orphan cleanup.
func TestListContainers_IncludesMissingNameAnnotation(t *testing.T) {
	cluster := newTestCluster(t)
	bare := named("17/0/build#1")
	bare.Annotations = nil
	cluster.createPod(t, bare)

	running, err := cluster.ListContainers(t.Context())

	if err != nil {
		t.Fatalf("ListContainers: %v", err)
	}
	want := contract.Container{ExecutionID: "", Handle: contract.Handle(testNamespace + "/" + bare.Name)}
	if len(running) != 1 || running[0] != want {
		t.Errorf("ListContainers returned %v, want owned pod without annotation %v", running, []contract.Container{want})
	}
}

// Failed listings must not look empty and cause expected pods to be marked lost.
func TestListContainers_FailureNamesClusterAndNamespace(t *testing.T) {
	cluster := newTestCluster(t)
	cluster.client.PrependReactor("list", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("no right to list pods")
	})

	running, err := cluster.ListContainers(t.Context())

	if err == nil {
		t.Fatalf("ListContainers succeeded despite list failure: %v", running)
	}
	if running != nil {
		t.Errorf("ListContainers returned containers alongside error: %v", running)
	}
	for _, want := range []string{testClusterURL, testNamespace, "no right to list pods"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("ListContainers error %q does not contain %q", err, want)
		}
	}
}

func TestListContainers_CancelledContext(t *testing.T) {
	cluster := newTestCluster(t)
	cluster.createPod(t, named("17/0/build#1"))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	running, err := cluster.ListContainers(ctx)

	if err == nil {
		t.Fatalf("ListContainers succeeded with cancelled context: %v", running)
	}
	if running != nil {
		t.Errorf("ListContainers returned containers with cancelled context: %v", running)
	}
}

// named sets pod identity and the full job-name annotation; createPod adds labels.
func named(name string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:        podName(testProjectID, name),
			Namespace:   testNamespace,
			Annotations: map[string]string{jobLabel: name},
		},
	}
}
