package ordoscli

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strconv"

	"code.kilantis.com/ordos/internal/access"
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
	p.flags.Var(&permissions, "permission", "permission to grant; repeat for multiple, full replace")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	body := struct {
		Permissions []access.Permission `json:"permissions"`
	}{Permissions: []access.Permission{}}
	for _, permission := range permissions {
		body.Permissions = append(body.Permissions, access.Permission(permission))
	}
	return c.call(ctx, http.MethodPut, []string{"iam", "roles", named[0]}, url.Values{"allowMissing": {strconv.FormatBool(allowMissing)}}, body, nil)
}
func deleteRole(ctx context.Context, c *client, out io.Writer, p *parser) error {
	named, err := p.read(1)
	if err != nil {
		return err
	}
	return c.call(ctx, http.MethodDelete, []string{"iam", "roles", named[0]}, nil, nil, nil)
}
func listPermissions(ctx context.Context, c *client, out io.Writer, p *parser) error {
	if _, err := p.read(0); err != nil {
		return err
	}
	return callDefinition(ctx, c, out, http.MethodGet, []string{"iam", "permissions"}, nil, nil)
}
