package ordoscli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/execution/protocol"
)

// logPollInterval polls idle logs once per second, balancing request traffic
// against the delay before new output appears.
const logPollInterval = time.Second

// readLog streams available pages without loading the whole log. Follow mode
// polls until all retained records are read and the log is closed.
// The run and execution IDs keep every page on the same attempt.
func readLog(ctx context.Context, c *client, out io.Writer, p *parser) error {
	follow := p.flags.Bool("follow", false, "poll for new records until the log is closed")
	named, err := p.read(2)
	if err != nil {
		return err
	}
	at := []string{"runs", named[0], "jobs", named[1], "logs"}
	after := 0
	// Later records contain command indexes only; retain names from the opening record.
	var commands []string
	for {
		query := url.Values{}
		if after > 0 {
			query.Set("after", strconv.Itoa(after))
		}
		var page api.Log
		if err := c.call(ctx, http.MethodGet, at, query, nil, &page); err != nil {
			return err
		}
		if page.First > after {
			if err := writeLine(out, fmt.Sprintf("! earlier log records were removed; continuing at offset %d", page.First)); err != nil {
				return err
			}
		}
		for _, record := range page.Records {
			if record.Type == protocol.JobRecord {
				commands = record.Commands
			}
			if err := writeRecord(out, record, commands); err != nil {
				return err
			}
		}
		if page.Next > after {
			after = page.Next
			continue
		}
		// Drain remaining pages before stopping, even when the log is closed.
		if page.Closed || page.Archived || !*follow {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(logPollInterval):
		}
	}
}

// writeRecord displays attempt metadata, commands, output and timing. Unknown
// types are shown by name so records from newer servers do not disappear silently.
func writeRecord(out io.Writer, record protocol.Record, commands []string) error {
	switch record.Type {
	case protocol.JobRecord:
		return writeLine(out, fmt.Sprintf("attempt %d, started %s", record.Attempt, showTime(record.Started)))
	case protocol.CommandRecord:
		return writeLine(out, "$ "+commandAt(commands, record.Command))
	case protocol.OutputRecord:
		if record.Stream == protocol.Err {
			return writeLine(out, "! "+record.Text)
		}
		return writeLine(out, "  "+record.Text)
	case protocol.CommandStatsRecord:
		durationMillis := int64(0)
		if record.DurationMillis != nil {
			durationMillis = *record.DurationMillis
		}
		return writeLine(out, fmt.Sprintf("= %dms", durationMillis))
	}
	return writeLine(out, "? "+string(record.Type))
}

// commandAt falls back to an index when the opening record's command list is unavailable.
func commandAt(commands []string, at int) string {
	if at < 0 || at >= len(commands) {
		return "command " + strconv.Itoa(at)
	}
	return commands[at]
}

// listTriggerCalls displays one page and its continuation cursor to keep memory bounded.
func listTriggerCalls(ctx context.Context, c *client, out io.Writer, p *parser) error {
	search := p.flags.String("search", "", "match endpoint, path, faults or trigger identities")
	result := p.flags.String("result", "", "filter started, none or fault results")
	limit := p.flags.Int("limit", 0, "maximum calls per page")
	cursor := p.flags.String("cursor", "", "continuation cursor from the previous page")
	if _, err := p.read(0); err != nil {
		return err
	}
	query := url.Values{}
	setQueryValue(query, "search", *search)
	setQueryValue(query, "result", *result)
	setQueryValue(query, "cursor", *cursor)
	if p.flagProvided("limit") {
		query.Set("limit", strconv.Itoa(*limit))
	}
	var page api.TriggerCallList
	if err := c.call(ctx, http.MethodGet, []string{"triggers", "calls"}, query, nil, &page); err != nil {
		return err
	}
	rows := make([][]string, 0, len(page.Calls))
	for _, call := range page.Calls {
		rows = append(rows, []string{call.ID, showTime(call.At), call.Path, triggerCallSummary(call)})
	}
	if err := writeTable(out, []string{"ID", "AT", "PATH", "TRIGGERED"}, rows); err != nil {
		return err
	}
	var repeated []string
	if *search != "" {
		repeated = append(repeated, showFlag("search", *search))
	}
	if *result != "" {
		repeated = append(repeated, showFlag("result", *result))
	}
	return writeNext(out, strings.Join(repeated, " "), page.Next)
}

func triggerCallSummary(call api.TriggerCall) string {
	if call.Fault != "" {
		return call.Fault
	}
	var summaries []string
	for _, result := range call.Triggered {
		target := result.Workflow
		if target == "" {
			target = result.Trigger
		}
		if result.Element != nil {
			target += " " + result.Element.Type + "/" + result.Element.ID
		}
		var outcome []string
		if result.Run != "" {
			outcome = append(outcome, result.Run)
		}
		if result.Fault != "" {
			outcome = append(outcome, result.Fault)
		}
		if len(outcome) == 0 {
			if result.Matched {
				outcome = append(outcome, "matched")
			} else {
				outcome = append(outcome, "not matched")
			}
		}
		summaries = append(summaries, target+": "+strings.Join(outcome, ", "))
	}
	return strings.Join(summaries, "; ")
}
