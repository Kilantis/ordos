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

// maxRegistryFieldBytes matches the server's bound. Checking locally reports a
// mistyped file before its contents reach the network.
const maxRegistryFieldBytes = 512

// putRegistry stores the credential used to pull images from one registry.
// The password comes from a file so it does not appear in shell history or in
// the process list, as for secrets.
func putRegistry(ctx context.Context, c *client, out io.Writer, p *parser) error {
	username := p.flags.String("username", "", "registry account")
	file := p.flags.String("password-file", "", "file holding the password or access token, or - for stdin")
	var etag string
	cliargs.NonEmptyString(p.flags, &etag, "etag", "refuse to change any other version than this one")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	if *username == "" || *file == "" {
		return &mistyped{err: fmt.Errorf("--username and --password-file are required")}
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
	// Allow a final CRLF and read one extra byte to detect oversized input
	// before trimming line endings; otherwise a truncated prefix can pass.
	read, err := io.ReadAll(io.LimitReader(source, maxRegistryFieldBytes+3))
	if err != nil {
		return err
	}
	// A password file usually ends with a newline; keeping it would store a
	// credential the registry refuses.
	password := strings.TrimRight(string(read), "\r\n")
	if len(read) > maxRegistryFieldBytes+2 || password == "" || len(password) > maxRegistryFieldBytes || !utf8.ValidString(password) {
		return fmt.Errorf("password must contain 1 to %d bytes of UTF-8 text", maxRegistryFieldBytes)
	}
	body := map[string]string{"username": *username, "password": password}
	if err := c.callWithHeaders(ctx, http.MethodPut, []string{"registries", named[0]}, url.Values{"allowMissing": {"true"}}, body, nil, matching(etag)); err != nil {
		return err
	}
	return writeLine(out, "registry "+named[0]+" stored for "+*username)
}

func listRegistries(ctx context.Context, c *client, out io.Writer, p *parser) error {
	after := p.flags.String("after", "", "last host from the previous page")
	limit := p.flags.Int("limit", 50, "maximum results per page")
	if _, err := p.read(0); err != nil {
		return err
	}
	var items []struct {
		Host      string `json:"host"`
		Username  string `json:"username"`
		UpdatedAt string `json:"updatedAt"`
		ETag      string `json:"etag"`
	}
	query := url.Values{"after": {*after}, "limit": {strconv.Itoa(*limit)}}
	if err := c.call(ctx, http.MethodGet, []string{"registries"}, query, nil, &items); err != nil {
		return err
	}
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		rows = append(rows, []string{item.Host, item.Username, item.UpdatedAt, strings.Trim(item.ETag, `"`)})
	}
	return writeTable(out, []string{"HOST", "USERNAME", "UPDATED", "ETAG"}, rows)
}

func deleteRegistry(ctx context.Context, c *client, out io.Writer, p *parser) error {
	var etag string
	cliargs.NonEmptyString(p.flags, &etag, "etag", "refuse to change any other version than this one")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	if err := c.callWithHeaders(ctx, http.MethodDelete, []string{"registries", named[0]}, nil, nil, nil, matching(etag)); err != nil {
		return err
	}
	return writeLine(out, "registry "+named[0]+" deleted; its images are now pulled anonymously")
}
