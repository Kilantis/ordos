package docker

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Health checks use only the daemon ping endpoint and create no containers.
func TestCheckHealth_PingsDaemon(t *testing.T) {
	var requests []string
	daemon := newHandlerRunner(t, func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.Path)
		w.Header().Set("Api-Version", "1.51")
		w.WriteHeader(http.StatusOK)
	})

	if err := daemon.CheckHealth(t.Context()); err != nil {
		t.Fatalf("CheckHealth: %v", err)
	}

	if len(requests) != 1 || !strings.HasSuffix(requests[0], "/_ping") {
		t.Errorf("requests = %q, want one daemon ping", requests)
	}
}

// Include the configured socket in operator diagnostics.
func TestCheckHealth_FailureNamesSocket(t *testing.T) {
	daemon := newHandlerRunner(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})

	err := daemon.CheckHealth(t.Context())

	if err == nil {
		t.Fatal("failed ping returned no error")
	}
	if !strings.Contains(err.Error(), daemon.socket) {
		t.Errorf("error = %v, want socket %s", err, daemon.socket)
	}
}

func TestCheckHealth_CancelsInflightRequest(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	// Cancel after the handler receives the request to exercise in-flight I/O.
	reached := make(chan struct{})
	daemon := newHandlerRunner(t, func(_ http.ResponseWriter, r *http.Request) {
		close(reached)
		<-r.Context().Done()
	})

	// Bound the test's wait so a cancellation regression reports a local failure.
	result := make(chan error, 1)
	go func() {
		<-reached
		stop()
	}()
	go func() { result <- daemon.CheckHealth(ctx) }()

	select {
	case err := <-result:
		if err == nil {
			t.Error("cancelled ping returned no error")
		}
	case <-time.After(healthTimeout):
		t.Errorf("CheckHealth did not return within %s of cancellation", healthTimeout)
	}
}

// Bound asynchronous test operations while allowing scheduling delays under load.
const healthTimeout = 30 * time.Second

// newHandlerRunner constructs a runner directly so setup makes no daemon requests.
func newHandlerRunner(t *testing.T, handler http.HandlerFunc) *Docker {
	t.Helper()
	return &Docker{log: slog.New(slog.DiscardHandler), daemon: newPipeClient(t, handler), socket: testSocket}
}
