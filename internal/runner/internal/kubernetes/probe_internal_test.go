//go:build integration && ordosprobe

// Live Kubernetes probes require explicit opt-in and a configured cluster.
// The repository helper can provision one:
//
//	trap './tools/kube.sh down' EXIT; kubeconfig="$(./tools/kube.sh up)"; ORDOS_PROBE_KUBECONFIG="$kubeconfig" go test -tags 'integration,ordosprobe' -count=1 ./internal/runner/internal/kubernetes/
//
// They cover identity annotations, completed-job recovery, project isolation,
// required RBAC permissions, and API errors versus kubelet startup retries.

package kubernetes

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"

	"code.kilantis.com/ordos/internal/compute"
	"code.kilantis.com/ordos/internal/runner/internal/contract"
)

// Select an existing cluster. ./tools/kube.sh up prints a suitable kubeconfig path.
const probeKubeconfigEnv = "ORDOS_PROBE_KUBECONFIG"

// Shared namespace override for these probes and ./tools/kube.sh.
const probeNamespaceEnv = "ORDOS_KUBE_NAMESPACE"

// Default namespace created by ./tools/kube.sh up.
const probeNamespace = "ordos"

// BusyBox supplies shell commands without requiring a custom image.
const probeImage = "busybox:latest"

// Exercise the minimum cleanup timeout accepted by project configuration.
const probeCleanupTimeout = 30 * time.Second

// Allow startup time for an uncached image pull from a public registry.
const probeWait = 90 * time.Second

// Allow the termination trap to finish while bounding probe duration.
const probeGrace = 5 * time.Second

// probe scopes a runner and cleanup to one project in the selected namespace.
type probe struct {
	*Cluster
	project        string
	namespace      string
	client         kubernetes.Interface
	kubeconfigPath string
}

// newProbe uses a fresh project identifier and registers pod cleanup.
func newProbe(t *testing.T) *probe {
	t.Helper()
	return newProbeFor(t, randomID())
}

// newProbeFor also supports restarting a runner for the same prober.
func newProbeFor(t *testing.T, project string) *probe {
	t.Helper()
	path := os.Getenv(probeKubeconfigEnv)
	if path == "" {
		t.Fatalf("%s is unset; ./tools/kube.sh up prints a probe kubeconfig path", probeKubeconfigEnv)
	}
	namespace := os.Getenv(probeNamespaceEnv)
	if namespace == "" {
		namespace = probeNamespace
	}
	runner, err := New(section(path, namespace), project, probeCleanupTimeout, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("constructing runner from %s: %v", probeKubeconfigEnv, err)
	}
	prober := &probe{Cluster: runner, project: project, namespace: namespace, client: runner.config.client, kubeconfigPath: path}
	t.Cleanup(func() { prober.sweep(t) })
	return prober
}

// section creates runner configuration for the selected cluster and namespace.
func section(kubeconfig, namespace string) []byte {
	return fmt.Appendf(nil, "kubeconfig: %s\nnamespace: %s\n", kubeconfig, namespace)
}

// sweep requests immediate deletion of pods owned by this probe, including those
// left by failed tests. It reports request errors but does not wait for absence.
func (p *probe) sweep(t *testing.T) {
	t.Helper()
	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	graceSeconds := int64(0)
	err := p.client.CoreV1().Pods(p.namespace).DeleteCollection(ctx,
		metav1.DeleteOptions{GracePeriodSeconds: &graceSeconds},
		metav1.ListOptions{LabelSelector: selector(p.project)})
	if err != nil {
		t.Errorf("deleting probe pods for project %s: %v", p.project, err)
	}
}

// start fails the test if the job cannot be started.
func (p *probe) start(t *testing.T, name string, entrypoint []string) contract.Handle {
	t.Helper()
	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	handle, err := p.Start(ctx, contract.Job{ExecutionID: name, Image: probeImage, Entrypoint: entrypoint})
	if err != nil {
		t.Fatalf("starting job %s: %v", name, err)
	}
	return handle
}

// randomID returns six letters, valid as a project ID or a resource name suffix.
func randomID() string {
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

// sleeps keeps the container running for stop and watch probes.
func sleeps() []string {
	return []string{"/bin/sh", "-c", "sleep 3600"}
}

// traps exits with code on SIGTERM. Background sleep plus wait lets the shell
// handle signals promptly instead of deferring its trap during a foreground sleep.
func traps(code int) []string {
	return []string{"/bin/sh", "-c", fmt.Sprintf("trap 'sleep 0.4; echo ORDOS_TRAPPED; exit %d' TERM; echo ORDOS_READY; sleep 3600 & wait", code)}
}

func TestNew_MissingKubeconfig(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nowhere.yaml")
	_, err := New(section(missing, probeNamespace), randomID(), probeCleanupTimeout, slog.New(slog.DiscardHandler))
	if err == nil {
		t.Fatal("New accepted a missing kubeconfig")
	}
	if !strings.Contains(err.Error(), missing) {
		t.Errorf("error does not identify the missing file: %v", err)
	}
}

func TestNew_MissingContext(t *testing.T) {
	path := os.Getenv(probeKubeconfigEnv)
	if path == "" {
		t.Fatalf("%s must name a probe kubeconfig", probeKubeconfigEnv)
	}
	_, err := New(fmt.Appendf(nil, "kubeconfig: %s\ncontext: no-such-context\n", path),
		randomID(), probeCleanupTimeout, slog.New(slog.DiscardHandler))
	if err == nil {
		t.Fatal("New accepted a missing context")
	}
	if !strings.Contains(err.Error(), path) {
		t.Errorf("error does not identify kubeconfig: %v", err)
	}
}

func TestNew_ContextRequiresKubeconfig(t *testing.T) {
	_, err := New([]byte("context: k3d-ordos\n"), randomID(), probeCleanupTimeout, slog.New(slog.DiscardHandler))
	if err == nil {
		t.Fatal("New accepted a context without a kubeconfig")
	}
	if !strings.Contains(err.Error(), "field context") {
		t.Errorf("error does not identify context field: %v", err)
	}
}

func TestNew_InClusterConfigUnavailable(t *testing.T) {
	// Without a kubeconfig, New uses in-cluster configuration. This probe assumes
	// it runs outside a Kubernetes pod.
	_, err := New([]byte("namespace: ordos\n"), randomID(), probeCleanupTimeout, slog.New(slog.DiscardHandler))
	if err == nil {
		t.Fatal("New succeeded without in-cluster configuration")
	}
	if !strings.Contains(err.Error(), "loading in-cluster configuration") {
		t.Errorf("error does not identify in-cluster configuration: %v", err)
	}
}

func TestStart_ReturnsRunningPod(t *testing.T) {
	prober := newProbe(t)
	began := time.Now()
	handle := prober.start(t, "starts", sleeps())
	t.Logf("Start took %s", time.Since(began).Round(time.Millisecond))
	if handle == "" {
		t.Fatal("Start returned an empty pod handle")
	}
	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	pod, err := prober.client.CoreV1().Pods(prober.namespace).Get(ctx, podName(prober.project, "starts"), metav1.GetOptions{})
	if err != nil {
		t.Fatalf("getting started pod: %v", err)
	}
	if got := readPod(pod).state; got != running {
		t.Errorf("pod state after Start = %v, want running", got)
	}
}

func TestListContainers_PreservesExecutionID(t *testing.T) {
	// Annotations preserve names altered by the driver's naming policy.
	prober := newProbe(t)
	names := []string{
		"ordinary",
		strings.Repeat("long", 20),
		"Deploy_Web/Front",
	}
	if len(names[1]) != 80 {
		t.Fatalf("long job name has %d characters, want 80", len(names[1]))
	}
	for _, name := range names {
		prober.start(t, name, sleeps())
	}
	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	containers, err := prober.ListContainers(ctx)
	if err != nil {
		t.Fatalf("ListContainers: %v", err)
	}
	read := map[string]bool{}
	for _, container := range containers {
		read[container.ExecutionID] = true
	}
	for _, name := range names {
		if !read[name] {
			t.Errorf("ListContainers omitted job %q: %v", name, read)
		}
	}
}

func TestWatch_ReturnsExitCodeUntilExplicitStop(t *testing.T) {
	prober := newProbe(t)
	handle := prober.start(t, "watched", exits(7))
	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	code, err := prober.Watch(ctx, handle)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	if code != 7 {
		t.Errorf("exit code = %d, want 7", code)
	}
	if _, err := prober.client.CoreV1().Pods(prober.namespace).Get(ctx, podName(prober.project, "watched"), metav1.GetOptions{}); err != nil {
		t.Fatalf("Watch removed completed pod: %v", err)
	}
	if err := prober.Stop(ctx, handle, 0); err != nil {
		t.Fatal(err)
	}
	_, err = prober.client.CoreV1().Pods(prober.namespace).Get(ctx, podName(prober.project, "watched"), metav1.GetOptions{})
	if !apierrors.IsNotFound(err) {
		t.Errorf("getting pod after Stop = %v, want NotFound", err)
	}
}

func TestStart_ReusesExistingPod(t *testing.T) {
	prober := newProbe(t)
	first := prober.start(t, "twice", sleeps())
	second := prober.start(t, "twice", sleeps())
	if first != second {
		t.Errorf("repeated Start returned different handles: %q and %q", first, second)
	}
}

func TestStop_AllowsPreparedTrapToComplete(t *testing.T) {
	prober := newProbe(t)
	handle := prober.start(t, "trapping", traps(42))
	ctx, cancel := context.WithTimeout(t.Context(), probeWait)
	defer cancel()
	pods := prober.client.CoreV1().Pods(prober.namespace)
	name := podName(prober.project, "trapping")
	// Log access belongs to the probe administrator, not the runtime's role.
	logs, err := pods.GetLogs(name, &corev1.PodLogOptions{Container: jobContainer, Follow: true}).Stream(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer logs.Close()
	scanner := bufio.NewScanner(logs)
	if !scanner.Scan() || scanner.Text() != "ORDOS_READY" {
		t.Fatalf("trap not ready: %v", scanner.Err())
	}
	stopped := make(chan error, 1)
	go func() { stopped <- prober.Stop(ctx, handle, probeGrace) }()
	if !scanner.Scan() || scanner.Text() != "ORDOS_TRAPPED" {
		t.Fatalf("trap did not complete: %v", scanner.Err())
	}
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	if _, err := pods.Get(ctx, name, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("pod remains after stop: %v", err)
	}
}

func TestWatch_RecoversCompletedJobAfterRunnerRestart(t *testing.T) {
	project := randomID()
	prober := newProbeFor(t, project)
	prober.start(t, "unfollowed", exits(9))

	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	if err := waitUntilEnded(ctx, prober, podName(project, "unfollowed")); err != nil {
		t.Fatalf("waiting for unwatched job completion: %v", err)
	}

	// Use a fresh runner without sharing the original instance's memory.
	after := newProbeFor(t, project)
	containers, err := after.ListContainers(ctx)
	if err != nil {
		t.Fatalf("ListContainers after runner restart: %v", err)
	}
	var handle contract.Handle
	for _, container := range containers {
		if container.ExecutionID == "unfollowed" {
			handle = container.Handle
		}
	}
	if handle == "" {
		t.Fatalf("restarted runner omitted completed pod: %v", containers)
	}
	code, err := after.Watch(ctx, handle)
	if err != nil {
		t.Fatalf("recovering completed job with Watch: %v", err)
	}
	if code != 9 {
		t.Errorf("recovered exit code = %d, want 9", code)
	}
}

// waitUntilEnded polls runtime state before testing recovery through a new runner.
func waitUntilEnded(ctx context.Context, prober *probe, name string) error {
	for {
		pod, err := prober.client.CoreV1().Pods(prober.namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if readPod(pod).state == terminated {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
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
			t.Fatalf("listing pods for project %s: %v", project.probe.project, err)
		}
		read := map[string]bool{}
		for _, container := range containers {
			read[container.ExecutionID] = true
		}
		if !read[project.want] {
			t.Errorf("project %s omitted its job %s: %v", project.probe.project, project.want, read)
		}
		if read[project.otherJob] {
			t.Errorf("project %s listed another project's job %s", project.probe.project, project.otherJob)
		}
	}
}

func TestStart_MissingNamespace(t *testing.T) {
	// A pod list may not distinguish a missing namespace from an empty one;
	// create diagnostics must identify the namespace to configure.
	path := os.Getenv(probeKubeconfigEnv)
	if path == "" {
		t.Fatalf("%s must name a probe kubeconfig", probeKubeconfigEnv)
	}
	namespace := "ordos-probe-" + randomID()
	cluster, err := New(section(path, namespace), randomID(), probeCleanupTimeout, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("constructing runner with missing namespace: %v", err)
	}
	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	began := time.Now()
	_, err = cluster.Start(ctx, contract.Job{ExecutionID: "nowhere", Image: probeImage, Entrypoint: exits(0)})
	took := time.Since(began)
	t.Logf("Start with missing namespace took %s: %v", took.Round(time.Millisecond), err)
	if err == nil {
		t.Fatal("Start succeeded in a missing namespace")
	}
	if !strings.Contains(err.Error(), namespace) {
		t.Errorf("error does not identify missing namespace: %v", err)
	}
}

// Allow time for the kubelet to attempt the image pull and publish its failure.
const imagePullTimeout = 15 * time.Second

func TestStart_MissingImageWaitsForDeadline(t *testing.T) {
	// Let the kubelet retry until the caller's startup deadline, then classify
	// known image failures as CreateError, matching Docker's classification.
	// Kubelet retries are independent of retries of the runner's API requests.
	prober := newProbe(t)
	ctx, done := context.WithTimeout(context.Background(), imagePullTimeout)
	defer done()
	image := "ordos-probe-missing-image:" + randomID()
	began := time.Now()
	_, err := prober.Start(ctx, contract.Job{ExecutionID: "unpullable", Image: image, Entrypoint: exits(0)})
	took := time.Since(began)
	t.Logf("Start with missing image took %s: %v", took.Round(time.Millisecond), err)
	if err == nil {
		t.Fatal("Start succeeded with a missing image")
	}
	if got := contract.FailureOf(err); got != contract.CreateError {
		t.Errorf("failure kind = %v, want CreateError for image pull failure", got)
	}
	if !strings.Contains(err.Error(), image) {
		t.Errorf("error does not identify missing image: %v", err)
	}
	if took < imagePullTimeout {
		t.Errorf("Start failed after %s, before startup deadline %s; image pull retries must remain pending", took, imagePullTimeout)
	}
	inspection, cancelInspection := context.WithTimeout(t.Context(), probeWait)
	defer cancelInspection()
	containers, err := prober.ListContainers(inspection)
	if err != nil {
		t.Fatalf("ListContainers after startup failure: %v", err)
	}
	if len(containers) != 0 {
		t.Errorf("startup failure left pods: %v", containers)
	}
}

func TestCheckHealth_RequiredRBACVerbsSuffice(t *testing.T) {
	// Exercise health, listing and execution under the documented five pod verbs.
	prober := newProbe(t)
	restricted := prober.asServiceAccount(t, "create", "get", "watch", "delete", "list")

	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	if err := restricted.CheckHealth(ctx); err != nil {
		t.Fatalf("CheckHealth with required pod permissions: %v", err)
	}
	handle, err := restricted.Start(ctx, contract.Job{ExecutionID: "granted", Image: probeImage, Entrypoint: exits(3)})
	if err != nil {
		t.Fatalf("Start with required pod permissions: %v", err)
	}
	if _, err := restricted.ListContainers(ctx); err != nil {
		t.Fatalf("ListContainers with required pod permissions: %v", err)
	}
	code, err := restricted.Watch(ctx, handle)
	if err != nil {
		t.Fatalf("Watch with required pod permissions: %v", err)
	}
	if code != 3 {
		t.Errorf("exit code = %d, want 3", code)
	}
}

func TestCheckHealth_MissingListPermission(t *testing.T) {
	// Launch and Watch alone cannot detect missing reconciliation permission.
	prober := newProbe(t)
	restricted := prober.asServiceAccount(t, "create", "get", "watch", "delete")

	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	handle, err := restricted.Start(ctx, contract.Job{ExecutionID: "unlisted", Image: probeImage, Entrypoint: exits(5)})
	if err != nil {
		t.Fatalf("Start without list permission: %v", err)
	}
	code, err := restricted.Watch(ctx, handle)
	if err != nil {
		t.Fatalf("Watch without list permission: %v", err)
	}
	if code != 5 {
		t.Errorf("exit code = %d, want 5", code)
	}
	for _, result := range []struct {
		operation string
		err       error
	}{
		{"CheckHealth", restricted.CheckHealth(ctx)},
		{"ListContainers", errorOf(restricted.ListContainers(ctx))},
	} {
		if result.err == nil {
			t.Errorf("%s succeeded without list permission", result.operation)
			continue
		}
		if !strings.Contains(result.err.Error(), `cannot list resource "pods"`) {
			t.Errorf("%s error omits API server diagnostic: %v", result.operation, result.err)
		}
		if !strings.Contains(result.err.Error(), prober.namespace) {
			t.Errorf("%s error omits namespace: %v", result.operation, result.err)
		}
	}
}

// errorOf adapts result-returning calls to error-only table entries.
func errorOf[T any](_ T, err error) error { return err }

// asServiceAccount creates a runner authenticated with a fresh account whose
// role grants the supplied pod verbs in this namespace.
func (p *probe) asServiceAccount(t *testing.T, verbs ...string) *Cluster {
	t.Helper()
	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	name := "ordos-probe-" + randomID()

	accounts := p.client.CoreV1().ServiceAccounts(p.namespace)
	if _, err := accounts.Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: name}}, metav1.CreateOptions{}); err != nil {
		t.Fatalf("creating service account: %v", err)
	}
	cleanupResource(t, func(ctx context.Context) error { return accounts.Delete(ctx, name, metav1.DeleteOptions{}) })

	roles := p.client.RbacV1().Roles(p.namespace)
	if _, err := roles.Create(ctx, &rbacv1.Role{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Rules:      []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: verbs}},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatalf("creating role with verbs %v: %v", verbs, err)
	}
	cleanupResource(t, func(ctx context.Context) error { return roles.Delete(ctx, name, metav1.DeleteOptions{}) })

	bindings := p.client.RbacV1().RoleBindings(p.namespace)
	if _, err := bindings.Create(ctx, &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Name: name, Namespace: p.namespace}},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: name},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatalf("creating role binding: %v", err)
	}
	cleanupResource(t, func(ctx context.Context) error { return bindings.Delete(ctx, name, metav1.DeleteOptions{}) })

	hour := int64(time.Hour / time.Second)
	token, err := accounts.CreateToken(ctx, name, &authenticationv1.TokenRequest{
		Spec: authenticationv1.TokenRequestSpec{ExpirationSeconds: &hour},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("creating service account token: %v", err)
	}

	cluster, err := New(section(p.kubeconfigFor(t, name, token.Status.Token), p.namespace),
		p.project, probeCleanupTimeout, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("constructing runner for service account %s: %v", name, err)
	}
	waitUntilBound(t, cluster, p.namespace)
	return cluster
}

// kubeconfigFor preserves the cluster address and CA configuration while replacing
// authentication with the supplied token.
func (p *probe) kubeconfigFor(t *testing.T, account, token string) string {
	t.Helper()
	source, err := clientcmd.LoadFromFile(p.kubeconfigPath)
	if err != nil {
		t.Fatalf("reading kubeconfig %s: %v", p.kubeconfigPath, err)
	}
	currentContext, found := source.Contexts[source.CurrentContext]
	if !found {
		t.Fatalf("kubeconfig %s references missing current context %s", p.kubeconfigPath, source.CurrentContext)
	}
	config := clientcmdapi.NewConfig()
	config.Clusters[currentContext.Cluster] = source.Clusters[currentContext.Cluster]
	config.AuthInfos[account] = &clientcmdapi.AuthInfo{Token: token}
	config.Contexts[account] = &clientcmdapi.Context{Cluster: currentContext.Cluster, AuthInfo: account, Namespace: p.namespace}
	config.CurrentContext = account

	path := filepath.Join(t.TempDir(), account+".yaml")
	if err := clientcmd.WriteToFile(*config, path); err != nil {
		t.Fatalf("writing kubeconfig for %s: %v", account, err)
	}
	return path
}

// waitUntilBound allows authorization caches to observe the new role binding.
func waitUntilBound(t *testing.T, cluster *Cluster, namespace string) {
	t.Helper()
	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	pods := cluster.config.client.CoreV1().Pods(namespace)
	for {
		// All probe roles grant get. A missing pod changes from forbidden to
		// not found once authorization takes effect.
		_, err := pods.Get(ctx, "ordos-probe-missing-pod", metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return
		}
		if err != nil && !apierrors.IsForbidden(err) {
			t.Fatalf("checking role propagation with missing pod: %v", err)
		}
		select {
		case <-ctx.Done():
			t.Fatalf("role binding did not take effect: %v", errors.Join(ctx.Err(), err))
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// cleanupResource bounds cleanup and reports failures without skipping later resources.
func cleanupResource(t *testing.T, remove func(context.Context) error) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), probeWait)
		defer cancel()
		if err := remove(ctx); err != nil && !apierrors.IsNotFound(err) {
			t.Errorf("deleting probe resource: %v", err)
		}
	})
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
	pods, err := p.client.CoreV1().Pods(p.namespace).List(ctx, metav1.ListOptions{LabelSelector: selector(p.project)})
	if err != nil {
		t.Fatal(err)
	}
	if len(pods.Items) != 1 || len(pods.Items[0].Spec.Volumes) != 0 {
		t.Fatalf("unexpected pods or volumes: %+v", pods.Items)
	}
	if code, err := p.Watch(ctx, handle); err != nil || code != 0 {
		t.Fatalf("CA environment: exit %d, %v", code, err)
	}
}

// The API server accepts the pod with its requests and limits, and the
// container reads the limits from its own cgroup.
func TestStart_AppliesComputeToThePod(t *testing.T) {
	p := newProbe(t)
	ctx, cancel := context.WithTimeout(t.Context(), probeWait)
	defer cancel()
	check := `test "$(cat /sys/fs/cgroup/memory.max)" = 67108864 &&
test "$(cat /sys/fs/cgroup/cpu.max)" = "50000 100000"`
	handle, err := p.Start(ctx, contract.Job{
		ExecutionID: "compute",
		Image:       probeImage,
		Entrypoint:  []string{"/bin/sh", "-c", check},
		Requests:    compute.Values{CPU: 100, Memory: 32 << 20, Disk: 64 << 20},
		Limits:      compute.Values{CPU: 500, Memory: 64 << 20, Disk: 128 << 20},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	pod, err := p.client.CoreV1().Pods(p.namespace).Get(ctx, podName(p.project, "compute"), metav1.GetOptions{})
	if err != nil {
		t.Fatalf("getting started pod: %v", err)
	}
	resources := pod.Spec.Containers[0].Resources
	for _, amount := range []struct {
		name      string
		got, want string
	}{
		{"requests.cpu", resources.Requests.Cpu().String(), "100m"},
		{"requests.memory", resources.Requests.Memory().String(), "32Mi"},
		{"requests.ephemeral-storage", resources.Requests.StorageEphemeral().String(), "64Mi"},
		{"limits.cpu", resources.Limits.Cpu().String(), "500m"},
		{"limits.memory", resources.Limits.Memory().String(), "64Mi"},
		{"limits.ephemeral-storage", resources.Limits.StorageEphemeral().String(), "128Mi"},
	} {
		if amount.got != amount.want {
			t.Errorf("pod %s = %s, want %s", amount.name, amount.got, amount.want)
		}
	}
	if code, err := p.Watch(ctx, handle); err != nil || code != 0 {
		t.Fatalf("cgroup check exited %d (%v); want memory.max 64Mi and cpu.max 50000 100000", code, err)
	}
}

// The API server accepts a pod carrying the default and tag settings, and the
// container runs with them: as user 10001, without capabilities, with the tag's
// volume mounted and writable.
func TestStart_AppliesPodSettingsOnTheCluster(t *testing.T) {
	p := newProbe(t)
	var parsed settings
	if err := yaml.Unmarshal([]byte(`
pod:
  spec:
    securityContext:
      runAsNonRoot: true
      runAsUser: 10001
      runAsGroup: 10001
      fsGroup: 10001
      seccompProfile: {type: RuntimeDefault}
  container:
    securityContext:
      allowPrivilegeEscalation: false
      capabilities: {drop: [ALL]}
tags:
  cache:
    pod:
      spec:
        volumes: [{name: cache, emptyDir: {}}]
      container:
        volumeMounts: [{name: cache, mountPath: /cache}]
`), &parsed); err != nil {
		t.Fatal(err)
	}
	overlays, err := compileOverlays(parsed.Pod, parsed.Tags)
	if err != nil {
		t.Fatal(err)
	}
	p.config.overlays = overlays
	ctx, cancel := context.WithTimeout(t.Context(), probeWait)
	defer cancel()
	check := `test "$(id -u)" = 10001 && test "$(id -g)" = 10001 &&
grep -q '^CapEff:[[:space:]]*0000000000000000$' /proc/self/status &&
touch /cache/written`
	handle, err := p.Start(ctx, contract.Job{
		ExecutionID: "settings",
		Image:       probeImage,
		Entrypoint:  []string{"/bin/sh", "-c", check},
		RunnerTags:  []string{"cache"},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if code, err := p.Watch(ctx, handle); err != nil || code != 0 {
		t.Fatalf("pod settings check exited %d (%v); want uid and gid 10001, no capabilities and a writable /cache", code, err)
	}
}
