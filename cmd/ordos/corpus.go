package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/corpus/cli"
)

type handler = func(context.Context, *client, io.Writer, *parser) error

func corpusCommand(collection corpus.Collection, verb string) handler {
	return func(ctx context.Context, client *client, out io.Writer, parser *parser) error {
		return misused(client.corpusCaller().Run(ctx, collection, verb, parser.flags, parser.args, os.Stdin, out))
	}
}

// corpusCall runs a command that has no collection.
func corpusCall(run func(cli.Caller, context.Context, *flag.FlagSet, []string, io.Writer) error) handler {
	return func(ctx context.Context, client *client, out io.Writer, parser *parser) error {
		return misused(run(client.corpusCaller(), ctx, parser.flags, parser.args, out))
	}
}

func misused(err error) error {
	if errors.Is(err, cli.ErrUsage) {
		return &mistyped{err: err}
	}
	return err
}

func (c *client) corpusCaller() cli.Caller {
	return cli.Caller{Send: c.sendCorpus, Notices: os.Stderr, ErrorCode: func(err error) string {
		var refused *api.Failure
		if errors.As(err, &refused) {
			return string(refused.ErrorCode)
		}
		return ""
	}}
}

func (c *client) sendCorpus(ctx context.Context, sent cli.Request) (*http.Response, error) {
	address, err := c.address(sent.Path, sent.Query)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, sent.Method, address, bytes.NewReader(sent.Body))
	if err != nil {
		return nil, fmt.Errorf("composing %s %s: %w", sent.Method, address, err)
	}
	for name, values := range sent.Header {
		request.Header[name] = values
	}
	request.Header.Set("Accept", "application/json")
	if sent.Body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if err := c.authorize(request); err != nil {
		return nil, err
	}
	if err := c.ensureTransport(); err != nil {
		return nil, err
	}
	response, err := c.web.Do(request)
	if err != nil {
		return nil, fmt.Errorf("calling %s %s: %w", sent.Method, address, err)
	}
	if response.StatusCode >= http.StatusMultipleChoices {
		defer response.Body.Close()
		return nil, refusalOf(response)
	}
	return response, nil
}
