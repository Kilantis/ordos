package ordoscli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/cliargs"
)

func listParameters(ctx context.Context, c *client, out io.Writer, p *parser) error {
	name := p.flags.String("name", "", "keep parameters whose name contains this text")
	prefix := p.flags.String("prefix", "", "keep parameters whose name starts with this text")
	after := p.flags.String("after", "", "last name from the previous page")
	limit := p.flags.Int("limit", 50, "maximum results per page")
	if _, err := p.read(0); err != nil {
		return err
	}
	return callDefinition(ctx, c, out, http.MethodGet, []string{"parameters"},
		url.Values{"name": {*name}, "prefix": {*prefix}, "after": {*after}, "limit": {strconv.Itoa(*limit)}}, nil)
}

func getParameter(ctx context.Context, c *client, out io.Writer, p *parser) error {
	named, err := p.read(1)
	if err != nil {
		return err
	}
	return callDefinition(ctx, c, out, http.MethodGet, []string{"parameters", named[0]}, nil, nil)
}

func putParameter(ctx context.Context, c *client, _ io.Writer, p *parser) error {
	file := p.flags.String("file", "", "UTF-8 parameter file, or - for stdin; bytes are preserved")
	var etag string
	cliargs.NonEmptyString(p.flags, &etag, "etag", "refuse to change any other version than this one")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	if *file == "" {
		return &mistyped{err: fmt.Errorf("--file is required")}
	}
	source := io.Reader(os.Stdin)
	if *file != "-" {
		opened, err := os.Open(*file)
		if err != nil {
			return err
		}
		defer opened.Close()
		source = opened
	}
	value, err := io.ReadAll(io.LimitReader(source, (64<<10)+1))
	if err != nil {
		return err
	}
	if len(value) > 64<<10 || !utf8.Valid(value) || strings.ContainsRune(string(value), 0) {
		return fmt.Errorf("parameter must contain at most 65536 bytes of UTF-8 text without NUL")
	}
	return c.callWithHeaders(ctx, http.MethodPut, []string{"parameters", named[0]}, url.Values{"allowMissing": {"true"}}, map[string]string{"value": string(value)}, nil, matching(etag))
}

func deleteParameter(ctx context.Context, c *client, _ io.Writer, p *parser) error {
	var etag string
	cliargs.NonEmptyString(p.flags, &etag, "etag", "refuse to change any other version than this one")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	return c.callWithHeaders(ctx, http.MethodDelete, []string{"parameters", named[0]}, nil, nil, nil, matching(etag))
}
