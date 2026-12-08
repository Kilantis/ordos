package runner

import "code.kilantis.com/ordos/internal/runner/internal/contract"

// ErrRuntimeDown identifies runtime communication failures through errors.Is.
// Callers can distinguish infrastructure outages from launch refusals without
// matching runtime-specific messages. Health, listing, and stop errors can also
// report this condition.
var ErrRuntimeDown = contract.ErrRuntimeDown

// Failure identifies the stage at which a launch or watch failed. Runtime details
// remain in the error message. Image acquisition failures count as creation
// failures on both drivers, despite occurring at different runtime stages.
type Failure = contract.Failure

const (
	// CreateError means the container could not be created or its image obtained.
	CreateError = contract.CreateError
	// StartError means the container was created but did not start.
	StartError = contract.StartError
	// RunError means the started container's outcome could not be observed.
	RunError = contract.RunError
	// ConfigurationError is a permanent declaration error.
	ConfigurationError = contract.ConfigurationError
)

// FailureOf returns a launch failure's stage, defaulting to CreateError for
// unclassified errors. It is not intended for health, listing, or stop errors.
func FailureOf(err error) Failure {
	return contract.FailureOf(err)
}

// Diagnostic returns the complete runtime message, including values that Error
// may truncate. Mask known secrets before displaying or storing this text.
func Diagnostic(err error) string { return contract.Diagnostic(err) }
