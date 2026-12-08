package docker

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// Pin the retry policy independently of the production constant.
const expectedAttempts = 5

func TestWithRetries_TransientFailureRecovers(t *testing.T) {
	runner, daemon := newTestRunner(t)
	daemon.list = failInitialRequests(1, answers(http.StatusOK, []container.Summary{}))

	if _, err := runner.ListContainers(t.Context()); err != nil {
		t.Fatalf("ListContainers after transient failure: %v", err)
	}

	if requests := len(daemon.sent(listing)); requests != 2 {
		t.Errorf("requests = %d, want 2 including retry", requests)
	}
}

func TestWithRetries_AttemptLimit(t *testing.T) {
	runner, daemon := newTestRunner(t)
	daemon.list = answers(http.StatusInternalServerError, errorBody("no such image store"))

	if containers, err := runner.ListContainers(t.Context()); err == nil {
		t.Fatalf("persistent daemon failure returned containers %v without error", containers)
	}

	if requests := len(daemon.sent(listing)); requests != expectedAttempts {
		t.Errorf("requests = %d, want attempt limit %d", requests, expectedAttempts)
	}
}

// No retry begins when the configured budget cannot accommodate its delay.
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

// failInitialRequests returns HTTP 500 for count requests, then uses handler.
func failInitialRequests(count int, handler http.HandlerFunc) http.HandlerFunc {
	var requests atomic.Int64
	return func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) <= int64(count) {
			answers(http.StatusInternalServerError, errorBody("daemon unavailable"))(w, r)
			return
		}
		handler(w, r)
	}
}

// A name conflict lets Start inspect the existing container immediately; retrying
// create would only delay that recovery path.
func TestWithRetries_CreateConflictNotRetried(t *testing.T) {
	runner, daemon := newTestRunner(t)
	daemon.create = answers(http.StatusConflict,
		errorBody(`Conflict. The container name "/`+containerName(testProjectID, testJob().ExecutionID)+`" is already in use`))

	_, _ = runner.Start(t.Context(), testJob())

	if requests := len(daemon.sent(creating)); requests != 1 {
		t.Errorf("create requests after name conflict = %d, want 1", requests)
	}
}

// Invalid requests and missing images are permanent failures. A registry error
// embedded in a successful pull response must receive the same classification
// as an HTTP error carrying that status.
func TestWithRetries_PermanentFailureNotRetried(t *testing.T) {
	cases := []struct {
		name             string
		route            string
		configureFailure func(*daemon)
	}{
		{
			name:  "invalid resource limit",
			route: creating,
			configureFailure: func(d *daemon) {
				d.create = answers(http.StatusBadRequest, errorBody("Minimum memory limit allowed is 6MB"))
			},
		},
		{
			name:  "missing image HTTP response",
			route: pulling,
			configureFailure: func(d *daemon) {
				d.image = answers(http.StatusNotFound, errorBody("no such image"))
				d.pull = answers(http.StatusNotFound, errorBody("pull access denied for "+jobImage))
			},
		},
		{
			name:  "missing image in progress stream",
			route: pulling,
			configureFailure: func(d *daemon) {
				d.image = answers(http.StatusNotFound, errorBody("no such image"))
				d.pull = pullErrorStream(http.StatusNotFound, "manifest for "+jobImage+" not found")
			},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			runner, daemon := newTestRunner(t)
			c.configureFailure(daemon)

			_, err := runner.Start(t.Context(), testJob())

			if err == nil {
				t.Fatal("permanent failure returned no error")
			}
			if requests := len(daemon.sent(c.route)); requests != 1 {
				t.Errorf("requests after permanent failure = %d, want 1", requests)
			}
		})
	}
}

// pullErrorStream embeds a registry error in an HTTP 200 pull response.
func pullErrorStream(code int, message string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprintf(w, `{"errorDetail":{"code":%d,"message":%q},"error":%q}`+"\n", code, message, message)
	}
}

// Server failures, throttling and unclassified statuses are retryable. Forbidden
// is ambiguous: credential renewal and permanent authorization denial can share
// the same status, and classification deliberately avoids parsing messages.
func TestWithRetries_TransientStatusRetried(t *testing.T) {
	cases := []struct {
		name   string
		status int
	}{
		{name: "internal server error", status: http.StatusInternalServerError},
		{name: "rate limited", status: http.StatusTooManyRequests},
		{name: "bad gateway", status: http.StatusBadGateway},
		{name: "forbidden", status: http.StatusForbidden},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			runner, daemon := newTestRunner(t)
			daemon.list = answers(c.status, errorBody("daemon unavailable"))

			if containers, err := withRetries(t.Context(), singleRetryBudget, func(ctx context.Context) (any, error) {
				_, err := runner.daemon.ContainerList(ctx, client.ContainerListOptions{})
				return nil, err
			}); err == nil {
				t.Fatalf("failed listing returned containers %v without error", containers)
			}

			if requests := len(daemon.sent(listing)); requests != 2 {
				t.Errorf("requests = %d, want 2 within retry budget", requests)
			}
		})
	}
}

// This budget allows the first retry delay but not the doubled delay after it,
// keeping retry-classification tests shorter than the full five-attempt sequence.
const singleRetryBudget = 2 * firstRetryWait
