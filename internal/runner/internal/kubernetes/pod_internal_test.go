package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"

	"code.kilantis.com/ordos/internal/compute"
	"code.kilantis.com/ordos/internal/runner/internal/contract"
)

// An execution identifier beginning with a digit; other cases cover arbitrary
// job names that need sanitization or truncation.
const digitLeadingJobName = "7q3n8fk2wr5tzb9jv6hxc4m0ds"

// Both ownership labels are required. A missing pod is returned as absent so
// callers can apply their own Watch or Stop semantics.
func TestOurPod_OwnershipAndMissingPod(t *testing.T) {
	cases := []struct {
		name      string
		pod       *corev1.Pod
		getError  error
		found     bool
		wantError string
	}{
		{
			name: "owned pod",
			pod: &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "ordos-build-0f1e2d",
				Labels: map[string]string{jobLabel: "build", projectLabel: testProjectID}}},
			found: true,
		},
		{
			name:      "missing ownership labels",
			pod:       &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "ordos-build-0f1e2d"}},
			wantError: jobLabel,
		},
		{
			name: "different project",
			pod: &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "ordos-build-0f1e2d",
				Labels: map[string]string{jobLabel: "build", projectLabel: "rouen"}}},
			wantError: projectLabel + "=rouen",
		},
		{
			name:     "missing pod",
			getError: apierrors.NewNotFound(corev1.Resource("pods"), "ordos-build-0f1e2d"),
		},
		{
			name:      "connection failure",
			getError:  errors.New("connection refused"),
			wantError: "connection refused",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, found, err := ourPod(t.Context(), podGetterStub{pod: tc.pod, err: tc.getError}, noRetryBudget, "ordos-build-0f1e2d", testProjectID)

			if found != tc.found {
				t.Errorf("owned pod found = %t, want %t", found, tc.found)
			}
			if tc.wantError == "" {
				if err != nil {
					t.Fatalf("getting pod: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("pod lookup error = %v, want substring %q", err, tc.wantError)
			}
			if found && got != tc.pod {
				t.Errorf("pod lookup returned %v, want original pod %v", got, tc.pod)
			}
		})
	}
}

// Handles retain namespace and pod identity across runner restarts.
func TestSplitHandle_NamespaceAndPodRequired(t *testing.T) {
	cases := []struct {
		name      string
		id        string
		namespace string
		pod       string
	}{
		{name: "namespace and pod", id: "default/ordos-build-0f1e2d", namespace: "default", pod: "ordos-build-0f1e2d"},
		{name: "missing separator", id: "ordos-build-0f1e2d"},
		{name: "empty namespace", id: "/ordos-build-0f1e2d"},
		{name: "empty pod name", id: "default/"},
		{name: "empty handle", id: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			namespace, pod, err := splitHandle(tc.id)

			if tc.namespace == "" {
				want := fmt.Sprintf("invalid pod handle %q: expected namespace/pod", tc.id)
				if err == nil {
					t.Fatalf("splitHandle(%q) = (%q, %q, nil), want error %q", tc.id, namespace, pod, want)
				}
				if err.Error() != want {
					t.Errorf("splitHandle(%q) error = %v, want %q", tc.id, err, want)
				}
				return
			}
			if err != nil {
				t.Fatalf("splitHandle(%q): %v", tc.id, err)
			}
			if namespace != tc.namespace || pod != tc.pod {
				t.Errorf("splitHandle(%q) = (%q, %q), want (%q, %q)", tc.id, namespace, pod, tc.namespace, tc.pod)
			}
		})
	}
}

// The driver's label format also fits inside its generated pod names. Use a
// fallback when sanitization removes the entire input.
func TestLabelValue_Sanitization(t *testing.T) {
	cases := []struct {
		name string
		job  string
		want string
	}{
		{name: "valid label", job: "build", want: "build"},
		{name: "uppercase", job: "Build-Site", want: "build-site"},
		{name: "invalid characters", job: "test:unit 2", want: "test-unit-2"},
		{name: "truncation", job: strings.Repeat("a", 60), want: strings.Repeat("a", maxNameBytes)},
		{name: "trailing hyphen after truncation", job: strings.Repeat("a", maxNameBytes-1) + "-cut-here", want: strings.Repeat("a", maxNameBytes-1)},
		{name: "punctuation only", job: "///", want: "job"},
		{name: "empty name", job: "", want: "job"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := labelValue(tc.job); got != tc.want {
				t.Errorf("%s: job %q label = %q, want %q", tc.name, tc.job, got, tc.want)
			}
		})
	}
}

// Omit unspecified amounts so namespace admission defaults can apply.
func TestResources_UnitsAndOmittedAmounts(t *testing.T) {
	cases := []struct {
		name                   string
		req                    contract.Job
		wantRequests, wantLims map[corev1.ResourceName]string
	}{
		{
			name: "all requests and limits",
			req: contract.Job{
				Requests: compute.Values{CPU: 250, Memory: 268435456, Disk: 1073741824},
				Limits:   compute.Values{CPU: 1500, Memory: 536870912, Disk: 2147483648},
			},
			wantRequests: map[corev1.ResourceName]string{
				corev1.ResourceCPU:              "250m",
				corev1.ResourceMemory:           "256Mi",
				corev1.ResourceEphemeralStorage: "1Gi",
			},
			wantLims: map[corev1.ResourceName]string{
				corev1.ResourceCPU:              "1500m",
				corev1.ResourceMemory:           "512Mi",
				corev1.ResourceEphemeralStorage: "2Gi",
			},
		},
		{
			name:     "memory limit only",
			req:      contract.Job{Limits: compute.Values{Memory: 536870912}},
			wantLims: map[corev1.ResourceName]string{corev1.ResourceMemory: "512Mi"},
		},
		{
			name: "nothing declared",
			req:  contract.Job{},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			requirements := resources(tc.req)
			for _, list := range []struct {
				kind string
				got  corev1.ResourceList
				want map[corev1.ResourceName]string
			}{{"requests", requirements.Requests, tc.wantRequests}, {"limits", requirements.Limits, tc.wantLims}} {
				// Preserve the nil representation when nothing was supplied.
				if list.want == nil && list.got != nil {
					t.Errorf("unspecified %s = %v, want nil", list.kind, list.got)
				}
				got := map[corev1.ResourceName]string{}
				for resource, quantity := range list.got {
					got[resource] = quantity.String()
				}
				if len(list.want) > 0 && !maps.Equal(got, list.want) {
					t.Errorf("%s for %+v = %v, want %v", list.kind, tc.req, got, list.want)
				}
			}
		})
	}
}

func TestEnvironmentOf_SortedByName(t *testing.T) {
	cases := []struct {
		name      string
		variables map[string]string
		want      []corev1.EnvVar
	}{
		{
			name:      "sorted variables",
			variables: map[string]string{"PATH": "/usr/bin", "ORDOS_TOKEN": "a-token", "TZ": "UTC", "ORDOS_RUN": "17", "HOME": "/root", "ORDOS_JOB": "build"},
			want: []corev1.EnvVar{
				{Name: "HOME", Value: "/root"},
				{Name: "ORDOS_JOB", Value: "build"},
				{Name: "ORDOS_RUN", Value: "17"},
				{Name: "ORDOS_TOKEN", Value: "a-token"},
				{Name: "PATH", Value: "/usr/bin"},
				{Name: "TZ", Value: "UTC"},
			},
		},
		{
			name:      "no variables",
			variables: nil,
			want:      nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := environmentOf(tc.variables); !slices.Equal(got, tc.want) {
				t.Errorf("%s: environmentOf(%v) = %v, want %v", tc.name, tc.variables, got, tc.want)
			}
		})
	}
}

// Names combine a project prefix, sanitized job text and an eight-digit hash.
// The driver uses a 63-byte naming policy, stricter than the pod API's subdomain limit.
func TestPodName_Format(t *testing.T) {
	const head = "ordos-" + testProjectID + "-"
	cases := []struct {
		name string
		job  string
		want string
	}{
		{name: "digit-leading identifier", job: digitLeadingJobName, want: head + digitLeadingJobName + "-"},
		{name: "valid name", job: "build", want: head + "build-"},
		{name: "invalid characters", job: "Test:Unit 2", want: head + "test-unit-2-"},
		{name: "truncation", job: strings.Repeat("a", 60), want: head + strings.Repeat("a", maxNameBytes) + "-"},
		{name: "punctuation only", job: "///", want: head + "job-"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := podName(testProjectID, tc.job)

			if len(got) > 63 {
				t.Errorf("%s: pod name for %q = %q (%d bytes), want at most 63 bytes",
					tc.name, tc.job, got, len(got))
			}
			hash, found := strings.CutPrefix(got, tc.want)
			if !found {
				t.Fatalf("pod name for %q = %q, want prefix %q", tc.job, got, tc.want)
			}
			if len(hash) != 8 {
				t.Fatalf("pod name %q has hash suffix %q, want 8 characters", got, hash)
			}
			for _, r := range hash {
				if (r < 'a' || r > 'f') && (r < '0' || r > '9') {
					t.Errorf("pod name %q has non-hexadecimal hash suffix %q", got, hash)
					break
				}
			}
		})
	}
}

// Deterministic names support repeated starts. The hash distinguishes these
// inputs with matching sanitized/truncated prefixes, without guaranteeing that
// all possible names are collision-free.
func TestPodName_DeterministicAndDistinguishesSimilarInputs(t *testing.T) {
	similarNames := []string{
		"Deploy:Site",
		"deploy-site",
		"deploy/site",
		strings.Repeat("a", 51) + "-one",
		strings.Repeat("a", 51) + "-two",
	}

	jobsByPodName := map[string]string{}
	for _, jobName := range similarNames {
		got := podName(testProjectID, jobName)

		if again := podName(testProjectID, jobName); again != got {
			t.Errorf("repeated podName(%q) calls returned %q and %q", jobName, got, again)
		}
		if previous, exists := jobsByPodName[got]; exists {
			t.Errorf("jobs %q and %q produce the same pod name %q", previous, jobName, got)
		}
		jobsByPodName[got] = jobName
	}

	// A fixed value catches process-seeded hashes that repeated calls in one
	// process miss, preserving identity across server restarts.
	const expectedName = "ordos-brest-7q3n8fk2wr5tzb9jv6hxc4m0ds-35a284a4"
	if got := podName(testProjectID, digitLeadingJobName); got != expectedName {
		t.Errorf("podName(%q) = %q, want stable value %q",
			digitLeadingJobName, got, expectedName)
	}
}

// Validate generated values with Kubernetes' own validators for representative
// digit-leading, Unicode, punctuation-only and oversized inputs.
func TestPodName_PassesKubernetesValidation(t *testing.T) {
	names := []string{
		digitLeadingJobName,
		"build",
		"Test:Unit 2",
		"déploie",
		strings.Repeat("a", 60),
		"///",
		"9",
	}

	for _, jobName := range names {
		if problems := validation.IsDNS1123Subdomain(podName(testProjectID, jobName)); len(problems) != 0 {
			t.Errorf("job %q produces invalid pod name %q: %s",
				jobName, podName(testProjectID, jobName), strings.Join(problems, "; "))
		}
		if problems := validation.IsValidLabelValue(labelValue(jobName)); len(problems) != 0 {
			t.Errorf("job %q produces invalid label %s=%q: %s",
				jobName, jobLabel, labelValue(jobName), strings.Join(problems, "; "))
		}
	}
}

// Labels support selection; annotations preserve the original job name.
func TestPodFor_JobLabelAndNameAnnotation(t *testing.T) {
	cases := []struct {
		name  string
		job   string
		label string
	}{
		{name: "valid label", job: "build", label: "build"},
		{name: "sanitized label", job: "Test:Unit 2", label: "test-unit-2"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pod := podFor(contract.Job{ExecutionID: tc.job, Image: jobImage}, "default", testProjectID, "")

			if got := pod.Labels[jobLabel]; got != tc.label {
				t.Errorf("%s: job %q pod label %s = %q, want %q", tc.name, tc.job, jobLabel, got, tc.label)
			}
			if got := pod.Annotations[jobLabel]; got != tc.job {
				t.Errorf("%s: job %q pod annotation %s = %q, want %q", tc.name, tc.job, jobLabel, got, tc.job)
			}
		})
	}
}

// The server owns retries. Disable automatic restart, service-account token
// mounting and service environment injection in worker pods.
func TestPodFor_RestartAndCredentialDefaults(t *testing.T) {
	pod := podFor(contract.Job{ExecutionID: "build", Image: jobImage}, "default", testProjectID, "")

	if got := pod.Spec.RestartPolicy; got != corev1.RestartPolicyNever {
		t.Errorf("restart policy = %q, want %q", got, corev1.RestartPolicyNever)
	}
	for _, setting := range []struct {
		name    string
		enabled *bool
	}{
		{"AutomountServiceAccountToken", pod.Spec.AutomountServiceAccountToken},
		{"EnableServiceLinks", pod.Spec.EnableServiceLinks},
	} {
		if setting.enabled == nil || *setting.enabled {
			t.Errorf("%s = %v, want non-nil false", setting.name, setting.enabled)
		}
	}
}

// podGetterStub supplies a fixed Get response for ownership tests.
type podGetterStub struct {
	corev1client.PodInterface
	pod *corev1.Pod
	err error
}

func (s podGetterStub) Get(_ context.Context, _ string, _ metav1.GetOptions) (*corev1.Pod, error) {
	return s.pod, s.err
}
