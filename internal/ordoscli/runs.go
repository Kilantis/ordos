package ordoscli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"

	"code.kilantis.com/ordos/internal/api"
)

// startRun starts a run of a workflow over an element.
func startRun(ctx context.Context, c *client, out io.Writer, p *parser) error {
	element := p.flags.String("element", "", "element type")
	id := p.flags.String("id", "", "element identifier")
	event := p.flags.String("event", "", "event name")
	body := p.flags.String("body", "", "file containing the event body")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	request := api.StartRun{
		Workflow: named[0],
		Element:  api.Element{Type: *element, ID: *id},
	}
	if request.Event, err = readEvent(*event, *body); err != nil {
		return err
	}
	var run api.Run
	if err := c.call(ctx, http.MethodPost, []string{"runs"}, nil, request, &run); err != nil {
		return err
	}
	return writeRun(out, run)
}

// readEvent gives the event the flags describe, if any. The engine validates it.
func readEvent(name, body string) (*api.RunEvent, error) {
	if name == "" && body == "" {
		return nil, nil
	}
	event := &api.RunEvent{Name: name}
	if body == "" {
		return event, nil
	}
	content, err := readInlineFile(body)
	if err != nil {
		return nil, fmt.Errorf("reading event body: %w", err)
	}
	event.Content = content
	return event, nil
}

const maxInlineBytes = 64 << 10

// readInlineFile reads a file whose content goes inside a request.
func readInlineFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, maxInlineBytes+1))
	if err == nil && len(content) > maxInlineBytes {
		err = fmt.Errorf("%s exceeds the 64 KiB inline limit", path)
	}
	return string(content), err
}

// runPages lists runs, or trials.
type runPages struct{ trials bool }

// list displays one filtered page and a continuation cursor, keeping output
// and memory bounded as the project's run history grows.
func (r runPages) list(ctx context.Context, c *client, out io.Writer, p *parser) error {
	workflow := p.flags.String("workflow", "", "filter by workflow")
	element := p.flags.String("element", "", "filter by element type (requires --id)")
	id := p.flags.String("id", "", "filter by element identifier (requires --element)")
	var states words
	p.flags.Var(&states, "state", "filter by state (repeat for multiple states)")
	limit := p.flags.Int("limit", 0, "maximum runs per page")
	cursor := p.flags.String("cursor", "", "continuation cursor from the previous page")
	path, draft := "runs", ""
	if r.trials {
		path = "trials"
		p.flags.StringVar(&draft, "draft", "", "filter by draft")
	}
	if _, err := p.read(0); err != nil {
		return err
	}
	query := url.Values{}
	setQueryValue(query, "draft", draft)
	setQueryValue(query, "workflow", *workflow)
	setQueryValue(query, "element", *element)
	setQueryValue(query, "id", *id)
	setQueryValue(query, "cursor", *cursor)
	for _, state := range states {
		query.Add("state", state)
	}
	if p.flagProvided("limit") {
		query.Set("limit", strconv.Itoa(*limit))
	}
	var page api.RunList
	if err := c.call(ctx, http.MethodGet, []string{path}, query, nil, &page); err != nil {
		return err
	}
	return writeRuns(out, page, showFilters(draft, *workflow, *element, *id, states))
}

// readRun displays the run's current state.
func readRun(ctx context.Context, c *client, out io.Writer, p *parser) error {
	named, err := p.read(1)
	if err != nil {
		return err
	}
	var run api.Run
	if err := c.call(ctx, http.MethodGet, []string{"runs", named[0]}, nil, nil, &run); err != nil {
		return err
	}
	return writeRun(out, run)
}

// listRunJobs displays one page with execution IDs usable by ordos log.
func listRunJobs(ctx context.Context, c *client, out io.Writer, p *parser) error {
	limit := p.flags.Int("limit", 0, "maximum job executions per page")
	cursor := p.flags.String("cursor", "", "continuation cursor from the previous page")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	query := url.Values{}
	setQueryValue(query, "cursor", *cursor)
	if p.flagProvided("limit") {
		query.Set("limit", strconv.Itoa(*limit))
	}
	var page api.JobList
	if err := c.call(ctx, http.MethodGet, []string{"runs", named[0], "jobs"}, query, nil, &page); err != nil {
		return err
	}
	return writeRunJobs(out, page, named[0])
}

// readRunEvents displays one page of engine events and its cursor. Repeated
// step entries can grow the event log beyond the workflow definition's size, so
// do not fetch it all.
func readRunEvents(ctx context.Context, c *client, out io.Writer, p *parser) error {
	limit := p.flags.Int("limit", 0, "maximum events per page")
	cursor := p.flags.String("cursor", "", "continuation cursor from the previous page")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	query := url.Values{}
	setQueryValue(query, "cursor", *cursor)
	if p.flagProvided("limit") {
		query.Set("limit", strconv.Itoa(*limit))
	}
	var page api.RunEvents
	if err := c.call(ctx, http.MethodGet, []string{"runs", named[0], "events"}, query, nil, &page); err != nil {
		return err
	}
	return writeRunEvents(out, page, named[0])
}

// stopRun permanently cancels a queued, running or paused run.
func stopRun(ctx context.Context, c *client, out io.Writer, p *parser) error {
	named, err := p.read(1)
	if err != nil {
		return err
	}
	if err := c.call(ctx, http.MethodPost, []string{"runs", named[0] + ":stop"}, nil, nil, nil); err != nil {
		return err
	}
	return writeLine(out, "run "+named[0]+" cancelled")
}

func pauseRun(ctx context.Context, c *client, out io.Writer, p *parser) error {
	named, err := p.read(1)
	if err != nil {
		return err
	}
	if err := c.call(ctx, http.MethodPost, []string{"runs", named[0] + ":pause"}, nil, nil, nil); err != nil {
		return err
	}
	return writeLine(out, "run "+named[0]+" paused")
}

// resumeRun resumes a paused run.
func resumeRun(ctx context.Context, c *client, out io.Writer, p *parser) error {
	named, err := p.read(1)
	if err != nil {
		return err
	}
	if err := c.call(ctx, http.MethodPost, []string{"runs", named[0] + ":resume"}, nil, nil, nil); err != nil {
		return err
	}
	return writeLine(out, "run "+named[0]+" resumed")
}

// forgetRunHistory deletes a run's object, knowledge entry and memory activity.
func forgetRunHistory(ctx context.Context, c *client, out io.Writer, p *parser) error {
	named, err := p.read(1)
	if err != nil {
		return err
	}
	if err := c.call(ctx, http.MethodDelete, []string{"runs", named[0], "activity"}, nil, nil, nil); err != nil {
		return err
	}
	return writeLine(out, "history forgotten for run "+named[0])
}

// stopStep stops the current step and ends its run as failed. Omitted grace uses
// the run's captured setting; "0s" requests the runner's minimum grace.
// Send a grace pointer only for a nonempty value to preserve that distinction.
func stopStep(ctx context.Context, c *client, out io.Writer, p *parser) error {
	grace := p.flags.String("grace", "", "stop grace, e.g. 20s or 2m (default: run setting; 0s: runner minimum)")
	named, err := p.read(2)
	if err != nil {
		return err
	}
	request := api.StopStep{}
	if *grace != "" {
		request.Grace = grace
	}
	at := []string{"runs", named[0], "steps", named[1] + ":stop"}
	if err := c.call(ctx, http.MethodPost, at, nil, request, nil); err != nil {
		return err
	}
	return writeLine(out, "step "+named[1]+" stopped for run "+named[0])
}

// setQueryValue sets a query parameter only when its value is nonempty.
func setQueryValue(query url.Values, name, value string) {
	if value != "" {
		query.Set(name, value)
	}
}
