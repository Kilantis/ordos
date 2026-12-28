package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"code.kilantis.com/ordos/internal/cliargs"
)

// showBrief prints what precedes the prompts of the job, or the steps and jobs
// of its workflow.
func showBrief(ctx context.Context, h *host, args []string, out, errs io.Writer) int {
	flags := flag.NewFlagSet("brief", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	whole := flags.Bool("workflow", false, "list the steps and jobs of the workflow instead")
	run := func() error {
		positional, err := cliargs.Parse(flags, args)
		if err != nil {
			return err
		}
		if len(positional) > 0 {
			return fmt.Errorf("unexpected argument %q", positional[0])
		}
		query := url.Values{}
		if *whole {
			query.Set("workflow", "true")
		}
		request, err := h.newRequest(ctx, http.MethodGet, "brief", query, nil)
		if err != nil {
			return err
		}
		response, err := h.send(request)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		var answer struct{ Text string }
		if err := json.NewDecoder(response.Body).Decode(&answer); err != nil {
			return fmt.Errorf("reading the brief: %w", err)
		}
		if answer.Text == "" {
			return fmt.Errorf("the server returned an empty brief")
		}
		_, err = io.WriteString(out, answer.Text)
		return err
	}
	return finishCommand(run(), "brief", "ordosw brief [--workflow]", flags, out, errs)
}
