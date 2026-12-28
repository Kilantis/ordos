package ordoscli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/corpus/cli"
	files "code.kilantis.com/ordos/internal/objects/cli"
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
	if errors.Is(err, cli.ErrUsage) || errors.Is(err, files.ErrUsage) {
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
	header := http.Header{"Accept": {"application/json"}}
	if sent.Body != nil {
		header.Set("Content-Type", "application/json")
	}
	maps.Copy(header, sent.Header)
	return c.stream(ctx, sent.Method, sent.Path, sent.Query, header, bytes.NewReader(sent.Body), int64(len(sent.Body)))
}

func filesCommand(target files.Target, verb string) handler {
	return func(ctx context.Context, client *client, out io.Writer, parser *parser) error {
		return misused(client.filesCaller().Run(ctx, target, verb, parser.flags, parser.args, os.Stdin, out))
	}
}

func (c *client) filesCaller() files.Caller {
	return files.Caller{Notices: os.Stderr, Recorded: c.jobToken != nil, Status: func(err error) int {
		var refused *api.Failure
		if errors.As(err, &refused) {
			return refused.GetStatus()
		}
		return 0
	}, Send: func(ctx context.Context, sent files.Request) (*http.Response, error) {
		return c.stream(ctx, sent.Method, sent.Path, sent.Query, sent.Header, sent.Body, sent.Size)
	}}
}

// stream sends a request without holding its body or its answer in memory. A
// negative size leaves the length unknown.
func (c *client) stream(ctx context.Context, method string, path []string, query url.Values, header http.Header, body io.Reader, size int64) (*http.Response, error) {
	address, err := c.address(path, query)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return nil, fmt.Errorf("composing %s %s: %w", method, address, err)
	}
	maps.Copy(request.Header, header)
	if body != nil {
		request.ContentLength = size
	}
	if err := c.authorize(request); err != nil {
		return nil, err
	}
	if err := c.ensureTransport(); err != nil {
		return nil, err
	}
	// A transfer takes the time its size needs.
	web := *c.web
	web.Timeout = 0
	response, err := web.Do(request)
	if err != nil {
		return nil, fmt.Errorf("calling %s %s: %w", method, address, err)
	}
	if response.StatusCode >= http.StatusMultipleChoices {
		defer response.Body.Close()
		return nil, refusalOf(response)
	}
	return response, nil
}
