package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"

	"code.kilantis.com/ordos/internal/objects/cli"
)

// runFiles runs the commands on a set of files. name is how the job calls them.
func runFiles(ctx context.Context, client *host, target cli.Target, name string, args []string, stdin io.Reader, out, errs io.Writer) int {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		for _, verb := range cli.Commands(target, true) {
			fmt.Fprintf(out, "ordosw %s %s %s\n", name, verb, cli.Usage(target, verb))
		}
		return 0
	}
	flags := flag.NewFlagSet(name+" "+args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	err := client.filesCaller(name, errs).Run(ctx, target, args[0], flags, args[1:], stdin, out)
	return finishCommand(err, name, "ordosw "+name+" "+args[0]+" "+cli.Usage(target, args[0]), flags, out, errs)
}

func (h *host) filesCaller(name string, errs io.Writer) cli.Caller {
	remembered := h.versions()
	return cli.Caller{Send: h.sendFiles, Job: true, Recorded: true, Versions: remembered, State: remembered.directory, Notices: prefixed{errs, name + ": "}, Status: func(err error) int {
		var refused *refusal
		if errors.As(err, &refused) {
			return refused.status
		}
		return 0
	}}
}

func (h *host) sendFiles(ctx context.Context, sent cli.Request) (*http.Response, error) {
	request, err := h.newRequest(ctx, sent.Method, escaped(sent.Path), sent.Query, sent.Body)
	if err != nil {
		return nil, err
	}
	for name, values := range sent.Header {
		request.Header[name] = values
	}
	if sent.Body != nil {
		request.ContentLength = sent.Size
	}
	return h.send(request)
}
