package kubernetes

import (
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	corev1 "k8s.io/api/core/v1"

	"code.kilantis.com/ordos/internal/compute"
	"code.kilantis.com/ordos/internal/runner/internal/contract"
)

// clientSettings is a restricted-namespace configuration: a non-root pod
// security context by default, and a tag that adds GPU scheduling and a volume.
const clientSettings = `
namespace: jobs
pod:
  spec:
    securityContext:
      runAsNonRoot: true
      runAsUser: 10001
      runAsGroup: 10001
      fsGroup: 10001
      seccompProfile:
        type: RuntimeDefault
    nodeSelector:
      pool: jobs
  container:
    securityContext:
      allowPrivilegeEscalation: false
      capabilities:
        drop: [ALL]
tags:
  gpu:
    pod:
      spec:
        nodeSelector:
          accelerator: nvidia
        tolerations:
          - key: gpu
            operator: Exists
            effect: NoSchedule
        volumes:
          - name: cache
            emptyDir: {}
      container:
        volumeMounts:
          - name: cache
            mountPath: /cache
`

func overlaysFrom(t *testing.T, text string) overlays {
	t.Helper()
	var parsed settings
	if err := yaml.Unmarshal([]byte(text), &parsed); err != nil {
		t.Fatal(err)
	}
	compiled, err := compileOverlays(parsed.Pod, parsed.Tags)
	if err != nil {
		t.Fatalf("compileOverlays: %v", err)
	}
	return compiled
}

func TestApply_DefaultThenTagSettings(t *testing.T) {
	compiled := overlaysFrom(t, clientSettings)
	job := contract.Job{
		ExecutionID: "build", Image: jobImage, Entrypoint: []string{"sh", "-c", "worker"},
		Environment: map[string]string{"ORDOS_JOB": "build"},
		Limits:      compute.Values{Memory: 128 << 20},
		RunnerTags:  []string{"gpu", "gpu"},
	}
	pod := podFor(job, "jobs", testProjectID, "")
	layers, err := compiled.layers(job.RunnerTags)
	if err != nil {
		t.Fatal(err)
	}
	if err := apply(pod, layers); err != nil {
		t.Fatalf("apply: %v", err)
	}

	security := pod.Spec.SecurityContext
	if security == nil || *security.RunAsUser != 10001 || *security.RunAsGroup != 10001 || *security.FSGroup != 10001 ||
		!*security.RunAsNonRoot || security.SeccompProfile.Type != corev1.SeccompProfileTypeRuntimeDefault {
		t.Errorf("pod security context = %+v", security)
	}
	if want := map[string]string{"pool": "jobs", "accelerator": "nvidia"}; len(pod.Spec.NodeSelector) != 2 ||
		pod.Spec.NodeSelector["pool"] != want["pool"] || pod.Spec.NodeSelector["accelerator"] != want["accelerator"] {
		t.Errorf("node selector = %v, want the default and tag selectors merged: %v", pod.Spec.NodeSelector, want)
	}
	if len(pod.Spec.Tolerations) != 1 || len(pod.Spec.Volumes) != 1 {
		t.Errorf("tolerations %v and volumes %v, want one of each from the tag applied once", pod.Spec.Tolerations, pod.Spec.Volumes)
	}
	container := pod.Spec.Containers[0]
	if container.SecurityContext == nil || *container.SecurityContext.AllowPrivilegeEscalation ||
		!slices.Equal(container.SecurityContext.Capabilities.Drop, []corev1.Capability{"ALL"}) {
		t.Errorf("container security context = %+v", container.SecurityContext)
	}
	if len(container.VolumeMounts) != 1 || container.VolumeMounts[0].MountPath != "/cache" {
		t.Errorf("volume mounts = %v", container.VolumeMounts)
	}
	// The runner's own fields survive the overlays.
	if container.Name != jobContainer || container.Image != jobImage || !slices.Equal(container.Command, job.Entrypoint) ||
		len(container.Env) != 1 || container.Resources.Limits.Memory().String() != "128Mi" ||
		pod.Spec.RestartPolicy != corev1.RestartPolicyNever || *pod.Spec.AutomountServiceAccountToken {
		t.Errorf("runner fields changed: container %+v, spec restart %s", container, pod.Spec.RestartPolicy)
	}
}

func TestApply_UntaggedJobGetsOnlyTheDefault(t *testing.T) {
	compiled := overlaysFrom(t, clientSettings)
	pod := podFor(contract.Job{ExecutionID: "build", Image: jobImage}, "jobs", testProjectID, "")
	layers, err := compiled.layers(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := apply(pod, layers); err != nil {
		t.Fatal(err)
	}
	if pod.Spec.SecurityContext == nil || len(pod.Spec.Tolerations) != 0 || pod.Spec.NodeSelector["accelerator"] != "" {
		t.Errorf("untagged pod = %+v, want the default settings only", pod.Spec)
	}
}

func TestCompileOverlays_RejectsReservedAndUnknownFields(t *testing.T) {
	for _, tc := range []struct{ name, text, want string }{
		{"reserved pod field", "pod:\n  spec:\n    restartPolicy: Always\n", "field pod.spec.restartPolicy: set by the runner"},
		{"reserved pod field with different casing", "pod:\n  spec:\n    restartpolicy: Always\n", "field pod.spec.restartpolicy: set by the runner"},
		{"reserved credentials field with different casing", "pod:\n  spec:\n    automountserviceaccounttoken: true\n", "field pod.spec.automountserviceaccounttoken: set by the runner"},
		{"reserved container field", "tags:\n  gpu:\n    pod:\n      container:\n        image: other\n", "field tags.gpu.pod.container.image: set by the runner"},
		{"compute belongs to jobs", "pod:\n  container:\n    resources: {limits: {cpu: \"1\"}}\n", "field pod.container.resources: set by the runner"},
		{"misspelled field", "pod:\n  spec:\n    securityContxt: {runAsUser: 1}\n", `field pod.spec: json: unknown field "securityContxt"`},
		{"wrong type", "pod:\n  spec:\n    securityContext: {runAsUser: root}\n", "field pod.spec: json: cannot unmarshal"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var parsed settings
			if err := yaml.Unmarshal([]byte(tc.text), &parsed); err != nil {
				t.Fatal(err)
			}
			_, err := compileOverlays(parsed.Pod, parsed.Tags)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("compileOverlays error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestStart_AppliesPodSettings(t *testing.T) {
	cluster := newTestCluster(t)
	cluster.config.overlays = overlaysFrom(t, clientSettings)
	job := testJob()
	job.RunnerTags = []string{"gpu"}

	starting := cluster.starts(t, t.Context(), job)
	cluster.watchBegan(t)
	pod := onePodOf(t, cluster)
	cluster.moves(t, runs(pod))
	if got := awaitResult(t, starting, "starting the job build"); got.err != nil {
		t.Fatalf("Start: %v", got.err)
	}
	if pod.Spec.SecurityContext == nil || *pod.Spec.SecurityContext.RunAsUser != 10001 || pod.Spec.NodeSelector["accelerator"] != "nvidia" {
		t.Errorf("created pod spec = %+v, want the default and gpu settings", pod.Spec)
	}
}
