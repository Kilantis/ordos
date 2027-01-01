package worker

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"

	"code.kilantis.com/ordos/internal/conversations"
	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/worker/internal/acp"
)

// maxAgentLine limits the size of one agent message, which can include a
// whole file.
const maxAgentLine = 32 << 20

// agentExitGrace is the wait between closing stdin, sending SIGTERM and
// sending SIGKILL after the agent answers. Tests shorten it.
var agentExitGrace = 10 * time.Second

// agentCommand exchanges ACP messages with an agent over stdin and stdout.
// Its Write method receives the agent’s stdout.
type agentCommand struct {
	log    *recorder
	index  int
	prompt string
	// tokens enables token usage reporting.
	tokens bool
	// shown writes the agent's text and tool summaries to the job log.
	shown      *commandStream
	transcript *transcript
	turn       *acp.Turn

	// in is the command's standard input. It is also open for reading, so that
	// writing to an agent that is gone does not fail.
	in       *os.File
	outgoing chan []byte
	closed   chan struct{}
	close    sync.Once

	// rest holds a partial line. After an oversized line, skip to the next newline.
	rest     []byte
	skipping bool
}

func newAgentCommand(job job, log *recorder, index int, prompt protocol.Prompt, input string) (*agentCommand, error) {
	if err := syscall.Mkfifo(input, 0600); err != nil {
		return nil, err
	}
	in, err := os.OpenFile(input, os.O_RDWR|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	return &agentCommand{log: log, index: index, prompt: job.Brief + prompt.Body, tokens: prompt.Tokens, shown: log.streamFor(job.Out, index, protocol.Out), transcript: log.newTranscript(index),
		in: in, outgoing: make(chan []byte, 16), closed: make(chan struct{})}, nil
}

// start sends the first request. The agent works in the directory its command
// started in, whose path the shell wrote to a file.
func (a *agentCommand) start(directory string) error {
	path, err := os.ReadFile(directory)
	if err != nil {
		return err
	}
	// The agent may write before it reads: waiting for its input here would
	// also stop reading its output.
	go func() {
		for {
			select {
			case line := <-a.outgoing:
				if _, err := a.in.Write(line); err != nil {
					return
				}
			case <-a.closed:
				return
			}
		}
	}()
	a.turn = acp.Start(acp.Options{
		Directory: strings.TrimSuffix(string(path), "\n"),
		Prompt:    a.prompt,
		Send: func(line []byte) {
			select {
			case a.outgoing <- line:
			case <-a.closed:
			}
		},
		Say:         func(text string) { a.show(text) },
		Message:     a.keep,
		Agent:       func(name string) { a.transcript.change(func(batch *conversations.Batch) { batch.Agent = name }) },
		Title:       func(title string) { a.transcript.change(func(batch *conversations.Batch) { batch.Title = title }) },
		Mask:        a.log.mask.replace,
		MaskedBytes: a.log.longestMasked,
		Tokens:      a.tokens,
	})
	return nil
}

func (a *agentCommand) show(text string) { _, _ = io.WriteString(a.shown, text) }

func (a *agentCommand) keep(message conversations.Message) {
	if message.Tool != nil {
		line := "[tool] " + message.Tool.Title
		if message.Tool.Status != "" {
			line += ": " + message.Tool.Status
		}
		a.show(line + "\n")
	}
	a.transcript.add(message)
}

func (a *agentCommand) closeInput() {
	a.close.Do(func() {
		close(a.closed)
		a.in.Close()
	})
}

// stopWhenAnswered closes stdin after the agent answers, then signals any
// remaining processes started by the command. The shell closes ended when
// the command exits.
func (a *agentCommand) stopWhenAnswered(shell int, earlier map[int]bool, ended <-chan struct{}) {
	select {
	case <-ended:
		return
	case <-a.turn.Answered():
	}
	a.closeInput()
	for _, signal := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		select {
		case <-ended:
			return
		case <-time.After(agentExitGrace):
		}
		for pid := range descendants(shell) {
			if !earlier[pid] {
				_ = syscall.Kill(pid, signal)
			}
		}
	}
}

// Write receives output of the command.
func (a *agentCommand) Write(p []byte) (int, error) {
	written := len(p)
	for len(p) > 0 {
		part, rest, complete := bytes.Cut(p, []byte("\n"))
		p = rest
		if !a.skipping && len(a.rest)+len(part) > maxAgentLine {
			a.skipping, a.rest = true, nil
			a.show(fmt.Sprintf("[ordos] skipped an agent message larger than %d MiB\n", maxAgentLine>>20))
		}
		if !a.skipping {
			a.rest = append(a.rest, part...)
		}
		if complete {
			a.receive()
		}
	}
	return written, nil
}

func (a *agentCommand) flushPartialLine() {
	a.receive()
	a.shown.flushPartialLine()
}

func (a *agentCommand) receive() {
	line := a.rest
	a.rest = nil
	if a.skipping {
		a.skipping = false
		return
	}
	if len(bytes.TrimSpace(line)) > 0 && !a.turn.Receive(line) {
		// A wrapper may print its own output before starting the agent.
		a.show(string(line) + "\n")
	}
}

// end finalizes the conversation. A completed ACP turn counts as success
// regardless of the process exit status.
func (a *agentCommand) end(errs io.Writer, status int) int {
	a.turn.End()
	a.shown.flushPartialLine()
	reason, err := a.turn.Result()
	if a.tokens {
		a.reportTokens(errs, err == nil)
	}
	switch {
	case errors.Is(err, acp.ErrUnanswered):
		a.log.writeDiagnostic(errs, a.index, err.Error())
		return max(status, 1)
	case err != nil:
		a.log.writeDiagnostic(errs, a.index, err.Error())
		return 1
	}
	a.transcript.change(func(batch *conversations.Batch) { batch.StopReason = reason })
	if reason != acp.EndTurn {
		a.log.writeDiagnostic(errs, a.index, "the agent stopped before the end of its work: "+reason)
		return 1
	}
	return 0
}

// reportTokens sends usage even if the agent failed or was stopped.
// A rejected report does not fail the job.
func (a *agentCommand) reportTokens(errs io.Writer, answered bool) {
	consumed := a.turn.Tokens()
	if len(consumed) == 0 && answered {
		a.log.writeDiagnostic(errs, a.index, "the agent did not report token usage")
	}
	for _, err := range a.log.reportTokens(consumed) {
		a.log.writeDiagnostic(errs, a.index, err.Error())
	}
}
