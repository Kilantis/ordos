package contract

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

// Runtime responses can be very large and are copied into logs and run records.
// The shared constructor bounds messages for all drivers.
func TestRefused_MessageSizeLimit(t *testing.T) {
	// This prefix and three-byte suffix place the byte limit inside a rune.
	const threeByteRune = "…"
	message := "job build on /var/run/docker.sock: creating a container from alpine:3.20: " +
		strings.Repeat(threeByteRune, 40*1024)

	refused := Refused(CreateError, errors.New(message))

	if got := len(refused.Error()); got > 250 {
		t.Errorf("error size = %d bytes, want at most 250", got)
	}
	if !utf8.ValidString(refused.Error()) {
		t.Error("truncated error contains invalid UTF-8")
	}
	// Preserve the operation context at the start of the message.
	const names = "job build on /var/run/docker.sock: creating a container from alpine:3.20:"
	if !strings.HasPrefix(refused.Error(), names) {
		t.Errorf("truncated error = %q, want operation prefix preserved", refused.Error())
	}
}

func TestRefused_ShortMessageUnchanged(t *testing.T) {
	const message = "job build on /var/run/docker.sock: creating a container from alpine:3.20: no such image"

	if got := Refused(CreateError, errors.New(message)).Error(); got != message {
		t.Errorf("error message = %q, want unchanged %q", got, message)
	}
}

// Health, list and stop errors have no job lifecycle classification.
func TestCut_UnclassifiedError(t *testing.T) {
	const message = "Docker daemon on /var/run/docker.sock: connect: connection refused"

	failed := Cut(errors.New(message))

	var refused refusal
	if errors.As(failed, &refused) {
		t.Errorf("bounded non-launch error exposes failure stage %s", refused.failure)
	}
	if got := FailureOf(failed); got != CreateError {
		t.Errorf("FailureOf unclassified error = %s, want default %s", got, CreateError)
	}
	if got := failed.Error(); got != message {
		t.Errorf("error message = %q, want unchanged %q", got, message)
	}
}

// Cut must discard a wrapped refusal's classification, including for errors.As.
func TestCut_DiscardsWrappedClassification(t *testing.T) {
	cause := Refused(RunError, errors.New("container 4f2c on /var/run/docker.sock: stopping: no such container"))

	failed := Cut(cause)

	var refused refusal
	if errors.As(failed, &refused) {
		t.Errorf("bounded non-launch error exposes wrapped failure stage %s", refused.failure)
	}
	if got := FailureOf(failed); got != CreateError {
		t.Errorf("FailureOf unclassified error = %s, want default %s", got, CreateError)
	}
}

func TestCut_MessageSizeLimit(t *testing.T) {
	message := "Docker daemon on /var/run/docker.sock: " + strings.Repeat("…", 40*1024)

	failed := Cut(errors.New(message))

	if got := len(failed.Error()); got > 250 {
		t.Errorf("bounded error size = %d bytes, want at most 250", got)
	}
	if !utf8.ValidString(failed.Error()) {
		t.Error("bounded error contains invalid UTF-8")
	}
}

// Failure classification survives wrapping and does not depend on message text.
// Unclassified errors default to CreateError.
func TestFailureOf_Classification(t *testing.T) {
	cases := []struct {
		name    string
		refused error
		want    Failure
	}{
		{
			name:    "creation failure",
			refused: Refused(CreateError, errors.New("image gitlab/runner:17 not found")),
			want:    CreateError,
		},
		{
			name:    "startup failure",
			refused: Refused(StartError, errors.New("no space left on device")),
			want:    StartError,
		},
		{
			name:    "watch failure",
			refused: Refused(RunError, errors.New("node unavailable")),
			want:    RunError,
		},
		{
			name:    "unclassified error",
			refused: errors.New("daemon unavailable"),
			want:    CreateError,
		},
		{
			name:    "wrapped classification",
			refused: fmt.Errorf("starting job build: %w", Refused(RunError, errors.New("image not found"))),
			want:    RunError,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := FailureOf(c.refused); got != c.want {
				t.Errorf("FailureOf(%q) = %s, want %s", c.refused, got, c.want)
			}
		})
	}
}
