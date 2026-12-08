package runner_test

import (
	"log/slog"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/runner"
)

// Use a valid project identifier for tests unrelated to its validation.
const testProject = "brest"

func TestOpen_UnknownDriver(t *testing.T) {
	const want = "driver must be one of docker, kubernetes, got podman"

	runtime, err := runner.Open("podman", nil, testProject, testTimeout, slog.New(slog.DiscardHandler))

	if err == nil {
		t.Fatalf("unknown driver returned runner %v without error, want %q", runtime, want)
	}
	if err.Error() != want {
		t.Errorf("error = %v, want %q", err, want)
	}
}

// Configuration errors return a nil interface, not an interface holding a nil
// driver pointer, consistently across both drivers.
func TestOpen_InvalidConfigReturnsNilRunner(t *testing.T) {
	cases := []struct {
		name    string
		driver  string
		section string
	}{
		{
			name:    "invalid Docker socket type",
			driver:  "docker",
			section: "socket: [not a socket]\n",
		},
		{
			name:    "Kubernetes context without kubeconfig",
			driver:  "kubernetes",
			section: "context: staging\n",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			runtime, err := runner.Open(c.driver, []byte(c.section), testProject, testTimeout, slog.New(slog.DiscardHandler))

			if err == nil {
				t.Fatalf("invalid configuration returned runner %v without error", runtime)
			}
			if runtime != nil {
				t.Errorf("runner = %v with error %v, want nil runner", runtime, err)
			}
		})
	}
}

// Construction is offline so the server can start and report runtime outages
// through health checks. Port 1 is expected to have no Docker daemon listening.
func TestOpen_DoesNotContactRuntime(t *testing.T) {
	runtime, err := runner.Open("docker", []byte("socket: tcp://127.0.0.1:1\n"), testProject, testTimeout, slog.New(slog.DiscardHandler))

	if err != nil {
		t.Fatalf("Open with unavailable daemon: %v", err)
	}
	if runtime == nil {
		t.Fatal("Open returned nil runner for valid offline configuration")
	}
}

// Use a valid timeout for tests unrelated to timeout validation.
const testTimeout = time.Minute
