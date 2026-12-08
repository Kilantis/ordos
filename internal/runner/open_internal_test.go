package runner

import (
	"log/slog"
	"testing"
	"time"
)

// Use a valid project identifier for tests unrelated to its validation.
const testProject = "brest"

// Reject cleanup timeouts below the supported minimum.
func TestOpen_CleanupTimeoutBelowMinimum(t *testing.T) {
	cases := []struct {
		name  string
		waits time.Duration
		want  string
	}{
		{
			name: "zero timeout",
			want: "field cleanupTimeout: must be at least 30s, got 0s",
		},
		{
			name:  "negative timeout",
			waits: -time.Minute,
			want:  "field cleanupTimeout: must be at least 30s, got -1m0s",
		},
		{
			name:  "nanosecond timeout",
			waits: time.Nanosecond,
			want:  "field cleanupTimeout: must be at least 30s, got 1ns",
		},
		{
			// A positive duration can still be shorter than pod termination grace.
			name:  "timeout below termination grace",
			waits: 10 * time.Second,
			want:  "field cleanupTimeout: must be at least 30s, got 10s",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			runtime, err := Open("docker", nil, testProject, c.waits, slog.New(slog.DiscardHandler))

			if err == nil {
				t.Fatalf("invalid timeout returned runner %v without error, want %q", runtime, c.want)
			}
			if err.Error() != c.want {
				t.Errorf("error = %v, want %q", err, c.want)
			}
			if runtime != nil {
				t.Errorf("runner = %v with error %v, want nil runner", runtime, err)
			}
		})
	}
}

// Use a valid timeout for tests unrelated to timeout validation.
const testTimeout = time.Minute

// Project labels separate ownership during orphan cleanup. An empty identifier
// would make unrelated ordos projects indistinguishable. Full syntax validation
// belongs to configuration loading; Open checks that an identifier was supplied.
func TestOpen_MissingProjectID(t *testing.T) {
	const want = "field project-id: must not be empty"

	runtime, err := Open("docker", nil, "", testTimeout, slog.New(slog.DiscardHandler))

	if err == nil {
		t.Fatalf("empty project ID returned runner %v without error, want %q", runtime, want)
	}
	if err.Error() != want {
		t.Errorf("error = %v, want %q", err, want)
	}
	if runtime != nil {
		t.Errorf("runner = %v with invalid project ID, want nil", runtime)
	}
}
