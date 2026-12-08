package contract

import (
	"context"
	"errors"
	"io"
	"net"
	"syscall"
)

// ErrRuntimeDown identifies runtime communication failures. Callers use errors.Is
// to distinguish outages from runtime refusals without matching message text.
var ErrRuntimeDown = errors.New("runtime unavailable")

// isCommunicationError classifies standard network and incomplete-read errors as runtime
// communication failures. Caller cancellation does not establish runtime failure.
func isCommunicationError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrRuntimeDown) {
		return true
	}
	// DeadlineExceeded also implements net.Error, so exclude caller deadlines
	// before the broader network-error check.
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var networkError net.Error
	if errors.As(err, &networkError) {
		return true
	}
	for _, connectionError := range []error{
		syscall.ECONNREFUSED, syscall.ECONNRESET, syscall.ECONNABORTED, syscall.EPIPE,
		syscall.ETIMEDOUT, syscall.EHOSTUNREACH, syscall.ENETUNREACH, syscall.ENETDOWN,
		io.ErrUnexpectedEOF,
	} {
		if errors.Is(err, connectionError) {
			return true
		}
	}
	return false
}
