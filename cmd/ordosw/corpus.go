package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/corpus/cli"
	files "code.kilantis.com/ordos/internal/objects/cli"
)

// runCollection runs ordosw memory and ordosw knowledge.
func runCollection(ctx context.Context, client *host, collection corpus.Collection, args []string, stdin io.Reader, out, errs io.Writer) int {
	name := string(collection)
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		for _, verb := range cli.Commands(true) {
			fmt.Fprintf(out, "ordosw %s %s %s\n", name, verb, cli.Usage(verb))
		}
		if collection == corpus.Knowledge {
			return runFiles(ctx, client, files.Knowledge, "knowledge files", nil, stdin, out, errs)
		}
		return 0
	}
	if collection == corpus.Knowledge && args[0] == "files" {
		return runFiles(ctx, client, files.Knowledge, "knowledge files", args[1:], stdin, out, errs)
	}
	flags := flag.NewFlagSet(name+" "+args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	err := client.corpusCaller(name, errs).Run(ctx, collection, args[0], flags, args[1:], stdin, out)
	return finishCommand(err, name, "ordosw "+name+" "+args[0]+" "+cli.Usage(args[0]), flags, out, errs)
}

// runSearch runs ordosw search, over everything the job may read.
func runSearch(ctx context.Context, client *host, args []string, out, errs io.Writer) int {
	flags := flag.NewFlagSet("search", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	err := client.corpusCaller("search", errs).Search(ctx, flags, args, out)
	return finishCommand(err, "search", "ordosw search QUERY", flags, out, errs)
}

func finishCommand(err error, name, usage string, flags *flag.FlagSet, out, errs io.Writer) int {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, flag.ErrHelp):
		fmt.Fprintln(out, "usage: "+usage+" [options]")
		flags.SetOutput(out)
		flags.PrintDefaults()
		return 0
	}
	fmt.Fprintln(errs, name+":", err)
	return failureExitCode
}

func (h *host) corpusCaller(name string, errs io.Writer) cli.Caller {
	return cli.Caller{Send: h.sendCorpus, Job: true, Versions: entryVersions{h.versions()}, ErrorCode: errorCode, Notices: prefixed{errs, name + ": "}}
}

type prefixed struct {
	out    io.Writer
	prefix string
}

func (p prefixed) Write(line []byte) (int, error) {
	if _, err := io.WriteString(p.out, p.prefix); err != nil {
		return 0, err
	}
	return p.out.Write(line)
}

func escaped(path []string) string {
	segments := make([]string, 0, len(path))
	for _, segment := range path {
		segments = append(segments, url.PathEscape(segment))
	}
	return strings.Join(segments, "/")
}

func (h *host) sendCorpus(ctx context.Context, sent cli.Request) (*http.Response, error) {
	request, err := h.newRequest(ctx, sent.Method, escaped(sent.Path), sent.Query, bytes.NewReader(sent.Body))
	if err != nil {
		return nil, err
	}
	for name, values := range sent.Header {
		request.Header[name] = values
	}
	request.Header.Set("Accept", "application/json")
	if sent.Body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	return h.send(request)
}
