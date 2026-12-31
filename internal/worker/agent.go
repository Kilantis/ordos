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

// maxAgentLine bounds what the worker keeps of one message of an agent, which
// can hold a whole file.
const maxAgentLine = 32 << 20

// agentExitGrace is how long an agent that answered its prompt has to end once
// its input is closed, and then once it is asked to stop. Tests shorten it.
var agentExitGrace = 10 * time.Second

// agentCommand instructs an agent on the standard streams of its command.
// Writing to it is receiving the command's output.
type agentCommand struct {
	log    *recorder
	index  int
	prompt string
	// tokens reports the consumption that the agent sends.
	tokens bool
	// shown receives what the log shows of the command.
	shown      *commandStream
	transcript *transcript
	turn       *acp.Turn

	// in is the command's standard input. It is also open for reading, so that
	// writing to an agent that is gone does not fail.
	in       *os.File
	outgoing chan []byte
	closed   chan struct{}
	close    sync.Once

	// rest is an incomplete line, and skipping says that its beginning was
	// dropped for its size.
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

// stopWhenAnswered ends an agent that answered: closing its input tells it that
// nothing follows, and what then stays is stopped. ended is closed when the
// command has ended.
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
			a.show(fmt.Sprintf("[ordos] left out a message of the agent of more than %d MiB\n", maxAgentLine>>20))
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
		// What starts the agent may write before it does.
		a.show(string(line) + "\n")
	}
}

// end completes the conversation once the output has been read. It returns the
// status of the command: success is an agent that finished its work, however
// its process ended.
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

// reportTokens reports what the agent consumed, even when it failed or was
// stopped. The job goes on without the reports that ordos does not accept.
func (a *agentCommand) reportTokens(errs io.Writer, answered bool) {
	consumed := a.turn.Tokens()
	if len(consumed) == 0 && answered {
		a.log.writeDiagnostic(errs, a.index, "the agent did not send its token consumption")
	}
	for _, err := range a.log.reportTokens(consumed) {
		a.log.writeDiagnostic(errs, a.index, err.Error())
	}
}
