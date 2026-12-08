// Package execution serves attempt artifacts, tracks worker progress and
// archives completed logs. It has no command execution or worker retry loop.
package execution

import "errors"

// ErrOutcomeRecorded means the first worker outcome is already stored and
// remains unchanged. It does not mean that the container has stopped.
var ErrOutcomeRecorded = errors.New("attempt outcome already recorded")

// ErrActionsClosed rejects action changes after outcome reporting or completion.
var ErrActionsClosed = errors.New("attempt actions are closed")

// ErrLogClosed rejects new batches after the attempt log has been closed.
var ErrLogClosed = errors.New("attempt log is closed")
