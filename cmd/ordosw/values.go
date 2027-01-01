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

	"code.kilantis.com/ordos/internal/cliargs"
	"code.kilantis.com/ordos/internal/worker"
)

// responseValue reports whether the response holds a value. An error must not
// quote the response, which may contain a secret.
func responseValue(body io.Reader) (string, bool) {
	var reply struct {
		Value *string `json:"value"`
	}
	if err := json.NewDecoder(io.LimitReader(body, 1<<20)).Decode(&reply); err != nil || reply.Value == nil {
		return "", false
	}
	return *reply.Value, true
}

// runValue writes a job variable or parameter to stdout or the requested file.
func runValue(ctx context.Context, h *host, noun string, args []string, out io.Writer, errs io.Writer) int {
	if len(args) == 0 || args[0] != "get" {
		fmt.Fprintf(errs, "usage: ordosw %s get <name> [--out <path>] [--mode 0644]\n", noun)
		return failureExitCode
	}
	flags := flag.NewFlagSet("ordosw "+noun+" get", flag.ContinueOnError)
	flags.SetOutput(errs)
	destination := flags.String("out", "", "write the value to this file instead of standard output")
	mode := flags.String("mode", "0644", "file permissions in octal, with --out")
	values, err := cliargs.Parse(flags, args[1:])
	if err != nil {
		return failureExitCode
	}
	if len(values) != 1 {
		fmt.Fprintf(errs, "%s name required\n", noun)
		return failureExitCode
	}
	bits, err := strconv.ParseUint(*mode, 8, 9)
	if err != nil {
		fmt.Fprintln(errs, "mode must be an octal permission value between 0000 and 0777")
		return failureExitCode
	}
	request, err := h.newRequest(ctx, http.MethodGet, noun, url.Values{"name": {values[0]}}, nil)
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
	value, ok := responseValue(response.Body)
	if !ok {
		fmt.Fprintf(errs, "could not decode %s response\n", noun)
		return failureExitCode
	}
	if *destination == "" {
		if _, err := io.WriteString(out, value); err != nil {
			fmt.Fprintf(errs, "writing %s: %v\n", noun, err)
			return failureExitCode
		}
		return 0
	}
	if err := worker.WriteFile(*destination, value, os.FileMode(bits)); err != nil {
		fmt.Fprintf(errs, "writing %s file: %v\n", noun, err)
		return failureExitCode
	}
	return 0
}
