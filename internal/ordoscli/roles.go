package ordoscli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/cliargs"
)

func listRoles(ctx context.Context, c *client, out io.Writer, p *parser) error {
	if _, err := p.read(0); err != nil {
		return err
	}
	return callDefinition(ctx, c, out, http.MethodGet, []string{"iam", "roles"}, nil, nil)
}
func showRole(ctx context.Context, c *client, out io.Writer, p *parser) error {
	named, err := p.read(1)
	if err != nil {
		return err
	}
	return callDefinition(ctx, c, out, http.MethodGet, []string{"iam", "roles", named[0]}, nil, nil)
}
func createRole(ctx context.Context, c *client, out io.Writer, p *parser) error {
	return saveRole(ctx, c, out, p, true)
}
func updateRole(ctx context.Context, c *client, out io.Writer, p *parser) error {
	return saveRole(ctx, c, out, p, false)
}
func saveRole(ctx context.Context, c *client, out io.Writer, p *parser, allowMissing bool) error {
	var permissions words
	var clear bool
	var etag string
	if !allowMissing {
		cliargs.NonEmptyString(p.flags, &etag, "etag", "refuse to replace any other version than this one")
		p.flags.BoolVar(&clear, "clear", false, "remove all permissions")
	}
	p.flags.Var(&permissions, "permission", "permission to grant; repeat for multiple, full replace")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	headers := http.Header{}
	if allowMissing {
		headers.Set("If-None-Match", "*")
	} else if clear == (len(permissions) > 0) {
		return &mistyped{err: fmt.Errorf("provide --permission or use --clear to remove all permissions")}
	}
	if !allowMissing {
		headers = matching(etag)
	}
	body := struct {
		Permissions []access.Permission `json:"permissions"`
	}{Permissions: []access.Permission{}}
	for _, permission := range permissions {
		body.Permissions = append(body.Permissions, access.Permission(permission))
	}
	return c.callWithHeaders(ctx, http.MethodPut, []string{"iam", "roles", named[0]}, url.Values{"allowMissing": {strconv.FormatBool(allowMissing)}}, body, nil, headers)
}
func deleteRole(ctx context.Context, c *client, out io.Writer, p *parser) error {
	var etag string
	cliargs.NonEmptyString(p.flags, &etag, "etag", "refuse to delete any other version than this one")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	return c.callWithHeaders(ctx, http.MethodDelete, []string{"iam", "roles", named[0]}, nil, nil, nil, matching(etag))
}
func listPermissions(ctx context.Context, c *client, out io.Writer, p *parser) error {
	if _, err := p.read(0); err != nil {
		return err
	}
	return callDefinition(ctx, c, out, http.MethodGet, []string{"iam", "permissions"}, nil, nil)
}

// matching asks for the version named by etag, or for any without one.
func matching(etag string) http.Header {
	if etag == "" {
		return http.Header{}
	}
	return http.Header{"If-Match": {quoted(etag)}}
}

// quoted writes an ETag as the header wants it, whether or not its quotes
// survived the shell.
func quoted(etag string) string { return strconv.Quote(strings.Trim(etag, `"`)) }
