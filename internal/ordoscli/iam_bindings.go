package ordoscli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/cliargs"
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

// assignmentFlags declares the roles a command names and what they are limited
// to. The returned function reads them once the arguments are parsed.
func assignmentFlags(p *parser) func() ([]access.Assignment, error) {
	var roles words
	p.flags.Var(&roles, "role", "role to assign; repeat for several")
	prefix := p.flags.String("prefix", "", "limit the roles to keys or paths starting with this prefix")
	elementType := p.flags.String("element-type", "", "limit the roles to elements of this type")
	return func() ([]access.Assignment, error) {
		if len(roles) == 0 {
			return nil, &mistyped{err: fmt.Errorf("--role is required")}
		}
		if p.flagProvided("prefix") && *prefix == "" || p.flagProvided("element-type") && *elementType == "" {
			return nil, &mistyped{err: fmt.Errorf("omit --prefix or --element-type to leave it unrestricted")}
		}
		condition := access.Condition{Prefix: *prefix, ElementType: *elementType}
		if err := condition.Check(); err != nil {
			return nil, &mistyped{err: err}
		}
		assignments := []access.Assignment{}
		for _, role := range roles {
			assignments = append(assignments, access.Assignment{Role: access.Role(role), Condition: condition})
		}
		return assignments, nil
	}
}

type assignmentsBody struct {
	Roles []access.Assignment `json:"roles"`
}

func createIAMBinding(ctx context.Context, c *client, out io.Writer, p *parser) error {
	principal := p.flags.String("principal", "", "principal to bind: a user ID, sa:<name>, wf:<workflow>[:<job>] or fed:<federation>:<attribute>:<value>")
	read := assignmentFlags(p)
	if _, err := p.read(0); err != nil {
		return err
	}
	if *principal == "" {
		return &mistyped{err: fmt.Errorf("--principal is required")}
	}
	roles, err := read()
	if err != nil {
		return err
	}
	return c.callWithHeaders(ctx, http.MethodPut, []string{"iam", "bindings", "principals", *principal}, url.Values{"allowMissing": {"true"}}, assignmentsBody{roles}, nil, http.Header{"If-None-Match": {"*"}})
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
	read := assignmentFlags(p)
	named, err := p.read(1)
	if err != nil {
		return err
	}
	if *etag == "" {
		return &mistyped{err: fmt.Errorf("--etag is required")}
	}
	roles, err := read()
	if err != nil {
		return err
	}
	return c.callWithHeaders(ctx, http.MethodPut, []string{"iam", "bindings", "principals", named[0]}, nil, assignmentsBody{roles}, nil, http.Header{"If-Match": {quoted(*etag)}})
}

func addIAMRoles(ctx context.Context, c *client, out io.Writer, p *parser) error {
	return patchIAMBinding(ctx, c, p, "add")
}

func removeIAMRoles(ctx context.Context, c *client, out io.Writer, p *parser) error {
	return patchIAMBinding(ctx, c, p, "remove")
}

func patchIAMBinding(ctx context.Context, c *client, p *parser, change string) error {
	read := assignmentFlags(p)
	named, err := p.read(1)
	if err != nil {
		return err
	}
	roles, err := read()
	if err != nil {
		return err
	}
	return c.call(ctx, http.MethodPatch, []string{"iam", "bindings", "principals", named[0]}, nil, map[string][]access.Assignment{change: roles}, nil)
}

func deleteIAMBinding(ctx context.Context, c *client, out io.Writer, p *parser) error {
	var etag string
	cliargs.NonEmptyString(p.flags, &etag, "etag", "refuse to delete any other version than this one")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	return c.callWithHeaders(ctx, http.MethodDelete, []string{"iam", "bindings", "principals", named[0]}, nil, nil, nil, matching(etag))
}
