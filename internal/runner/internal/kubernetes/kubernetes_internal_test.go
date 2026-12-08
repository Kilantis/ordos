package kubernetes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"code.kilantis.com/ordos/internal/runner/internal/contract"
)

// Validate before conversion to seconds, which could hide subsecond negatives.
func TestStop_NegativeGrace(t *testing.T) {
	for _, grace := range []time.Duration{-time.Second, -30 * time.Second, -time.Millisecond, -900 * time.Millisecond} {
		want := "stopping pod jobs/ordos-build on : grace period must be nonnegative, got " + grace.String()

		err := (&Cluster{}).Stop(t.Context(), contract.Handle("jobs/ordos-build"), grace)

		if err == nil {
			t.Errorf("Stop accepted negative grace %s, want %q", grace, want)
		} else if err.Error() != want {
			t.Errorf("Stop with grace %s: %v, want %q", grace, err, want)
		}
	}
}

// Required-field errors precede cluster access and identify the invalid field
// as a CreateError. The entrypoint is required to bootstrap the worker.
func TestStart_MissingRequiredFields(t *testing.T) {
	cases := []struct {
		name string
		job  contract.Job
		want string
	}{
		{
			name: "missing name",
			job:  contract.Job{Image: jobImage, Entrypoint: []string{"sh", "-c", "..."}},
			want: "starting job: field executionID: execution identifier is required",
		},
		{
			name: "missing image",
			job:  contract.Job{ExecutionID: "build", Entrypoint: []string{"sh", "-c", "..."}},
			want: "starting job build: field image: container image is required",
		},
		{
			name: "missing entrypoint",
			job:  contract.Job{ExecutionID: "build", Image: jobImage},
			want: "starting job build: field entrypoint: command is required",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := (&Cluster{}).Start(t.Context(), c.job)

			if err == nil {
				t.Fatalf("Start with %s returned %v, want error %q", c.name, got, c.want)
			}
			if err.Error() != c.want {
				t.Errorf("%s: %v, want %q", c.name, err, c.want)
			}
			if kind := contract.FailureOf(err); kind != contract.CreateError {
				t.Errorf("%s: failure kind = %s, want %s", c.name, kind, contract.CreateError)
			}
		})
	}
}

func TestDial_ContextRequiresKubeconfig(t *testing.T) {
	const want = "field context: staging requires an explicit kubeconfig file"

	_, _, _, err := dial([]byte("context: staging\n"))

	if err == nil {
		t.Fatal("dial accepted context without kubeconfig")
	}
	if err.Error() != want {
		t.Errorf("dial error = %v, want %q", err, want)
	}
}

// Pin the message limit independently of the production constant.
const expectedDiagnosticLimit = 250

// A message large enough to exercise truncation.
const oversizedDiagnosticLength = 4096

// Health, listing and stop errors remain unclassified but are bounded before
// reaching reconciliation logs and run records.
func TestCluster_NonJobErrorsBoundedAndUnclassified(t *testing.T) {
	cluster := runnerWithTransport(t, oversizedErrorResponses(t))
	handle := contract.Handle(testNamespace + "/" + podName(testProjectID, testJob().ExecutionID))

	for _, c := range []struct {
		name string
		call func(context.Context) error
	}{
		{"health", cluster.CheckHealth},
		{"list",
			func(ctx context.Context) error { _, err := cluster.ListContainers(ctx); return err }},
		{"stop",
			func(ctx context.Context) error { return cluster.Stop(ctx, handle, time.Second) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := c.call(t.Context())

			if err == nil {
				t.Fatalf("%s succeeded despite API failure", c.name)
			}
			if got := contract.FailureOf(err); got != contract.CreateError {
				t.Errorf("%s: failure kind = %s, want unclassified default %s",
					c.name, got, contract.CreateError)
			}
			if got := len(err.Error()); got > expectedDiagnosticLimit {
				t.Errorf("%s: diagnostic length = %d, want at most %d",
					c.name, got, expectedDiagnosticLimit)
			}
		})
	}
}

// oversizedErrorResponses permits the ownership read before Stop and returns oversized
// error messages for all other requests.
func oversizedErrorResponses(t *testing.T) roundTrip {
	t.Helper()
	pod := withOwnership(runs(aPod()))
	pod.Name = podName(testProjectID, testJob().ExecutionID)
	body, err := json.Marshal(pod)
	if err != nil {
		t.Fatalf("encoding ownership lookup response: %v", err)
	}
	refused := statusErrorResponse(http.StatusInternalServerError, metav1.StatusReasonInternalError, strings.Repeat("x", oversizedDiagnosticLength))
	return func(request *http.Request) (*http.Response, error) {
		if request.Method == http.MethodGet && strings.HasSuffix(request.URL.Path, "/pods/"+pod.Name) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(bytes.NewReader(body)),
				Request:    request,
			}, nil
		}
		return refused(request)
	}
}

// Reject unknown tags before creating pods or secrets.
func TestStart_UnknownRunnerTagRefused(t *testing.T) {
	job := contract.Job{ExecutionID: "build", Image: jobImage, Entrypoint: []string{"sh", "-c", "..."}, RunnerTags: []string{"claude"}}
	const want = `starting job build: field runnerTags: tag "claude" is not configured for Kubernetes`

	got, err := (&Cluster{}).Start(t.Context(), job)

	if err == nil {
		t.Fatalf("Start with an unknown tag returned %v, want error %q", got, want)
	}
	if err.Error() != want {
		t.Errorf("error = %v, want %q", err, want)
	}
	if kind := contract.FailureOf(err); kind != contract.ConfigurationError {
		t.Errorf("failure kind = %s, want %s", kind, contract.ConfigurationError)
	}
	if errors.Is(err, contract.ErrRuntimeDown) {
		t.Error("an unknown runner tag reported as a transient runtime failure")
	}
}

func TestStart_EmptyRunnerTagsStart(t *testing.T) {
	cluster := newTestCluster(t)
	job := testJob()
	job.RunnerTags = []string{}

	starting := cluster.starts(t, t.Context(), job)
	cluster.watchBegan(t)
	cluster.moves(t, runs(onePodOf(t, cluster)))

	if got := awaitResult(t, starting, "starting the job build"); got.err != nil {
		t.Fatalf("Start: %v", got.err)
	}
}

// Settings permit uppercase letters for Docker, but Kubernetes resource names
// require lowercase. Refuse before kubeconfig or in-cluster credential loading.
func TestNew_RejectsInvalidProjectNameBeforeClusterSetup(t *testing.T) {
	for _, project := range []string{"Acme", "ABCDEF", "", "a/b"} {
		t.Run(project, func(t *testing.T) {
			cluster, err := New(nil, project, time.Minute, nil)
			if cluster != nil || err == nil || !strings.Contains(err.Error(), "field project-id:") {
				t.Fatalf("invalid project: cluster=%v error=%v", cluster, err)
			}
		})
	}
}
