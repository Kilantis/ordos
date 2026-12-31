package worker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/worker/internal/lines"
)

// ErrPermanentRejection marks a request that CallWithRetries must not retry, such as
// an expired token, oversized body or already-settled outcome. Host implementations
// classify these errors; temporary network, server and storage failures remain
// retryable so a server restart does not fail every running job.
var ErrPermanentRejection = errors.New("request permanently rejected")

// maxBatchRecords bounds batches of small or text-free records, which would not
// reach the text threshold on their own. The 100-record threshold is policy.
const maxBatchRecords = 100

// defaultLogFlushInterval keeps sparse command output visible during execution.
const defaultLogFlushInterval = 3 * time.Second

// firstRetryWait starts backoff at 100 ms to retry brief outages promptly.
// Later waits double up to ordos-supplied cap.
const firstRetryWait = 100 * time.Millisecond

// recorder serializes output collection from stdout and stderr and sends
// ordered log batches. The same lock protects writes to caller-owned streams.
// Batches flush at size thresholds, periodically while commands run, and at
// command and job completion. Abrupt termination can still lose unsent output.
type recorder struct {
	ctx     context.Context
	host    Host
	attempt int
	mask    *mask
	// longestMasked is the size of the longest value mask hides.
	longestMasked int
	errs          io.Writer
	// maxRetryDelay is the project's retry backoff cap.
	maxRetryDelay    time.Duration
	logFlushInterval time.Duration
	// shutdownCtx removes cancellation for final outcome and log delivery. The
	// runtime's shutdown grace bounds the container lifetime; Host implementations
	// must still apply timeouts to individual calls.
	shutdownCtx context.Context

	// sendMu permits only one in-flight batch, preserving delivery order.
	sendMu sync.Mutex

	mu sync.Mutex
	// records contains entries not yet assigned to a batch.
	records []protocol.Record
	// textBytes is the buffered text size, excluding JSON overhead.
	textBytes int
	// number is the last assigned batch number, starting at one.
	number int
	// streamErrors remembers destination errors across commands so a closed container
	// stream is disabled for the rest of the job while log collection continues.
	streamErrors map[protocol.Stream]error
	// pending retains an unacknowledged batch and its number. Assigning a new
	// number on retry could duplicate a batch already accepted by the host.
	pending *protocol.Batch
	// logsRejected disables collection after the host permanently refuses a batch.
	logsRejected bool

	// transcripts are the conversations of the agent commands. Only the
	// goroutine that runs the commands adds one, while no other sends them.
	transcripts []*transcript
}

// newRecorder initializes log collection for one attempt.
func newRecorder(ctx context.Context, job job, host Host) *recorder {
	errs := job.Errs
	if errs == nil {
		errs = io.Discard
	}
	interval := job.LogFlushInterval
	if interval == 0 {
		interval = defaultLogFlushInterval
	}
	longest := 0
	for _, value := range job.MaskValues {
		longest = max(longest, len(value))
	}
	return &recorder{
		longestMasked:    longest,
		logFlushInterval: interval,
		ctx:              ctx,
		host:             host,
		attempt:          job.Attempt,
		mask:             newMask(job.MaskValues),
		errs:             errs,
		streamErrors:     map[protocol.Stream]error{},
		shutdownCtx:      context.WithoutCancel(ctx),
		maxRetryDelay:    job.MaxRetryDelay,
	}
}

// startPeriodicFlush returns a stop function that cancels delivery and waits for
// the sender. Unacknowledged batches remain available for final delivery.
func (w *recorder) startPeriodicFlush() func() {
	ctx, cancel := context.WithCancel(w.ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(w.logFlushInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if ctx.Err() == nil {
					w.send(ctx)
					w.sendTranscripts(ctx)
				}
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

// send retries any pending batch before sending newly buffered records.
func (w *recorder) send(ctx context.Context) {
	w.sendMu.Lock()
	defer w.sendMu.Unlock()
	var err error
	if batch, pending := w.undelivered(); pending {
		err = w.deliver(ctx, batch)
	}
	if err == nil {
		if batch, available := w.nextBatch(); available {
			err = w.deliver(ctx, batch)
		}
	}
	if errors.Is(err, ErrPermanentRejection) {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.logsRejected = true
		w.pending, w.records, w.textBytes = nil, nil, 0
		// Report locally, without adding another record to the refused log.
		fmt.Fprintln(w.errs, w.maskText(fmt.Sprintf("job log delivery stopped: %v", err)))
	}
}

// undelivered returns the unacknowledged batch, if any.
func (w *recorder) undelivered() (protocol.Batch, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.pending == nil {
		return protocol.Batch{}, false
	}
	return *w.pending, true
}

// nextBatch takes one bounded batch and assigns its number. During shutdown,
// buffered output may span several batches; sending it as one body could exceed
// the host's request limit. An empty buffer does not consume a batch number.
func (w *recorder) nextBatch() (protocol.Batch, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.records) == 0 {
		return protocol.Batch{}, false
	}
	count, textBytes := 0, 0
	for count < len(w.records) && count < maxBatchRecords && textBytes < protocol.MaxBatchBytes {
		textBytes += protocol.RecordTextBytes(w.records[count])
		count++
	}
	w.number++
	w.pending = &protocol.Batch{Attempt: w.attempt, Number: w.number, Records: w.records[:count]}
	w.records, w.textBytes = w.records[count:], w.textBytes-textBytes
	return *w.pending, true
}

// hasRecords reports whether buffered or unacknowledged records remain.
func (w *recorder) hasRecords() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.pending != nil || len(w.records) > 0
}

// deliver clears pending only after host acknowledgement. send handles permanent
// refusals; cancellation retains the batch for final delivery.
func (w *recorder) deliver(ctx context.Context, batch protocol.Batch) error {
	if err := CallWithRetries(ctx, "sending job log records", w.maxRetryDelay, func() error { return w.host.Log(ctx, batch) }); err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pending = nil
	return nil
}

// CallWithRetries retries temporary failures until success or cancellation.
// ErrPermanentRejection stops retries immediately. Delays start at 100 ms and
// double, with maxRetryDelay bounding every wait. Production callers must supply
// a positive cap and bound individual calls through their transport.
// operation identifies the failed action in returned errors.
func CallWithRetries(ctx context.Context, operation string, maxRetryDelay time.Duration, call func() error) error {
	delay := firstRetryWait
	if maxRetryDelay > 0 {
		delay = min(delay, maxRetryDelay)
	}
	var lastErr error
	for {
		if err := call(); err == nil {
			return nil
		} else if errors.Is(err, ErrPermanentRejection) {
			return fmt.Errorf("%s: %w", operation, err)
		} else {
			// Include the last cause so cancellation does not hide a persistent
			// storage or request failure behind a generic timeout.
			lastErr = err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s: %w; last error: %v", operation, ctx.Err(), lastErr)
		case <-time.After(delay):
		}
		if delay *= 2; maxRetryDelay > 0 && delay > maxRetryDelay {
			delay = maxRetryDelay
		}
	}
}

// flush waits for log delivery before the next command. The job's timeout keeps
// running during this backpressure, so a host outage can consume its time budget.
func (w *recorder) flush() {
	for w.hasRecords() && w.ctx.Err() == nil {
		w.send(w.ctx)
	}
	w.flushTranscripts(w.ctx)
}

// close sends remaining records in bounded batches using the shutdown context.
// It runs after outcome delivery; the runtime may terminate the container when
// shutdown grace expires before all final output can be delivered.
func (w *recorder) close() {
	for w.hasRecords() {
		w.send(w.shutdownCtx)
	}
	w.flushTranscripts(w.shutdownCtx)
}

// endOnStatus reports command status before flushing final logs.
func (w *recorder) endOnStatus(code int) {
	w.endWork(protocol.Outcome{Status: &code})
}

// endInFailure reports an execution failure without a command exit status.
func (w *recorder) endInFailure(cause error) {
	// Bound and mask diagnostics before they are stored in the outcome.
	w.endWork(protocol.Outcome{Failed: w.maskText(cause.Error())})
}

// endWork prioritizes the outcome over final logs because missing output is
// tolerable for completion, but a missing outcome leaves the job unresolved.
func (w *recorder) endWork(outcome protocol.Outcome) {
	w.reportOutcome(outcome)
	w.close()
}

// reportOutcome reports the outcome even after job cancellation. Temporary
// failures are retried until acknowledgement or container termination.
func (w *recorder) reportOutcome(outcome protocol.Outcome) {
	_ = CallWithRetries(w.shutdownCtx, "reporting job outcome", w.maxRetryDelay,
		func() error { return w.host.ReportOutcome(w.shutdownCtx, outcome) })
}

// reportTokens returns the error of each report that was not accepted. All of them
// share the time that an unavailable host can take. It is shorter for a stopped
// job, whose outcome comes next.
func (w *recorder) reportTokens(consumed []protocol.TokenUsage) []error {
	reports := make([]protocol.UsageReport, len(consumed))
	for at := range consumed {
		reports[at] = protocol.NewUsageReport(protocol.Usage{Tokens: &consumed[at]})
	}
	send := func(ctx context.Context) (failures []error) {
		var refused []protocol.UsageReport
		for _, report := range reports {
			err := CallWithRetries(ctx, "reporting usage", w.maxRetryDelay, func() error { return w.host.ReportUsage(ctx, report) })
			if err != nil {
				failures = append(failures, fmt.Errorf("the tokens of %s may be missing: %w", report.Tokens.Model, err))
				refused = append(refused, report)
			}
		}
		reports = refused
		return failures
	}
	running, cancel := context.WithTimeout(w.ctx, deliveryPatience)
	defer cancel()
	failures := send(running)
	if len(failures) > 0 && w.ctx.Err() != nil {
		stopping, cancel := context.WithTimeout(w.shutdownCtx, deliveryTimeout)
		defer cancel()
		failures = send(stopping)
	}
	return failures
}

// addRecord appends a record and sends a batch when either threshold is reached.
func (w *recorder) addRecord(record protocol.Record) {
	w.mu.Lock()
	w.appendRecord(record)
	enough := w.batchFull()
	w.mu.Unlock()
	if enough {
		w.send(w.ctx)
	}
}

// appendRecord updates the buffer. The caller must hold mu.
func (w *recorder) appendRecord(record protocol.Record) {
	if w.logsRejected {
		return
	}
	w.records = append(w.records, record)
	w.textBytes += protocol.RecordTextBytes(record)
}

// batchFull checks both batch thresholds. The caller must hold mu.
func (w *recorder) batchFull() bool {
	return len(w.records) >= maxBatchRecords || w.textBytes >= protocol.MaxBatchBytes
}

// endCommandBlock appends command duration, preserving an explicit zero value.
func (w *recorder) endCommandBlock(index int, duration time.Duration, code *int) {
	milliseconds := duration.Milliseconds()
	w.addRecord(protocol.Record{Type: protocol.CommandStatsRecord, Command: index, DurationMillis: &milliseconds, ExitCode: code})
}

// writeDiagnostic masks a worker diagnostic before writing it to both the destination and
// command log. Multiline diagnostics produce one record per line.
func (w *recorder) writeDiagnostic(destination io.Writer, index int, text string) {
	w.mu.Lock()
	masked := w.maskText(text)
	fmt.Fprintln(destination, masked)
	for line := range strings.SplitSeq(masked, "\n") {
		w.appendRecord(protocol.Record{Type: protocol.OutputRecord, Command: index, Stream: protocol.Err, Text: line})
	}
	enough := w.batchFull()
	w.mu.Unlock()
	if enough {
		w.send(w.ctx)
	}
}

// maskText masks before truncating: an earlier cut could split a secret and
// prevent a match. The second size check handles expansion from replacing short
// values with Redacted, and the notice makes that truncation visible.
// Masking runs under the recorder lock, so large pattern sets affect throughput.
func (w *recorder) maskText(text string) string {
	return protocol.TruncateDiagnostic(w.mask.replace(text))
}

// maskCommands protects secrets embedded in command text and bounds each
// command after masking, just as output lines are bounded.
func (w *recorder) maskCommands(commands []string) []string {
	masked := make([]string, 0, len(commands))
	for _, command := range commands {
		masked = append(masked, w.maskText(command))
	}
	return masked
}

// streamFor connects a command's output stream to its destination and log.
func (w *recorder) streamFor(destination io.Writer, index int, stream protocol.Stream) *commandStream {
	output := &commandStream{to: destination, recorder: w, command: index, stream: stream}
	output.splitter = lines.Splitter{MaxBytes: protocol.MaxLineBytes, ContextBytes: w.longestMasked, Line: output.addLine}
	return output
}

// commandStream forwards raw output to a destination and records masked lines.
type commandStream struct {
	to       io.Writer
	recorder *recorder
	command  int
	stream   protocol.Stream
	splitter lines.Splitter
}

// Write forwards output, records complete lines and applies delivery backpressure.
// Destination errors disable that stream but do not propagate: stopping pipe
// reads would block the command when its pipe fills. Log collection continues.
func (w *commandStream) Write(p []byte) (int, error) {
	w.recorder.mu.Lock()
	if w.recorder.streamErrors[w.stream] == nil {
		if _, err := w.to.Write(p); err != nil {
			w.recorder.streamErrors[w.stream] = err
		}
	}
	w.splitter.Append(p)
	enough := w.recorder.batchFull()
	w.recorder.mu.Unlock()
	if enough {
		w.recorder.send(w.recorder.ctx)
	}
	return len(p), nil
}

// flushPartialLine records an unterminated final line after command output has
// stopped. It holds the recorder lock required by the addLine callback.
func (w *commandStream) flushPartialLine() {
	w.recorder.mu.Lock()
	w.splitter.Flush()
	w.recorder.mu.Unlock()
}

// addLine records a masked output line. The caller must hold the recorder lock.
func (w *commandStream) addLine(text []byte, start, end int) {
	w.recorder.appendRecord(protocol.Record{
		Type:    protocol.OutputRecord,
		Command: w.command,
		Stream:  w.stream,
		Text:    protocol.TruncateDiagnostic(w.recorder.mask.window(string(text), start, end)),
	})
}
