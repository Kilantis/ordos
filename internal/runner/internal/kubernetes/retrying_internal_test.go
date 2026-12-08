package kubernetes

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8stesting "k8s.io/client-go/testing"
)

// Pin the retry policy independently of the production constant.
const expectedRetryAttempts = 5

func TestWithRetries_TransientFailureRecovers(t *testing.T) {
	cluster := newTestCluster(t)
	requests := failInitialLists(t, cluster, 1)

	if _, err := cluster.ListContainers(t.Context()); err != nil {
		t.Fatalf("ListContainers after one transient failure: %v", err)
	}

	if got := requests.Load(); got != 2 {
		t.Errorf("list requests = %d, want 2 (initial failure and successful retry)", got)
	}
}

func TestWithRetries_AttemptLimit(t *testing.T) {
	cluster := newTestCluster(t)
	requests := failInitialLists(t, cluster, expectedRetryAttempts+1)

	if got, err := cluster.ListContainers(t.Context()); err == nil {
		t.Fatalf("ListContainers succeeded despite repeated failures: %v", got)
	}

	if got := requests.Load(); got != expectedRetryAttempts {
		t.Errorf("list requests = %d, want retry limit %d", got, expectedRetryAttempts)
	}
}

// Skip retries whose delay cannot fit in the configured budget.
func TestWithRetries_InsufficientRetryBudget(t *testing.T) {
	calls := 0
	_, err := withRetries(t.Context(), firstRetryWait, func(context.Context) (int, error) {
		calls++
		return 0, errors.New("runtime unavailable")
	})
	if err == nil || calls != 1 {
		t.Fatalf("calls=%d error=%v, want one failed call", calls, err)
	}
}

func TestWithRetries_CancellationSkipsRetryDelay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		began := time.Now()
		calls := 0
		_, err := withRetries(ctx, runtimeRetryBudget, func(context.Context) (int, error) {
			calls++
			cancel()
			return 0, errors.New("runtime unavailable")
		})
		if err == nil || calls != 1 || time.Since(began) != 0 {
			t.Fatalf("calls=%d elapsed=%s error=%v", calls, time.Since(began), err)
		}
	})
}

// failInitialLists rejects the first count pod lists and counts all requests.
func failInitialLists(t *testing.T, cluster *cluster, count int) *atomic.Int64 {
	t.Helper()
	var requests atomic.Int64
	cluster.client.PrependReactor("list", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
		if requests.Add(1) <= int64(count) {
			return true, nil, errors.New("the apiserver is going down")
		}
		return false, nil, nil
	})
	return &requests
}

// AlreadyExists lets Start inspect the existing pod without retrying create.
func TestWithRetries_CreateAlreadyExistsNotRetried(t *testing.T) {
	var creates atomic.Int64
	name := podName(testProjectID, testJob().ExecutionID)
	refused := statusErrorResponse(http.StatusConflict, metav1.StatusReasonAlreadyExists, `pods "`+name+`" already exists`)
	gone := statusErrorResponse(http.StatusNotFound, metav1.StatusReasonNotFound, `pods "`+name+`" not found`)
	runner := runnerWithTransport(t, func(request *http.Request) (*http.Response, error) {
		if request.Method == http.MethodPost {
			creates.Add(1)
			return refused(request)
		}
		return gone(request)
	})

	_, _ = runner.Start(t.Context(), testJob())

	if requests := creates.Load(); requests != 1 {
		t.Errorf("create requests = %d, want 1 after AlreadyExists", requests)
	}
}

// Invalid requests and missing resources cannot recover without changing input.
func TestWithRetries_PermanentFailureNotRetried(t *testing.T) {
	cases := []struct {
		name    string
		code    int32
		reason  metav1.StatusReason
		message string
	}{
		{
			name:    "missing namespace",
			code:    http.StatusNotFound,
			reason:  metav1.StatusReasonNotFound,
			message: `namespaces "` + testNamespace + `" not found`,
		},
		{
			name:    "invalid pod",
			code:    http.StatusUnprocessableEntity,
			reason:  metav1.StatusReasonInvalid,
			message: "Pod is invalid: spec.containers[0].resources.limits[memory]: Invalid value",
		},
		{
			name:    "bad request",
			code:    http.StatusBadRequest,
			reason:  metav1.StatusReasonBadRequest,
			message: "the body of the request was in a form the apiserver does not take",
		},
		{
			name:    "method not allowed",
			code:    http.StatusMethodNotAllowed,
			reason:  metav1.StatusReasonMethodNotAllowed,
			message: "the server does not allow this method on the requested resource",
		},
		{
			name:    "unsupported media type",
			code:    http.StatusUnsupportedMediaType,
			reason:  metav1.StatusReasonUnsupportedMediaType,
			message: "the body of the request was in a content type the apiserver does not read",
		},
		{
			name:    "request too large",
			code:    http.StatusRequestEntityTooLarge,
			reason:  metav1.StatusReasonRequestEntityTooLarge,
			message: "Request entity too large: limit is 3145728",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var creates atomic.Int64
			refused := statusErrorResponse(c.code, c.reason, c.message)
			runner := runnerWithTransport(t, func(request *http.Request) (*http.Response, error) {
				if strings.Contains(request.URL.Path, "/secrets/") {
					return statusErrorResponse(http.StatusNotFound, metav1.StatusReasonNotFound, "no pull secret")(request)
				}
				if strings.Contains(request.URL.Path, "/configmaps/") {
					return statusErrorResponse(http.StatusNotFound, metav1.StatusReasonNotFound, "no trusted CA")(request)
				}
				if request.Method == http.MethodPost {
					creates.Add(1)
				}
				return refused(request)
			})

			_, err := runner.Start(t.Context(), testJob())

			if err == nil {
				t.Fatalf("%s: Start succeeded despite permanent failure", c.name)
			}
			if requests := creates.Load(); requests != 1 {
				t.Errorf("%s: create requests = %d, want 1", c.name, requests)
			}
		})
	}
}

// Retry transient reasons. Forbidden is ambiguous: quota exhaustion and denied
// permissions share a reason, and classification avoids parsing message text.
func TestWithRetries_TransientReasonRetried(t *testing.T) {
	cases := []struct {
		name    string
		code    int32
		reason  metav1.StatusReason
		message string
	}{
		{
			name:    "quota exceeded",
			code:    http.StatusForbidden,
			reason:  metav1.StatusReasonForbidden,
			message: `exceeded quota: compute, requested: cpu=1, used: cpu=8, limited: cpu=8`,
		},
		{
			name:    "rate limited",
			code:    http.StatusTooManyRequests,
			reason:  metav1.StatusReasonTooManyRequests,
			message: "the request has been refused because it came too fast",
		},
		{
			name:    "conflict",
			code:    http.StatusConflict,
			reason:  metav1.StatusReasonConflict,
			message: "the object has been modified; please apply your changes to the latest version",
		},
		{
			name:    "internal server error",
			code:    http.StatusInternalServerError,
			reason:  metav1.StatusReasonInternalError,
			message: "failed calling webhook: connection refused",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var creates atomic.Int64
			refused := statusErrorResponse(c.code, c.reason, c.message)
			runner := runnerWithTransport(t, func(request *http.Request) (*http.Response, error) {
				if request.Method == http.MethodPost {
					creates.Add(1)
				}
				return refused(request)
			})

			if _, err := withRetries(t.Context(), oneRetryBudget, func(ctx context.Context) (any, error) {
				return runner.config.client.CoreV1().Pods(testNamespace).Create(ctx, podFor(testJob(), testNamespace, testProjectID, ""), metav1.CreateOptions{})
			}); err == nil {
				t.Fatalf("%s: Start succeeded despite repeated failures", c.name)
			}

			if requests := creates.Load(); requests != 2 {
				t.Errorf("%s: create requests = %d, want 2 within retry budget", c.name, requests)
			}
		})
	}
}

// Allow the first retry delay but not the doubled delay after it, keeping these
// classification tests shorter than the full five-attempt sequence.
const oneRetryBudget = 2 * firstRetryWait
