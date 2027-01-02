package runner_test

import (
	"log/slog"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/runner"
)

// Use a valid project identifier for tests unrelated to its validation.
const testProject = "brest"

// Use a valid timeout for tests unrelated to timeout validation.
const testTimeout = time.Minute

// Configuration errors return a nil interface, not an interface holding a nil
// driver pointer.
func TestOpen_InvalidConfigReturnsNilRunner(t *testing.T) {
	runtime, err := runner.Open([]byte("context: staging\n"), testProject, testTimeout, slog.New(slog.DiscardHandler))

	if err == nil {
		t.Fatalf("context without kubeconfig returned runner %v without error", runtime)
	}
	if runtime != nil {
		t.Errorf("runner = %v with error %v, want nil runner", runtime, err)
	}
}
