package ordoscli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"code.kilantis.com/ordos/internal/api"
)

// selftestPollInterval polls a running check once per second. A check starts
// containers and takes as long as an image pull and two jobs; polling keeps the
// request short instead of holding a connection open for minutes.
const selftestPollInterval = time.Second

// defaultSelftestWait bounds how long the command waits before returning what
// it has. The server settles the check on its own schedule; leaving early stops
// the wait, not the check.
const defaultSelftestWait = 15 * time.Minute

// startSelftest checks the installation and waits for its verdict, displaying
// each link of the chain. A failed check exits nonzero so scripts can branch on
// it; a check that could not be started is an ordinary command failure.
func startSelftest(ctx context.Context, c *client, out io.Writer, p *parser) error {
	wait := p.flags.Duration("timeout", defaultSelftestWait, "how long to wait for the check before returning what it shows")
	noWait := p.flags.Bool("no-wait", false, "start the check and return its identifier without waiting")
	if _, err := p.read(0); err != nil {
		return err
	}
	var report api.SelftestReport
	if err := c.call(ctx, http.MethodPost, []string{"project:selftest"}, nil, nil, &report); err != nil {
		return err
	}
	if *noWait && report.State == "running" {
		if err := writeLine(out, "check "+oneLine(report.ID)+" started"); err != nil {
			return err
		}
		return writeSelftest(out, report)
	}
	report, err := awaitSelftest(ctx, c, report, *wait)
	if err != nil {
		return err
	}
	return showSelftestResult(out, report)
}

// readSelftest displays the latest check without starting another.
func readSelftest(ctx context.Context, c *client, out io.Writer, p *parser) error {
	if _, err := p.read(0); err != nil {
		return err
	}
	var report api.SelftestReport
	if err := c.call(ctx, http.MethodGet, []string{"project", "selftest"}, nil, nil, &report); err != nil {
		return err
	}
	return showSelftestResult(out, report)
}

// awaitSelftest polls until the check settles or the wait elapses. Reading the
// report again is always possible, so a timed-out wait is not an error here.
func awaitSelftest(ctx context.Context, c *client, report api.SelftestReport, wait time.Duration) (api.SelftestReport, error) {
	waitCtx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	for report.State == "running" {
		select {
		case <-waitCtx.Done():
			return report, ctx.Err()
		case <-time.After(selftestPollInterval):
		}
		var latest api.SelftestReport
		if err := c.call(waitCtx, http.MethodGet, []string{"project", "selftest"}, nil, nil, &latest); err != nil {
			if waitCtx.Err() != nil {
				return report, ctx.Err()
			}
			return report, err
		}
		if latest.ID != report.ID {
			return report, errors.New("another installation check replaced this one before it finished; ordos project selftest status shows the newer check")
		}
		report = latest
	}
	return report, nil
}

// showSelftestResult displays a report and fails the command for a check that
// did not pass, so a nonzero exit means a broken installation rather than a
// broken request.
func showSelftestResult(out io.Writer, report api.SelftestReport) error {
	if err := writeSelftest(out, report); err != nil {
		return err
	}
	switch report.State {
	case "passed":
		return nil
	case "running":
		return errors.New("the installation check is still running; read it again with: ordos project selftest status")
	case "interrupted":
		return errors.New("the installation check was interrupted before it finished")
	default:
		return errors.New("the installation check failed; see the stages above")
	}
}

// writeSelftest displays a report's identity, its stages and what remains.
func writeSelftest(out io.Writer, report api.SelftestReport) error {
	fields := []field{
		{"check", report.ID},
		{"state", report.State},
		{"image", report.Image},
		{"started", showTime(report.StartedAt)},
	}
	if report.EndedAt != nil {
		fields = append(fields, field{"ended", showTime(*report.EndedAt)})
	}
	if !report.Removed && report.State != "running" {
		fields = append(fields, field{"cleanup", removalSummary(report)})
	}
	if err := writeFields(out, fields); err != nil {
		return err
	}
	if err := writeLine(out, ""); err != nil {
		return err
	}
	rows := make([][]string, 0, len(report.Stages))
	for _, stage := range report.Stages {
		rows = append(rows, []string{stage.Name, stage.State, stage.Detail})
	}
	return writeTable(out, []string{"STAGE", "STATE", "DETAIL"}, rows)
}

// removalSummary describes an incomplete cleanup for an operator who has to
// finish it by hand.
func removalSummary(report api.SelftestReport) string {
	if report.RemovalDetail != "" {
		return fmt.Sprintf("incomplete: %s", report.RemovalDetail)
	}
	return "incomplete"
}
