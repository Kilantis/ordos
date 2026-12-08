package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"

	"code.kilantis.com/ordos/internal/worker"
)

// runVariable reads a variable the job declaration names. Without --out the
// value goes to stdout, so a command can capture it directly.
func runVariable(ctx context.Context, h *host, args []string, out io.Writer, errs io.Writer) int {
	if len(args) == 0 || args[0] != "get" {
		fmt.Fprintln(errs, "usage: ordosw variable get <name> [--out <path>] [--mode 0644]")
		return failureExitCode
	}
	flags := flag.NewFlagSet("ordosw variable get", flag.ContinueOnError)
	flags.SetOutput(errs)
	destination := flags.String("out", "", "write the value to this file instead of standard output")
	mode := flags.String("mode", "0644", "file permissions in octal, with --out")
	values, err := parseFlags(flags, args[1:])
	if err != nil {
		return failureExitCode
	}
	if len(values) != 1 {
		fmt.Fprintln(errs, "variable name required")
		return failureExitCode
	}
	bits, err := strconv.ParseUint(*mode, 8, 9)
	if err != nil {
		fmt.Fprintln(errs, "mode must be an octal permission value between 0000 and 0777")
		return failureExitCode
	}
	request, err := h.newRequest(ctx, http.MethodGet, "variable", url.Values{"name": {values[0]}}, nil)
	if err != nil {
		fmt.Fprintln(errs, err)
		return failureExitCode
	}
	response, err := h.send(request)
	if err != nil {
		fmt.Fprintln(errs, err)
		return failureExitCode
	}
	defer response.Body.Close()
	var variable struct {
		Value string `json:"value"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&variable); err != nil {
		fmt.Fprintln(errs, "could not decode variable response")
		return failureExitCode
	}
	if *destination == "" {
		if _, err := io.WriteString(out, variable.Value); err != nil {
			fmt.Fprintf(errs, "writing variable: %v\n", err)
			return failureExitCode
		}
		return 0
	}
	if err := worker.WriteFile(*destination, variable.Value, os.FileMode(bits)); err != nil {
		fmt.Fprintf(errs, "writing variable file: %v\n", err)
		return failureExitCode
	}
	return 0
}
