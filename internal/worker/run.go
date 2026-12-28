package worker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"slices"
	"syscall"
	"time"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/memoryguard"
)

// signalledStatus reports failure when a signal leaves no command exit code.
const signalledStatus = 1

// Run executes commands in order, streams log records and stops at the first
// failed command or cancellation.
//
// Manifest validation errors are returned. Host.ReportOutcome receives either
// the command exit status or a worker failure, so the server can distinguish them.
func Run(ctx context.Context, manifest protocol.Job, streams IO, host Host) error {
	job := job{Job: manifest, IO: streams}
	guardMode, err := memoryguard.Mode(job.Environment)
	if err != nil {
		return err
	}
	if err := protocol.CheckPrompts(job.Prompts, job.Commands); err != nil {
		return err
	}
	// Reject invalid configuration before work begins; otherwise the worker
	// could retry requests the host will never accept for its entire lifetime.
	if job.MaxRetryDelay <= 0 {
		return fmt.Errorf("job %s: maxRetryDelay must be positive, got %s",
			job.Name, job.MaxRetryDelay)
	}
	if job.LogFlushInterval < 0 {
		return fmt.Errorf("job %s: logFlushInterval must not be negative", job.Name)
	}
	// regexp requires UTF-8. Reject invalid values without quoting them, since
	// a regexp compilation panic would include the secret-bearing pattern.
	for index, value := range job.MaskValues {
		if !utf8.ValidString(value) {
			return fmt.Errorf("job %s: maskValues[%d] of %d values contains invalid UTF-8 (%d bytes)",
				job.Name, index, len(job.MaskValues), len(value))
		}
	}
	log := newRecorder(ctx, job, host)
	// Open the log before commands begin.
	opening := protocol.Record{
		Type:     protocol.JobRecord,
		Attempt:  job.Attempt,
		Started:  job.Started,
		Commands: log.maskCommands(job.Commands),
	}
	// All commands must fit in one header and one batch. Measure after masking:
	// replacing short secrets with Redacted can expand the serialized content.
	if size := protocol.RecordTextBytes(opening); size > protocol.MaxBatchBytes {
		return fmt.Errorf("job %s: command header exceeds %d bytes, got %d after masking values as %s",
			job.Name, protocol.MaxBatchBytes, size, Redacted)
	}
	log.addRecord(opening)
	if err := placeResources(ctx, job, host); err != nil {
		log.endInFailure(err)
		return nil
	}
	var fileWarnings []string
	written := make(map[string]bool)
	writeFile := func(path, value string, mode os.FileMode) error {
		destination, err := filePath(path)
		if err != nil {
			return err
		}
		if written[destination] {
			return fmt.Errorf("destination already used by another injected file")
		}
		written[destination] = true
		return WriteFile(destination, value, mode)
	}
	for _, file := range job.SecretFiles {
		if err := writeFile(file.Path, file.Value, 0600); err != nil {
			fileWarnings = append(fileWarnings, fmt.Sprintf("warning: cannot write secret file %q: %v", file.Path, err))
		}
	}
	for _, file := range job.VariableFiles {
		if err := writeFile(file.Path, file.Value, 0644); err != nil {
			fileWarnings = append(fileWarnings, fmt.Sprintf("warning: cannot write variable file %q: %v", file.Path, err))
		}
	}
	for _, path := range slices.Sorted(maps.Keys(job.Files)) {
		if err := writeFile(path, job.Files[path], 0644); err != nil {
			fileWarnings = append(fileWarnings, fmt.Sprintf("warning: cannot write literal file %q: %v", path, err))
		}
	}
	if len(job.Commands) == 0 {
		for _, warning := range fileWarnings {
			fmt.Fprintln(job.Errs, log.maskText(warning))
		}
	}
	executionCtx, cancelExecution := context.WithCancel(ctx)
	defer cancelExecution()
	guardLog := newGuardOutput(log, job.Errs)
	defer guardLog.Close()
	var guard *memoryguard.Guard
	if len(job.Commands) > 0 {
		guard, err = memoryguard.Start(executionCtx, guardMode, guardLog)
		if err != nil {
			guardLog.Close()
			log.endInFailure(fmt.Errorf("start memory guard: %w", err))
			return nil
		}
	}
	guardWatchDone := make(chan struct{})
	if guard != nil {
		go func() {
			defer close(guardWatchDone)
			select {
			case <-guard.Done():
				if guard.Err() != nil {
					fmt.Fprintf(guardLog, "memory-guard: stopped unexpectedly: %v; stopping the job\n", guard.Err())
					cancelExecution()
				}
			case <-executionCtx.Done():
			}
		}()
	} else {
		close(guardWatchDone)
	}
	stopGuard := func() { guard.Close(); <-guardWatchDone; guardLog.Close() }
	defer stopGuard()
	shell := &jobShell{guard: guard}
	defer shell.close()
	for index, command := range job.Commands {
		guardLog.index.Store(int32(index))
		// Measure duration locally rather than inferring it from log delivery.
		started := time.Now()
		log.addRecord(protocol.Record{Type: protocol.CommandRecord, Command: index, At: started.UTC()})
		if index == 0 {
			for _, warning := range fileWarnings {
				log.writeDiagnostic(job.Errs, index, warning)
			}
		}
		code, err := shell.run(executionCtx, job, log, index, command)
		if err != nil {
			// Keep startup diagnostics inside the command block, before its stats.
			log.writeDiagnostic(job.Errs, index, fmt.Sprintf("job %s: command %s: %v", job.Name, command, err))
		}
		var exitCode *int
		if err == nil {
			exitCode = &code
		}
		log.endCommandBlock(index, time.Since(started), exitCode)
		// Deliver this command's log before starting another. A host outage
		// applies backpressure rather than accumulating undeliverable output.
		log.flush()
		if err != nil {
			stopGuard()
			log.endInFailure(err)
			return nil
		}
		if code != 0 {
			stopGuard()
			log.endOnStatus(code)
			return nil
		}
		if shell.exited {
			break
		}
	}
	shell.close()
	stopGuard()
	if guard != nil && guard.Err() != nil {
		log.endInFailure(fmt.Errorf("memory guard failed: %w", guard.Err()))
		return nil
	}
	log.endOnStatus(0)
	return nil
}

// promptFor returns the command prompt, or nil when none is declared.
func promptFor(prompts []protocol.Prompt, index int) *protocol.Prompt {
	for at := range prompts {
		if prompts[at].Command == index {
			return &prompts[at]
		}
	}
	return nil
}

// statusOf extracts command status and treats cancellation as a signalled
// command, including cancellation before startup. Other startup errors propagate.
func statusOf(ctx context.Context, err error) (int, error) {
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0, nil
	case errors.As(err, &exit):
		return exitStatus(exit), nil
	case ctx.Err() != nil:
		// CommandContext can report cancellation even if the process exits zero.
		return signalledStatus, nil
	}
	return 0, err
}

// commandPipe owns a command's output pipe. Passing a file to os/exec avoids
// its implicit copy goroutine, whose completion could be blocked by descendants
// retaining inherited descriptors. We control when reading stops instead.
type commandPipe struct {
	// file is the write end; the parent closes its copy after command startup.
	file *os.File
	// from is the read end, owned by copyOutput until it signals stopped.
	from *os.File
	// to receives output while the command runs and during the final drain.
	to *commandStream
	// capacity is the initial pipe capacity, used if the final query fails.
	capacity int
	// stopped signals that copyOutput has finished; the final drain may still write.
	stopped chan struct{}
	// readErr is read only after stopped closes.
	readErr error
}

// close releases both ends before reading starts, after a startup failure.
func (p *commandPipe) close() {
	p.file.Close()
	p.from.Close()
}

// copyOutput copies command output and publishes its result before closing stopped.
func (p *commandPipe) copyOutput() {
	_, err := io.Copy(p.to, p.from)
	p.readErr = err
	close(p.stopped)
}

// end interrupts reading, drains buffered output and flushes the final line.
// After it returns, neither logs nor caller-owned streams receive more output.
// It reports whether descendants still hold a write descriptor. Their later
// output is discarded while keeping the pipe readable to avoid killing them
// with a broken-pipe error.
func (p *commandPipe) end() bool {
	p.from.SetReadDeadline(time.Now())
	<-p.stopped
	writerOpen := false
	// A deadline interrupts the read without consuming remaining bytes. EOF
	// already means the pipe was drained and all writers closed their ends.
	if errors.Is(p.readErr, os.ErrDeadlineExceeded) {
		writerOpen = p.drainBuffered()
	}
	p.to.flushPartialLine()
	go func() {
		p.from.SetReadDeadline(time.Time{})
		io.Copy(io.Discard, p.from)
		p.from.Close()
	}()
	return writerOpen
}

// drainBuffered reads at most one pipe capacity plus one byte, without waiting.
// This captures buffered command output without letting a continuously writing
// descendant delay completion. Pipe bytes have no writer identity, so some
// descendant output may be included in this final bounded drain.
//
// Requery capacity because the command may have enlarged the pipe. Keep the
// larger of the initial and current values: underestimating would lose output.
// Memory use follows the kernel's permitted pipe size rather than a fixed bound.
// The extra byte distinguishes a pipe that was exactly full at exit from one
// refilled during draining, which proves another writer remains active.
func (p *commandPipe) drainBuffered() bool {
	reader := nonblockingPipe{p.from}
	capacity := p.capacity
	if current, err := pipeCapacity(p.from); err == nil && current > capacity {
		capacity = current
	}
	buffer := make([]byte, capacity+1)
	total := 0
	for total < len(buffer) {
		n, err := reader.Read(buffer[total:])
		total += n
		if err != nil {
			if total > 0 {
				p.to.Write(buffer[:total])
			}
			// EOF means all writers closed; EAGAIN means an open, empty pipe.
			return !errors.Is(err, io.EOF)
		}
	}
	p.to.Write(buffer)
	// More bytes than capacity implies a writer refilled the pipe during draining.
	return true
}

// nonblockingPipe reads the descriptor directly because os.File.Read waits for
// more data on an empty pipe. EAGAIN instead ends the final drain immediately.
type nonblockingPipe struct{ from *os.File }

func (p nonblockingPipe) Read(buffer []byte) (int, error) {
	conn, err := p.from.SyscallConn()
	if err != nil {
		return 0, err
	}
	var n int
	var readErr error
	if err := conn.Control(func(fd uintptr) { n, readErr = syscall.Read(int(fd), buffer) }); err != nil {
		return 0, err
	}
	switch {
	case readErr != nil:
		// syscall.Read returns a negative count on error; io.Reader requires zero.
		return 0, readErr
	case n == 0:
		return 0, io.EOF
	}
	return n, nil
}

// stopper sends SIGTERM to the shell's process group. CommandContext can invoke
// cancellation concurrently with Wait, so first reject an already-reaped process
// to reduce the risk of signalling a reused PID. A race remains between the
// liveness check and group signal; this check does not make them atomic.
func stopper(cmd *exec.Cmd) func() error {
	return func() error {
		if err := cmd.Process.Signal(syscall.Signal(0)); errors.Is(err, os.ErrProcessDone) {
			return err
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	}
}

// exitStatus preserves a command's exit code or uses signalledStatus if absent.
func exitStatus(exit *exec.ExitError) int {
	if code := exit.ExitCode(); code >= 0 {
		return code
	}
	// A signal-terminated process has no ordinary exit code.
	return signalledStatus
}
