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

	"code.kilantis.com/ordos/internal/cliargs"
	knowledgecli "code.kilantis.com/ordos/internal/knowledge/cli"
	memorycli "code.kilantis.com/ordos/internal/memories/cli"
)

func runKnowledge(ctx context.Context, client *host, args []string, stdin io.Reader, out, errs io.Writer) int {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(out, "usage: ordosw knowledge list|get|stat|index|search|put|delete [options]")
		return 0
	}
	flags := flag.NewFlagSet("ordosw knowledge "+args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	command, err := knowledgecli.New(args[0], true, flags)
	ignoreMissing := declareIgnoreMissing(args[0], flags, "knowledge entry")
	if err == nil {
		var positional []string
		positional, err = cliargs.Parse(flags, args[1:])
		if errors.Is(err, flag.ErrHelp) {
			return usage(out, "knowledge", args[0], flags)
		}
		if err == nil {
			err = command.Execute(ctx, positional, client.sendKnowledge, stdin, out)
		}
	}
	if args[0] == "get" {
		err = handleMissingResource(err, "knowledge", entryAddress(flags), "knowledge entry", *ignoreMissing, errs)
	}
	if err != nil {
		fmt.Fprintln(errs, "knowledge:", err)
		return failureExitCode
	}
	return 0
}

func runMemories(ctx context.Context, client *host, args []string, stdin io.Reader, out, errs io.Writer) int {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(out, "usage: ordosw memory list|get|stat|index|search|put|delete|elements [options]")
		return 0
	}
	flags := flag.NewFlagSet("ordosw memory "+args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	command, err := memorycli.New(args[0], true, flags)
	ignoreMissing := declareIgnoreMissing(args[0], flags, "memory")
	if err == nil {
		var positional []string
		positional, err = cliargs.Parse(flags, args[1:])
		if errors.Is(err, flag.ErrHelp) {
			return usage(out, "memory", args[0], flags)
		}
		if err == nil {
			err = command.Execute(ctx, positional, client.sendKnowledge, stdin, out)
		}
	}
	if args[0] == "get" {
		err = handleMissingResource(err, "memory", entryAddress(flags), "memory", *ignoreMissing, errs)
	}
	if err != nil {
		fmt.Fprintln(errs, "memory:", err)
		return failureExitCode
	}
	return 0
}

// declareIgnoreMissing adds --ignore-missing to get, the only verb that reads
// one entry into the command's output.
func declareIgnoreMissing(verb string, flags *flag.FlagSet, what string) *bool {
	ignore := new(bool)
	if verb == "get" {
		flags.BoolVar(ignore, "ignore-missing", false, "skip instead of failing when the "+what+" does not exist")
	}
	return ignore
}

// entryAddress returns the scope/key requested by get.
func entryAddress(flags *flag.FlagSet) string {
	return flags.Lookup("scope").Value.String() + "/" + flags.Lookup("key").Value.String()
}

// usage prints one subcommand's options after --help.
func usage(out io.Writer, name, verb string, flags *flag.FlagSet) int {
	fmt.Fprintln(out, "usage: ordosw "+name+" "+verb+" [options]")
	flags.SetOutput(out)
	flags.PrintDefaults()
	return 0
}

func (h *host) sendKnowledge(ctx context.Context, method string, path []string, query url.Values, body []byte, etag string) (*http.Response, error) {
	segments := make([]string, 0, len(path))
	for _, segment := range path {
		segments = append(segments, url.PathEscape(segment))
	}
	request, err := h.newRequest(ctx, method, strings.Join(segments, "/"), query, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if etag != "" {
		request.Header.Set("If-Match", etag)
	}
	return h.send(request)
}
