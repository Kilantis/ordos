package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/corpus/cli"
)

// runCollection runs ordosw memory and ordosw knowledge.
func runCollection(ctx context.Context, client *host, collection corpus.Collection, args []string, stdin io.Reader, out, errs io.Writer) int {
	name := string(collection)
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		for _, verb := range cli.Commands(true) {
			fmt.Fprintf(out, "ordosw %s %s %s\n", name, verb, cli.Usage(verb))
		}
		return 0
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
	return cli.Caller{Send: h.sendCorpus, Job: true, Versions: entryVersions{directory: h.versionsDirectory()}, ErrorCode: errorCode, Notices: prefixed{errs, name + ": "}}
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

func (h *host) sendCorpus(ctx context.Context, sent cli.Request) (*http.Response, error) {
	segments := make([]string, 0, len(sent.Path))
	for _, segment := range sent.Path {
		segments = append(segments, url.PathEscape(segment))
	}
	request, err := h.newRequest(ctx, sent.Method, strings.Join(segments, "/"), sent.Query, bytes.NewReader(sent.Body))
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

// versionsDirectory holds what this job attempt read. Every command of the
// attempt shares it.
func (h *host) versionsDirectory() string {
	digest := sha256.Sum256([]byte(h.server + "\x00" + h.execution))
	return filepath.Join(os.TempDir(), "ordosw-"+hex.EncodeToString(digest[:16]))
}

// entryVersions keeps one file for each entry the job read or wrote.
type entryVersions struct{ directory string }

func (v entryVersions) path(collection corpus.Collection, key string) string {
	digest := sha256.Sum256([]byte(string(collection) + "\x00" + key))
	return filepath.Join(v.directory, hex.EncodeToString(digest[:]))
}

func (v entryVersions) Load(collection corpus.Collection, key string) (string, error) {
	etag, err := os.ReadFile(v.path(collection, key))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return string(etag), err
}

func (v entryVersions) Save(collection corpus.Collection, key, etag string) error {
	if err := os.MkdirAll(v.directory, 0700); err != nil {
		return err
	}
	return atomicFile(v.path(collection, key), []byte(etag), 0600)
}
