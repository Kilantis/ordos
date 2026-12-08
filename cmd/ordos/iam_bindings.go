package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"

	"code.kilantis.com/ordos/internal/access"
)

func listIAMBindings(ctx context.Context, c *client, out io.Writer, p *parser) error {
	principalPrefix := p.flags.String("principal-prefix", "", "list bindings whose principal starts with this prefix")
	role := p.flags.String("role", "", "list bindings holding exactly this role")
	after := p.flags.String("after", "", "last principal from the previous page")
	limit := p.flags.Int("limit", 50, "maximum bindings per page")
	if _, err := p.read(0); err != nil {
		return err
	}
	return callDefinition(ctx, c, out, http.MethodGet, []string{"iam", "bindings"}, url.Values{
		"principal": {*principalPrefix}, "role": {*role}, "after": {*after}, "limit": {strconv.Itoa(*limit)},
	}, nil)
}
func createIAMBinding(ctx context.Context, c *client, out io.Writer, p *parser) error {
	principal := p.flags.String("principal", "", "principal to bind: an email, sa:<name>, or fed:<federation>:<attribute>:<value>")
	var roles words
	p.flags.Var(&roles, "role", "role to grant; repeat for multiple")
	if _, err := p.read(0); err != nil {
		return err
	}
	if *principal == "" {
		return &mistyped{err: fmt.Errorf("--principal is required")}
	}
	body := struct {
		Roles []access.Role `json:"roles"`
	}{Roles: []access.Role{}}
	for _, role := range roles {
		body.Roles = append(body.Roles, access.Role(role))
	}
	return c.callWithHeaders(ctx, http.MethodPut, []string{"iam", "bindings", "principals", *principal}, url.Values{"allowMissing": {"true"}}, body, nil, http.Header{"If-None-Match": {"*"}})
}
func showIAMBinding(ctx context.Context, c *client, out io.Writer, p *parser) error {
	named, err := p.read(1)
	if err != nil {
		return err
	}
	return callDefinition(ctx, c, out, http.MethodGet, []string{"iam", "bindings", "principals", named[0]}, nil, nil)
}
func updateIAMBinding(ctx context.Context, c *client, out io.Writer, p *parser) error {
	etag := p.flags.String("etag", "", "version returned by the binding read")
	var roles words
	p.flags.Var(&roles, "role", "role to grant; repeat for multiple, full replace")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	body := struct {
		Roles []access.Role `json:"roles"`
	}{Roles: []access.Role{}}
	for _, role := range roles {
		body.Roles = append(body.Roles, access.Role(role))
	}
	if *etag == "" {
		return &mistyped{err: fmt.Errorf("--etag is required")}
	}
	return c.callWithHeaders(ctx, http.MethodPut, []string{"iam", "bindings", "principals", named[0]}, nil, body, nil, http.Header{"If-Match": {*etag}})
}
func deleteIAMBinding(ctx context.Context, c *client, out io.Writer, p *parser) error {
	named, err := p.read(1)
	if err != nil {
		return err
	}
	return c.call(ctx, http.MethodDelete, []string{"iam", "bindings", "principals", named[0]}, nil, nil, nil)
}
