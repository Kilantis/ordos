package contract

import (
	"errors"
	"unicode/utf8"
)

// Failure identifies the stage of a launch or watch failure. Image acquisition
// failures count as creation failures on both runtimes, even though Kubernetes
// pulls images after creating a pod. Further diagnosis remains in runtime text.
type Failure int

const (
	// CreateError means container creation or image acquisition failed.
	CreateError Failure = iota + 1
	// StartError means the container was created but did not start.
	StartError
	// RunError means the started container's outcome could not be observed.
	RunError
	// ConfigurationError means the adapter cannot satisfy the declared job.
	ConfigurationError
)

// String returns the stage label used in diagnostics and execution records.
func (f Failure) String() string {
	switch f {
	case ConfigurationError:
		return "configuration error"
	case StartError:
		return "start error"
	case RunError:
		return "run error"
	}
	return "create error"
}

// maxRefusalBytes bounds stored runtime diagnostics. The 250-byte policy applies
// to the complete message, including the runner's context, so long prefixes can
// displace runtime details. Failure classification remains available separately
// through FailureOf and does not depend on the truncated text.
const maxRefusalBytes = 250

// shorten truncates messages to the diagnostic limit without retaining an
// incomplete UTF-8 character at the boundary.
func shorten(message string) string {
	if len(message) <= maxRefusalBytes {
		return message
	}
	prefix := message[:maxRefusalBytes]
	for len(prefix) > 0 && !utf8.ValidString(prefix) {
		prefix = prefix[:len(prefix)-1]
	}
	return prefix
}

// refusal attaches a launch stage and communication classification to an error.
// Error bounds the displayed text; Unwrap preserves the original error chain.
type refusal struct {
	failure Failure
	err     error
	down    bool
}

func (r refusal) Error() string { return shorten(r.err.Error()) }

func (r refusal) Diagnostic() string { return Diagnostic(r.err) }

func (r refusal) Unwrap() error { return r.err }

func (r refusal) Is(target error) bool { return r.down && target == ErrRuntimeDown }

// Refused attaches a stage to a complete diagnostic. Callers must not include
// the launch environment in that diagnostic. Communication failures also match
// ErrRuntimeDown, independently of their message text.
func Refused(f Failure, err error) error {
	return refusal{failure: f, err: err, down: isCommunicationError(err)}
}

// cut bounds errors from health, listing, and stop calls without exposing a
// launch stage. It deliberately does not unwrap: the underlying error could
// reveal unbounded text or a refusal stage that this wrapper must hide.
type cut struct {
	err  error
	down bool
}

func (c cut) Is(target error) bool { return c.down && target == ErrRuntimeDown }

func (c cut) Error() string { return shorten(c.err.Error()) }

func (c cut) Diagnostic() string { return Diagnostic(c.err) }

// Diagnostic preserves complete values so callers can mask before truncating.
// It does not expose the underlying error for classification purposes.
func Diagnostic(err error) string {
	if err == nil {
		return ""
	}
	var diagnostic interface{ Diagnostic() string }
	if errors.As(err, &diagnostic) {
		return diagnostic.Diagnostic()
	}
	return err.Error()
}

// Cut returns a bounded, stage-free error for a call that does not launch a job.
// It preserves only the ErrRuntimeDown classification from the underlying error.
func Cut(err error) error {
	return cut{err: err, down: isCommunicationError(err)}
}

// FailureOf returns the launch stage, defaulting to CreateError for an
// unclassified error. Health, listing, and stop callers should not use it.
func FailureOf(err error) Failure {
	var failure refusal
	if errors.As(err, &failure) {
		return failure.failure
	}
	return CreateError
}
