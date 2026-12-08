package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
	"os"

	knowledgecli "code.kilantis.com/ordos/internal/knowledge/cli"
	memorycli "code.kilantis.com/ordos/internal/memories/cli"
)

func knowledgeCommand(verb string) func(context.Context, *client, io.Writer, *parser) error {
	return func(ctx context.Context, client *client, out io.Writer, parser *parser) error {
		command, err := knowledgecli.New(verb, false, parser.flags)
		if err != nil {
			return err
		}
		args, err := parseFlags(parser.flags, parser.args)
		if err != nil {
			return &mistyped{err: err}
		}
		return command.Execute(ctx, args, client.sendKnowledge, os.Stdin, out)
	}
}

func memoryCommand(verb string) func(context.Context, *client, io.Writer, *parser) error {
	return func(ctx context.Context, client *client, out io.Writer, parser *parser) error {
		command, err := memorycli.New(verb, false, parser.flags)
		if err != nil {
			return err
		}
		args, err := parseFlags(parser.flags, parser.args)
		if err != nil {
			return &mistyped{err: err}
		}
		return command.Execute(ctx, args, client.sendKnowledge, os.Stdin, out)
	}
}

func (c *client) sendKnowledge(ctx context.Context, method string, path []string, query url.Values, body []byte, etag string) (*http.Response, error) {
	address, err := c.address(path, query)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(body))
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
	if err := c.authorize(request); err != nil {
		return nil, err
	}
	if err := c.ensureTransport(); err != nil {
		return nil, err
	}
	response, err := c.web.Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		defer response.Body.Close()
		return nil, refusalOf(response)
	}
	return response, nil
}
