package ordoscli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"code.kilantis.com/ordos/internal/api"
)

// startTrial runs a workflow of a draft, one of its steps or one of its jobs.
func startTrial(ctx context.Context, c *client, out io.Writer, p *parser) error {
	request := api.NewTrial{}
	p.flags.StringVar(&request.Draft, "draft", "", "draft to run (required)")
	p.flags.StringVar(&request.Step, "step", "", "run this step alone")
	p.flags.StringVar(&request.Job, "job", "", "run this job alone")
	p.flags.StringVar(&request.Element.Type, "element", "", "type of the element the jobs are told they work on")
	p.flags.StringVar(&request.Element.ID, "id", "", "identifier of that element")
	p.flags.BoolVar(&request.CopyContext, "copy-context", false, "start with the memory and files the element has now")
	event := p.flags.String("event", "", "event name")
	body := p.flags.String("body", "", "file containing the event body")
	replay := p.flags.String("replay", "", "take the inputs of this past run")
	visit := p.flags.Int("visit", 0, "with --replay, step entry whose inputs to take (default: the last visit to the step tried)")
	var mocks words
	p.flags.Var(&mocks, "mock", "replace a command of a job by a script, as `job:number=file`; repeat for several commands")
	var arms words
	p.flags.Var(&arms, "arm", "run in this arm of an experiment, as `experiment=arm`; repeat for several experiments")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	request.Workflow = named[0]
	if request.Draft == "" {
		return &mistyped{err: errors.New("--draft is required")}
	}
	if *visit != 0 && *replay == "" {
		return &mistyped{err: errors.New("--visit needs --replay")}
	}
	if *replay != "" {
		request.Replay = &api.TrialReplay{Run: *replay, StepEntry: *visit}
	}
	input, err := readEvent(*event, *body)
	if err != nil {
		return err
	}
	if input != nil {
		request.Events = []api.RunEvent{*input}
	}
	for _, text := range mocks {
		mock, err := readMock(text)
		if err != nil {
			return err
		}
		request.Mocks = append(request.Mocks, mock)
	}
	for _, text := range arms {
		experiment, arm, named := strings.Cut(text, "=")
		if !named || experiment == "" || arm == "" {
			return &mistyped{err: fmt.Errorf("--arm %s: write <experiment>=<arm>", text)}
		}
		if request.Arms == nil {
			request.Arms = make(map[string]string)
		}
		if _, exists := request.Arms[experiment]; exists {
			return &mistyped{err: fmt.Errorf("more than one --arm for experiment %q", experiment)}
		}
		request.Arms[experiment] = arm
	}
	var run api.Run
	if err := c.call(ctx, http.MethodPost, []string{"trials"}, nil, request, &run); err != nil {
		return err
	}
	return writeRun(out, run)
}

func readMock(text string) (api.CommandMock, error) {
	place, path, named := strings.Cut(text, "=")
	job, number, numbered := strings.Cut(place, ":")
	command, err := strconv.Atoi(number)
	if !named || !numbered || command < 1 || err != nil || job == "" || path == "" {
		return api.CommandMock{}, &mistyped{err: fmt.Errorf("--mock %s: write <job>:<number>=<file>, with commands numbered from 1", text)}
	}
	script, err := readInlineFile(path)
	if err != nil {
		return api.CommandMock{}, fmt.Errorf("script of --mock %s: %w", place, err)
	}
	return api.CommandMock{Job: job, Command: command, Run: script}, nil
}
