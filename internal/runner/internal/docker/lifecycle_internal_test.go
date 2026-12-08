package docker

import (
	"io"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"

	"code.kilantis.com/ordos/internal/runner/internal/contract"
)

func TestStart_LostResponseDoesNotRestartCompletedAttempt(t *testing.T) {
	runner, daemon := newTestRunner(t)
	var starts atomic.Int64
	daemon.start = func(w http.ResponseWriter, r *http.Request) {
		if starts.Add(1) == 1 {
			connection, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_ = connection.Close()
			return
		}
		answers(http.StatusNoContent, nil)(w, r)
	}
	daemon.inspect = inspected(container.StateExited, map[string]string{jobLabel: "build", projectLabel: testProjectID})
	handle, err := runner.Start(t.Context(), testJob())
	if err != nil || handle != testContainerID {
		t.Fatalf("Start = %q, %v", handle, err)
	}
	if got := starts.Load(); got != 1 {
		t.Fatalf("completed attempt received %d start requests, want 1", got)
	}
}

func TestDocker_UsesInspectedIDForNamedHandles(t *testing.T) {
	for _, operation := range []string{"watch", "stop"} {
		t.Run(operation, func(t *testing.T) {
			runner, daemon := newTestRunner(t)
			const name = "reassigned-name"
			daemon.containers[name] = true
			daemon.inspect = inspected(container.StateExited, map[string]string{jobLabel: "build", projectLabel: testProjectID})
			var wrongTarget atomic.Bool
			check := func(next http.HandlerFunc) http.HandlerFunc {
				return func(w http.ResponseWriter, r *http.Request) {
					_, id := route(r.URL.Path)
					if id != testContainerID {
						wrongTarget.Store(true)
					}
					next(w, r)
				}
			}
			daemon.wait = check(daemon.wait)
			daemon.stop = check(daemon.stop)
			daemon.remove = check(daemon.remove)
			if operation == "watch" {
				if _, err := runner.Watch(t.Context(), contract.Handle(name)); err != nil {
					t.Fatal(err)
				}
			} else if err := runner.Stop(t.Context(), contract.Handle(name), 0); err != nil {
				t.Fatal(err)
			}
			if wrongTarget.Load() {
				t.Fatal("operation used a mutable name after verifying ownership of its resolved ID")
			}
		})
	}
}

func TestPipeDialerClosesAcceptedConnections(t *testing.T) {
	var connection net.Conn
	t.Run("owner", func(t *testing.T) {
		dial := pipeDialer(t, http.NotFoundHandler())
		var err error
		connection, err = dial(t.Context(), "", "")
		if err != nil {
			t.Fatal(err)
		}
	})
	if connection == nil {
		t.Fatal("connection was not created")
	}
	defer connection.Close()
	_ = connection.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := connection.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("read after test cleanup = %v, want EOF", err)
	}
}
