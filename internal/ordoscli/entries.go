package ordoscli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
)

// entryFields are the fields an entry put sets, as ordosw entries put names them.
var entryFields = []string{"title", "section", "state", "who", "link", "detail"}

// elementPath splits TYPE/ID into the path of that element.
func elementPath(element string, rest ...string) ([]string, error) {
	typ, id, found := strings.Cut(element, "/")
	if !found || typ == "" || id == "" {
		return nil, &mistyped{err: fmt.Errorf("element %q: want TYPE/ID, such as intent/acme-123", element)}
	}
	return append([]string{"elements", typ, id}, rest...), nil
}

func listEntries(ctx context.Context, c *client, out io.Writer, p *parser) error {
	named, err := p.read(1)
	if err != nil {
		return err
	}
	path, err := elementPath(named[0], "entries")
	if err != nil {
		return err
	}
	return callDefinition(ctx, c, out, http.MethodGet, path, nil, nil)
}

func putEntry(ctx context.Context, c *client, out io.Writer, p *parser) error {
	for _, field := range entryFields {
		p.flags.String(field, "", entryFieldHelp[field])
	}
	var cleared words
	p.flags.Var(&cleared, "clear", "field to clear, repeatable: "+strings.Join(entryFields, ", "))
	named, err := p.read(2)
	if err != nil {
		return err
	}
	body := map[string]any{}
	p.flags.Visit(func(set *flag.Flag) {
		if slices.Contains(entryFields, set.Name) {
			body[set.Name] = set.Value.String()
		}
	})
	for _, field := range cleared {
		if !slices.Contains(entryFields, field) {
			return &mistyped{err: fmt.Errorf("--clear names a field: %s", strings.Join(entryFields, ", "))}
		}
		if _, set := body[field]; set {
			return &mistyped{err: fmt.Errorf("--%s and --clear %s are exclusive", field, field)}
		}
		body[field] = nil
	}
	for field, value := range body {
		if value == "" {
			body[field] = nil
		}
	}
	if len(body) == 0 {
		return &mistyped{err: errors.New("put requires at least one field")}
	}
	path, err := elementPath(named[0], "entries", named[1])
	if err != nil {
		return err
	}
	return callDefinition(ctx, c, out, http.MethodPut, path, nil, body)
}

var entryFieldHelp = map[string]string{
	"title":   "title; required to create the entry",
	"section": "section key",
	"state":   "open, done, failed or cancelled",
	"who":     "who must act on an open entry: person or ordos",
	"link":    "http or https address",
	"detail":  "short text shown beside the title",
}

func deleteEntry(ctx context.Context, c *client, _ io.Writer, p *parser) error {
	named, err := p.read(2)
	if err != nil {
		return err
	}
	path, err := elementPath(named[0], "entries", named[1])
	if err != nil {
		return err
	}
	return c.call(ctx, http.MethodDelete, path, nil, nil, nil)
}

func entryHistory(ctx context.Context, c *client, out io.Writer, p *parser) error {
	named, err := p.read(2)
	if err != nil {
		return err
	}
	path, err := elementPath(named[0], "entries", named[1], "history")
	if err != nil {
		return err
	}
	return callDefinition(ctx, c, out, http.MethodGet, path, nil, nil)
}

// decideEntryCommand approves or refuses an open entry awaiting a person.
func decideEntryCommand(decision string) func(context.Context, *client, io.Writer, *parser) error {
	return func(ctx context.Context, c *client, out io.Writer, p *parser) error {
		comment := p.flags.String("comment", "", "text replacing the entry's detail")
		named, err := p.read(2)
		if err != nil {
			return err
		}
		path, err := elementPath(named[0], "entries", named[1]+":"+decision)
		if err != nil {
			return err
		}
		body := map[string]string{}
		if *comment != "" {
			body["comment"] = *comment
		}
		return callDefinition(ctx, c, out, http.MethodPost, path, nil, body)
	}
}
