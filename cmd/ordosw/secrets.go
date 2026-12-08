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

func runSecret(ctx context.Context, h *host, args []string, errs io.Writer) int {
	if len(args) == 0 || args[0] != "file" {
		fmt.Fprintln(errs, "usage: ordosw secret file <name> <path> [--mode 0600]")
		return failureExitCode
	}
	flags := flag.NewFlagSet("ordosw secret file", flag.ContinueOnError)
	flags.SetOutput(errs)
	mode := flags.String("mode", "0600", "file permissions in octal")
	values, err := parseFlags(flags, args[1:])
	if err != nil {
		return failureExitCode
	}
	if len(values) != 2 {
		fmt.Fprintln(errs, "secret name and destination path required")
		return failureExitCode
	}
	bits, err := strconv.ParseUint(*mode, 8, 9)
	if err != nil {
		fmt.Fprintln(errs, "mode must be an octal permission value between 0000 and 0777")
		return failureExitCode
	}
	request, err := h.newRequest(ctx, http.MethodGet, "secret", url.Values{"name": {values[0]}}, nil)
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
	var secret struct {
		Value string `json:"value"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&secret); err != nil {
		fmt.Fprintln(errs, "could not decode secret response")
		return failureExitCode
	}
	if err := worker.WriteFile(values[1], secret.Value, os.FileMode(bits)); err != nil {
		fmt.Fprintf(errs, "writing secret file: %v\n", err)
		return failureExitCode
	}
	return 0
}
