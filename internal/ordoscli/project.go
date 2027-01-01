package ordoscli

import (
	"context"
	"io"
	"net/http"

	"code.kilantis.com/ordos/internal/api"
)

// pauseWorkflow pauses scheduling while allowing current jobs to finish.
func pauseWorkflow(ctx context.Context, c *client, out io.Writer, p *parser) error {
	named, err := p.read(1)
	if err != nil {
		return err
	}
	if err := c.call(ctx, http.MethodPost, []string{"workflows", named[0] + ":pause"}, nil, nil, nil); err != nil {
		return err
	}
	return writeLine(out, "workflow "+named[0]+" paused")
}

// resumeWorkflow resumes scheduling for a paused workflow.
func resumeWorkflow(ctx context.Context, c *client, out io.Writer, p *parser) error {
	named, err := p.read(1)
	if err != nil {
		return err
	}
	if err := c.call(ctx, http.MethodPost, []string{"workflows", named[0] + ":resume"}, nil, nil, nil); err != nil {
		return err
	}
	return writeLine(out, "workflow "+named[0]+" resumed")
}

// stopWorkflow permanently cancels all unfinished runs of the workflow.
func stopWorkflow(ctx context.Context, c *client, out io.Writer, p *parser) error {
	named, err := p.read(1)
	if err != nil {
		return err
	}
	if err := c.call(ctx, http.MethodPost, []string{"workflows", named[0] + ":stop"}, nil, nil, nil); err != nil {
		return err
	}
	return writeLine(out, "runs cancelled for workflow "+named[0])
}

// standby stops admission and displays the resulting status from the same response.
func standby(ctx context.Context, c *client, out io.Writer, p *parser) error {
	force := p.flags.Bool("force", false, "stop active jobs before entering standby")
	if _, err := p.read(0); err != nil {
		return err
	}
	var status api.Status
	if err := c.call(ctx, http.MethodPost, []string{"project:standby"}, nil, api.Standby{Force: *force}, &status); err != nil {
		return err
	}
	return writeStatus(out, status)
}

// resumeProject resumes admission without resetting counters and displays the status.
func resumeProject(ctx context.Context, c *client, out io.Writer, p *parser) error {
	if _, err := p.read(0); err != nil {
		return err
	}
	var status api.Status
	if err := c.call(ctx, http.MethodPost, []string{"project:resume"}, nil, nil, &status); err != nil {
		return err
	}
	return writeStatus(out, status)
}

// readHealth displays component health. An unhealthy component in a successful
// response still exits zero; monitoring must inspect the output. Nonzero exits
// indicate a failed request.
func readHealth(ctx context.Context, c *client, out io.Writer, p *parser) error {
	if _, err := p.read(0); err != nil {
		return err
	}
	var page api.HealthPage
	if err := c.call(ctx, http.MethodGet, []string{"health"}, nil, nil, &page); err != nil {
		return err
	}
	if err := writeFields(out, []field{{"up", showBool(page.Up)}}); err != nil {
		return err
	}
	if err := writeLine(out, ""); err != nil {
		return err
	}
	rows := make([][]string, 0, len(page.Components))
	for _, component := range page.Components {
		rows = append(rows, []string{component.Name, showBool(component.Up)})
	}
	return writeTable(out, []string{"COMPONENT", "UP"}, rows)
}
