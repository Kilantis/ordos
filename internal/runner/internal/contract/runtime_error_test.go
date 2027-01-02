package contract

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"syscall"
	"testing"
)

func TestRefused_WrappedConnectionFailure(t *testing.T) {
	// Outage classification must survive wrapping without parsing message text.
	refused := &net.OpError{Op: "dial", Net: "unix", Err: syscall.ECONNREFUSED}
	failure := Refused(CreateError, fmt.Errorf("job build on cluster https://10.0.0.1:6443: creating pod: %w", refused))
	if !errors.Is(fmt.Errorf("starting job: %w", failure), ErrRuntimeDown) {
		t.Fatal("wrapped connection failure does not match ErrRuntimeDown")
	}
	if FailureOf(failure) != CreateError {
		t.Fatalf("failure stage = %s, want %s", FailureOf(failure), CreateError)
	}
}

func TestRefused_ApplicationErrorIsNotOutage(t *testing.T) {
	failure := Refused(CreateError, errors.New("job build: creating container from busybox: no such image"))
	if errors.Is(failure, ErrRuntimeDown) {
		t.Fatal("application error incorrectly matches ErrRuntimeDown")
	}
}

func TestCut_PreservesOutageClassification(t *testing.T) {
	failure := Cut(fmt.Errorf("listing cluster containers: %w",
		&url.Error{Op: "Get", URL: "https://cluster", Err: syscall.EHOSTUNREACH}))
	if !errors.Is(failure, ErrRuntimeDown) {
		t.Fatal("unreachable runtime error does not match ErrRuntimeDown")
	}
}

func TestCut_PreservesExplicitRuntimeOutage(t *testing.T) {
	failure := Cut(fmt.Errorf("runtime state could not be determined: %w", ErrRuntimeDown))
	if !errors.Is(failure, ErrRuntimeDown) {
		t.Fatal("bounded diagnostic discarded explicit runtime outage")
	}
	if !errors.Is(Cut(failure), ErrRuntimeDown) {
		t.Fatal("repeated diagnostic wrapping discarded runtime outage")
	}
}

func TestIsCommunicationError_ErrorClassification(t *testing.T) {
	// Caller cancellation is not evidence of an outage; interrupted transport is.
	for _, c := range []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"incomplete response", io.ErrUnexpectedEOF, true},
		{"connection reset", syscall.ECONNRESET, true},
		{"caller cancellation", context.Canceled, false},
		{"caller deadline", context.DeadlineExceeded, false},
		{"application error", errors.New("no such namespace"), false},
	} {
		if got := isCommunicationError(c.err); got != c.want {
			t.Errorf("%s communication failure = %t, want %t", c.name, got, c.want)
		}
	}
}
