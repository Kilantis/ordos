package worker

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/memoryguard"
)

// jobShell keeps shell variables, functions and the working directory between
// commands. A separate pipe reports boundaries without mixing them into logs.
type jobShell struct {
	guard   *memoryguard.Guard
	cmd     *exec.Cmd
	dir     string
	control *os.File
	events  chan string
	done    chan struct{}
	err     error
	exited  bool
}

func shellQuote(text string) string {
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}

func (s *jobShell) start(ctx context.Context, job job) error {
	dir, err := os.MkdirTemp("", "ordos-shell-")
	if err != nil {
		return err
	}
	s.dir, err = filepath.Abs(dir)
	if err != nil {
		return err
	}
	var script strings.Builder
	for index, command := range job.Commands {
		prefix := filepath.Join(s.dir, strconv.Itoa(index))
		prompt := promptFor(job.Prompts, index)
		agent := prompt != nil && prompt.Input == protocol.PromptOverACP
		if prompt != nil && prompt.Input == protocol.PromptInEnv {
			command = strings.ReplaceAll(command, protocol.PromptMarker, `"$`+protocol.PromptVariable+`"`)
		}
		if err := os.WriteFile(prefix+".sh", []byte(command+"\n"), 0600); err != nil {
			return err
		}
		script.WriteString("IFS= read -r _ordos_next <&4 || exit\nexec > " +
			shellQuote(prefix+".out") + " 2> " + shellQuote(prefix+".err") + "\n")
		if agent {
			script.WriteString("pwd -P > " + shellQuote(prefix+".cwd") + "\n")
		}
		script.WriteString("printf 'start\\n' >&3\n")
		if prompt != nil && prompt.Input == protocol.PromptInEnv {
			script.WriteString("export ORDOS_PROMPT=" + shellQuote(job.Brief+prompt.Body) + "\n")
		}
		script.WriteString(". " + shellQuote(prefix+".sh"))
		if prompt != nil && prompt.Input == protocol.PromptOnStdin {
			if err := os.WriteFile(prefix+".in", []byte(job.Brief+prompt.Body), 0600); err != nil {
				return err
			}
		}
		if agent || prompt != nil && prompt.Input == protocol.PromptOnStdin {
			script.WriteString(" < " + shellQuote(prefix+".in"))
		}
		script.WriteString("\n_ordos_status=$?\n")
		if prompt != nil && prompt.Input == protocol.PromptInEnv {
			script.WriteString("unset ORDOS_PROMPT\n")
		}
		// The ACP response determines whether an agent command succeeded.
		if !agent {
			if index == len(job.Commands)-1 {
				script.WriteString("exit \"$_ordos_status\"\n")
			} else {
				script.WriteString("[ \"$_ordos_status\" -eq 0 ] || exit \"$_ordos_status\"\n")
			}
		}
		script.WriteString("exec >/dev/null 2>/dev/null\nprintf '%s\\n' \"$_ordos_status\" >&3\n")
	}
	statusRead, statusWrite, err := os.Pipe()
	if err != nil {
		return err
	}
	defer statusWrite.Close()
	controlRead, controlWrite, err := os.Pipe()
	if err != nil {
		statusRead.Close()
		return err
	}
	defer controlRead.Close()
	s.control = controlWrite
	scriptPath := filepath.Join(s.dir, "job.sh")
	if err := os.WriteFile(scriptPath, []byte(script.String()), 0600); err != nil {
		statusRead.Close()
		return err
	}
	s.cmd = exec.CommandContext(ctx, "sh", scriptPath)
	workdir, err := os.Getwd()
	if err != nil {
		statusRead.Close()
		return err
	}
	s.cmd.Env = append(commandEnvironment(job.Environment), "ORDOS_OBJECTS_STATE="+filepath.Join(workdir, ".ordos", "objects"))
	// Keep a nil interface so os/exec supplies /dev/null when no input is given.
	if job.In != nil {
		s.cmd.Stdin = job.In
	}
	s.cmd.ExtraFiles = []*os.File{statusWrite, controlRead}
	s.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	s.cmd.Cancel = stopper(s.cmd)
	if err := s.cmd.Start(); err != nil {
		statusRead.Close()
		return err
	}
	if err := s.guard.ProtectShell(s.cmd.Process.Pid); err != nil {
		s.control.Close()
		_ = s.cmd.Process.Kill()
		_ = s.cmd.Wait()
		statusRead.Close()
		return fmt.Errorf("protect job shell: %w", err)
	}
	s.events = make(chan string, 1)
	s.done = make(chan struct{})
	go func() {
		s.err = s.cmd.Wait()
		close(s.done)
		statusRead.Close()
	}()
	go func() {
		defer close(s.events)
		scanner := bufio.NewScanner(statusRead)
		for scanner.Scan() {
			select {
			case s.events <- scanner.Text():
			case <-s.done:
				return
			}
		}
	}()
	return nil
}

func (s *jobShell) close() {
	if s.control != nil {
		s.control.Close()
		s.control = nil
	}
	if s.done != nil {
		<-s.done
	}
	if s.dir != "" {
		os.RemoveAll(s.dir)
		s.dir = ""
	}
}

func (s *jobShell) event(ctx context.Context) (string, int, error) {
	select {
	case event, ok := <-s.events:
		if ok {
			return event, 0, nil
		}
	case <-s.done:
	}
	<-s.done
	s.exited = true
	code, err := statusOf(ctx, s.err)
	return "", code, err
}

func (s *jobShell) run(ctx context.Context, job job, log *recorder, index int, command string) (int, error) {
	if s.cmd == nil {
		if err := s.start(ctx, job); err != nil {
			return statusOf(ctx, err)
		}
	}
	prefix := filepath.Join(s.dir, strconv.Itoa(index))
	var agent *agentCommand
	var output commandOutput
	if prompt := promptFor(job.Prompts, index); prompt != nil && prompt.Input == protocol.PromptOverACP {
		var err error
		if agent, err = newAgentCommand(job, log, index, job.Brief+prompt.Body, prefix+".in"); err != nil {
			return 0, err
		}
		defer agent.closeInput()
		output = agent
	} else {
		output = log.streamFor(job.Out, index, protocol.Out)
	}
	out, err := openCommandFIFO(prefix+".out", output)
	if err != nil {
		return 0, err
	}
	errs, err := openCommandFIFO(prefix+".err", log.streamFor(job.Errs, index, protocol.Err))
	if err != nil {
		out.close()
		return 0, err
	}
	var earlier map[int]bool
	if agent != nil {
		earlier = descendants(s.cmd.Process.Pid)
	}
	if _, err := io.WriteString(s.control, "go\n"); err != nil {
		out.close()
		errs.close()
		return statusOf(ctx, err)
	}
	event, code, err := s.event(ctx)
	out.file.Close()
	errs.file.Close()
	if event != "start" && agent != nil {
		out.to = agent.shown
		agent = nil
	}
	if agent != nil {
		if err := agent.start(prefix + ".cwd"); err != nil {
			out.from.Close()
			errs.from.Close()
			return 0, err
		}
	}
	go out.copyOutput()
	go errs.copyOutput()
	stopFlush := log.startPeriodicFlush()
	defer stopFlush()
	if event == "start" {
		ended, supervision := make(chan struct{}), sync.WaitGroup{}
		if agent != nil {
			supervision.Go(func() { agent.stopWhenAnswered(s.cmd.Process.Pid, earlier, ended) })
		}
		event, code, err = s.event(ctx)
		close(ended)
		supervision.Wait()
		if event != "" {
			code, err = strconv.Atoi(event)
		}
	}
	if agent != nil {
		// Reading the output may be waiting to write an answer.
		agent.closeInput()
	}
	stdoutOpen, stderrOpen := out.end(), errs.end()
	if agent != nil && err == nil {
		code = agent.end(job.Errs, code)
	}
	if (stdoutOpen || stderrOpen) && ctx.Err() == nil {
		log.writeDiagnostic(job.Errs, index, fmt.Sprintf(
			"job %s: command %s: descendants still hold output pipes; further output will not be logged",
			job.Name, command))
	}
	return code, err
}

// A temporary read/write descriptor keeps the FIFO open until the shell has
// opened its writer and reported the command start.
func openCommandFIFO(path string, to commandOutput) (*commandPipe, error) {
	if err := syscall.Mkfifo(path, 0600); err != nil {
		return nil, err
	}
	hold, err := os.OpenFile(path, os.O_RDWR|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	from, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0600)
	if err != nil {
		hold.Close()
		return nil, err
	}
	capacity, err := pipeCapacity(from)
	if err != nil {
		hold.Close()
		from.Close()
		return nil, err
	}
	return &commandPipe{file: hold, from: from, to: to, capacity: capacity, stopped: make(chan struct{})}, nil
}
