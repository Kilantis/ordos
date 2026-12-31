package worker

import (
	"context"
	"io"
	"os"

	"code.kilantis.com/ordos/internal/conversations"
	"code.kilantis.com/ordos/internal/execution/protocol"
)

// Host reports logs and outcomes for one attempt.
// Calls must be bounded by the transport, including final reports after cancellation.
type Host interface {
	// Log acknowledges a batch. Retries reuse its number for deduplication.
	Log(context.Context, protocol.Batch) error
	// ReportOutcome reports the command outcome before final log delivery. A failed
	// command is not a worker crash; its status belongs here, not in Run's error.
	ReportOutcome(context.Context, protocol.Outcome) error
	// Converse acknowledges messages of an agent's conversation. Their numbers
	// identify those a retry sends again.
	Converse(context.Context, conversations.Batch) error
	// ReportUsage adds consumption to the attempt. A retry reuses the report's ID.
	ReportUsage(context.Context, protocol.UsageReport) error
	// Resources opens the archive of the resources the manifest declares.
	Resources(context.Context) (io.ReadCloser, error)
}

// IO supplies local streams. Output is forwarded unchanged; reported records are masked.
type IO struct {
	// In is the container input file, or nil for no input. The caller owns it.
	// A file avoids os/exec's input-copy goroutine, which could otherwise delay
	// command completion while waiting for the reader to reach EOF.
	In *os.File
	// Out and Errs are required and receive raw command output. Failed destinations are disabled
	// while log collection continues, so commands cannot block on full pipes.
	Out, Errs io.Writer
}

type job struct {
	protocol.Job
	IO
}
