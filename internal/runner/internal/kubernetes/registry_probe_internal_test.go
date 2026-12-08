//go:build integration && ordosprobe

// Live probes for image-pull credentials. They require a cluster, like the
// other probes in this package:
//
//	trap './tools/kube.sh down' EXIT; kubeconfig="$(./tools/kube.sh up)"; ORDOS_PROBE_KUBECONFIG="$kubeconfig" go test -tags 'integration,ordosprobe' -count=1 ./internal/runner/internal/kubernetes/
//
// The credentials name a registry the probe image does not come from, so the
// pull stays anonymous while the secret still has to carry them.

package kubernetes

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"code.kilantis.com/ordos/internal/runner/internal/contract"
)

// dockerConfigOf decodes the credentials a pull secret carries.
func dockerConfigOf(t *testing.T, secret *corev1.Secret) map[string]struct{ Username, Password string } {
	t.Helper()
	var document struct {
		Auths map[string]struct{ Username, Password string } `json:"auths"`
	}
	if secret.Type != corev1.SecretTypeDockerConfigJson {
		t.Fatalf("pull secret type = %s, want %s", secret.Type, corev1.SecretTypeDockerConfigJson)
	}
	if err := json.Unmarshal(secret.Data[corev1.DockerConfigJsonKey], &document); err != nil {
		t.Fatalf("decoding the pull secret: %v", err)
	}
	return document.Auths
}

// A launch publishes the configured credentials where the kubelet reads them,
// and the pod points at them. Credentials must not appear in the pod itself.
func TestStart_PublishesConfiguredRegistryCredentials(t *testing.T) {
	project := newProbe(t)
	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	secrets := project.client.CoreV1().Secrets(project.namespace)
	name := pullSecretName(project.project)
	t.Cleanup(func() {
		cleanupContext, stop := context.WithTimeout(context.Background(), probeWait)
		defer stop()
		if err := secrets.Delete(cleanupContext, name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			t.Errorf("deleting the probe pull secret: %v", err)
		}
	})

	job := contract.Job{
		ExecutionID: "credentialed",
		Image:       probeImage,
		Entrypoint:  exits(0),
		Registries:  []contract.Registry{{Host: "registry.example", Username: "team", Password: "first-token"}},
	}
	if _, err := project.Start(ctx, job); err != nil {
		t.Fatalf("starting a job with credentials: %v", err)
	}

	secret, err := secrets.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("reading the pull secret the launch should have published: %v", err)
	}
	auths := dockerConfigOf(t, secret)
	if entry, found := auths["registry.example"]; !found || entry.Username != "team" || entry.Password != "first-token" {
		t.Fatalf("pull secret entries = %v, want the configured credential", auths)
	}

	pod, err := project.client.CoreV1().Pods(project.namespace).Get(ctx, podName(project.project, job.ExecutionID), metav1.GetOptions{})
	if err != nil {
		t.Fatalf("reading the pod: %v", err)
	}
	if len(pod.Spec.ImagePullSecrets) != 1 || pod.Spec.ImagePullSecrets[0].Name != name {
		t.Errorf("pod pull secrets = %v, want a reference to %s", pod.Spec.ImagePullSecrets, name)
	}
	specification, err := json.Marshal(pod.Spec)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(specification), "first-token") {
		t.Error("the pod specification discloses a registry password")
	}
	// The kubelet reads the secret to pull the image. The job must not: it is
	// mounted nowhere, and the container has no cluster identity to read it
	// with, so a job cannot recover the credential that fetched its own image.
	for _, volume := range pod.Spec.Volumes {
		if volume.Secret != nil && volume.Secret.SecretName == name {
			t.Error("the pull secret is mounted into the job")
		}
	}
	for _, container := range pod.Spec.Containers {
		for _, variable := range container.Env {
			if strings.Contains(variable.Value, "first-token") {
				t.Errorf("the job environment carries the registry password in %s", variable.Name)
			}
			if variable.ValueFrom != nil && variable.ValueFrom.SecretKeyRef != nil {
				t.Errorf("the job environment reads secret %s", variable.ValueFrom.SecretKeyRef.Name)
			}
		}
		if len(container.VolumeMounts) != 0 {
			t.Errorf("the job mounts %d volumes, want none", len(container.VolumeMounts))
		}
	}
	if pod.Spec.AutomountServiceAccountToken == nil || *pod.Spec.AutomountServiceAccountToken {
		t.Error("the job carries a service account token and could read the secret itself")
	}
}

// The secret holds exactly what ordos has configured: a rotated password
// reaches the cluster, and a credential removed from ordos disappears
// from it rather than lingering.
func TestStart_RotatesAndRemovesRegistryCredentials(t *testing.T) {
	project := newProbe(t)
	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	secrets := project.client.CoreV1().Secrets(project.namespace)
	name := pullSecretName(project.project)
	t.Cleanup(func() {
		cleanupContext, stop := context.WithTimeout(context.Background(), probeWait)
		defer stop()
		if err := secrets.Delete(cleanupContext, name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			t.Errorf("deleting the probe pull secret: %v", err)
		}
	})

	first := contract.Job{ExecutionID: "before-rotation", Image: probeImage, Entrypoint: exits(0),
		Registries: []contract.Registry{
			{Host: "registry.example", Username: "team", Password: "first-token"},
			{Host: "mirror.example", Username: "team", Password: "mirror-token"},
		}}
	if _, err := project.Start(ctx, first); err != nil {
		t.Fatalf("starting the first job: %v", err)
	}

	second := contract.Job{ExecutionID: "after-rotation", Image: probeImage, Entrypoint: exits(0),
		Registries: []contract.Registry{{Host: "registry.example", Username: "team", Password: "second-token"}}}
	if _, err := project.Start(ctx, second); err != nil {
		t.Fatalf("starting the second job: %v", err)
	}

	secret, err := secrets.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("reading the pull secret: %v", err)
	}
	auths := dockerConfigOf(t, secret)
	if entry := auths["registry.example"]; entry.Password != "second-token" {
		t.Errorf("rotated credential = %q, want the current password", entry.Password)
	}
	if _, found := auths["mirror.example"]; found {
		t.Error("a credential removed from ordos is still in the cluster")
	}
	if _, err := project.Start(ctx, contract.Job{ExecutionID: "after-removal", Image: probeImage, Entrypoint: exits(0)}); err != nil {
		t.Fatalf("starting after removing the last credential: %v", err)
	}
	secret, err = secrets.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(dockerConfigOf(t, secret)) != 0 {
		t.Error("the last credential remains in the cluster")
	}

}

// A job without credentials neither creates a secret nor references one, so an
// installation that pulls anonymously needs no permission on secrets.
func TestStart_WithoutCredentialsPublishesNoSecret(t *testing.T) {
	project := newProbe(t)
	ctx, done := context.WithTimeout(context.Background(), probeWait)
	defer done()
	if _, err := project.Start(ctx, contract.Job{ExecutionID: "anonymous", Image: probeImage, Entrypoint: exits(0)}); err != nil {
		t.Fatalf("starting a job without credentials: %v", err)
	}
	_, err := project.client.CoreV1().Secrets(project.namespace).Get(ctx, pullSecretName(project.project), metav1.GetOptions{})
	if !apierrors.IsNotFound(err) {
		t.Errorf("pull secret without configured credentials: got %v, want not found", err)
	}
	pod, err := project.client.CoreV1().Pods(project.namespace).Get(ctx, podName(project.project, "anonymous"), metav1.GetOptions{})
	if err != nil {
		t.Fatalf("reading the pod: %v", err)
	}
	if len(pod.Spec.ImagePullSecrets) != 0 {
		t.Errorf("pod pull secrets = %v, want none", pod.Spec.ImagePullSecrets)
	}
}
