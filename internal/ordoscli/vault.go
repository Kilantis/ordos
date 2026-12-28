package ordoscli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"unicode/utf8"
)

func putSecret(ctx context.Context, c *client, _ io.Writer, p *parser) error {
	file := p.flags.String("file", "", "UTF-8 secret file, or - for stdin; bytes are preserved")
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
	if len(value) == 0 || len(value) > 64<<10 || !utf8.Valid(value) {
		return fmt.Errorf("secret must contain 1 to 65536 bytes of UTF-8 text")
	}
	return c.call(ctx, http.MethodPut, []string{"secrets", named[0]}, url.Values{"allowMissing": {"true"}}, map[string]string{"value": string(value)}, nil)
}

type vaultCommands struct{ resource string }

func (v vaultCommands) list(ctx context.Context, c *client, out io.Writer, p *parser) error {
	after := p.flags.String("after", "", "last key from the previous page")
	limit := p.flags.Int("limit", 50, "maximum results per page")
	if _, err := p.read(0); err != nil {
		return err
	}
	return callDefinition(ctx, c, out, http.MethodGet, []string{v.resource}, url.Values{"after": {*after}, "limit": {strconv.Itoa(*limit)}}, nil)
}
func deleteSecret(ctx context.Context, c *client, _ io.Writer, p *parser) error {
	named, err := p.read(1)
	if err != nil {
		return err
	}
	return c.call(ctx, http.MethodDelete, []string{"secrets", named[0]}, nil, nil, nil)
}
func rotateSigningKey(ctx context.Context, c *client, out io.Writer, p *parser) error {
	if _, err := p.read(0); err != nil {
		return err
	}
	return callDefinition(ctx, c, out, http.MethodPost, []string{"signingKeys:rotate"}, nil, nil)
}
func deleteSigningKey(ctx context.Context, c *client, _ io.Writer, p *parser) error {
	force := p.flags.Bool("force", false, "revoke a retired key even if its tokens have not expired")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	query := url.Values{}
	if *force {
		query.Set("force", "true")
	}
	return c.call(ctx, http.MethodDelete, []string{"signingKeys", named[0]}, query, nil, nil)
}
func rotateWorkloadKey(ctx context.Context, c *client, out io.Writer, p *parser) error {
	if _, err := p.read(0); err != nil {
		return err
	}
	return callDefinition(ctx, c, out, http.MethodPost, []string{"workloadKeys:rotate"}, nil, nil)
}
func deleteWorkloadKey(ctx context.Context, c *client, _ io.Writer, p *parser) error {
	force := p.flags.Bool("force", false, "revoke a retired key even if its tokens have not expired")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	query := url.Values{}
	if *force {
		query.Set("force", "true")
	}
	return c.call(ctx, http.MethodDelete, []string{"workloadKeys", named[0]}, query, nil, nil)
}
func listSecretAudit(ctx context.Context, c *client, out io.Writer, p *parser) error {
	after := p.flags.Int64("after", 0, "last audit entry ID from the previous page")
	limit := p.flags.Int("limit", 50, "maximum results per page")
	if _, err := p.read(0); err != nil {
		return err
	}
	return callDefinition(ctx, c, out, http.MethodGet, []string{"audits", "secrets"}, url.Values{"after": {strconv.FormatInt(*after, 10)}, "limit": {strconv.Itoa(*limit)}}, nil)
}
