package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"code.kilantis.com/ordos/internal/cliargs"
	"code.kilantis.com/ordos/internal/worker"
)

const elementsUsage = `usage: ordosw elements list [--search text] [--cursor cursor]
       ordosw elements set [--title text] [--link url]
       ordosw elements close [--note text]
       ordosw elements open [--note text]`

// runElements lists elements, or describes, closes or reopens the run's element.
func runElements(ctx context.Context, h *host, args []string, out, errs io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(errs, elementsUsage)
		return failureExitCode
	}
	var err error
	switch args[0] {
	case "list":
		err = listElements(ctx, h, args[1:], out, errs)
	case "set":
		err = setElement(ctx, h, args[1:], errs)
	case "close", "open":
		err = setElementStatus(ctx, h, args[0], args[1:], errs)
	default:
		fmt.Fprintln(errs, elementsUsage)
		return failureExitCode
	}
	if err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(errs, "elements:", err)
		}
		return failureExitCode
	}
	return 0
}

func listElements(ctx context.Context, h *host, args []string, out, errs io.Writer) error {
	f := flag.NewFlagSet("ordosw elements list", flag.ContinueOnError)
	f.SetOutput(errs)
	search := f.String("search", "", "search element identifiers and titles")
	cursor := f.String("cursor", "", "continuation cursor")
	if err := noPositional(f, args); err != nil {
		return err
	}
	r, err := h.newRequest(ctx, http.MethodGet, "elements", url.Values{"search": {*search}, "cursor": {*cursor}}, nil)
	if err != nil {
		return err
	}
	response, err := h.send(r)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	_, err = io.Copy(out, response.Body)
	return err
}

func setElement(ctx context.Context, h *host, args []string, errs io.Writer) error {
	f := flag.NewFlagSet("ordosw elements set", flag.ContinueOnError)
	f.SetOutput(errs)
	f.String("title", "", "title of the run's element; empty clears it")
	f.String("link", "", "http or https address of the run's element; empty clears it")
	if err := noPositional(f, args); err != nil {
		return err
	}
	body := specifiedFlags(f, "title", "link")
	if len(body) == 0 {
		return errors.New("set requires --title, --link or both")
	}
	return h.callJSON(ctx, "setting the element", http.MethodPatch, "element", body, nil)
}

func setElementStatus(ctx context.Context, h *host, action string, args []string, errs io.Writer) error {
	f := flag.NewFlagSet("ordosw elements "+action, flag.ContinueOnError)
	f.SetOutput(errs)
	note := f.String("note", "", "why the status changes")
	if err := noPositional(f, args); err != nil {
		return err
	}
	body := map[string]any{}
	if *note != "" {
		body["note"] = *note
	}
	return h.callJSON(ctx, action+" the element", http.MethodPost, "element:"+action, body, nil)
}

const entriesUsage = `usage: ordosw entries list
       ordosw entries put KEY [--title text] [--section key] [--state open|done|failed|cancelled]
                           [--who person|ordos] [--link url] [--detail text] [--clear field]...
       ordosw entries delete KEY`

// entryFields are the fields an entry put sets.
var entryFields = []string{"title", "section", "state", "who", "link", "detail"}

// runEntries reads, writes and deletes the entries of the run's element.
func runEntries(ctx context.Context, h *host, args []string, out, errs io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(errs, entriesUsage)
		return failureExitCode
	}
	var err error
	switch args[0] {
	case "list":
		err = listEntries(ctx, h, args[1:], out, errs)
	case "put":
		err = putEntry(ctx, h, args[1:], errs)
	case "delete":
		err = deleteEntry(ctx, h, args[1:], errs)
	default:
		fmt.Fprintln(errs, entriesUsage)
		return failureExitCode
	}
	if err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(errs, "entries:", err)
		}
		return failureExitCode
	}
	return 0
}

func listEntries(ctx context.Context, h *host, args []string, out, errs io.Writer) error {
	f := flag.NewFlagSet("ordosw entries list", flag.ContinueOnError)
	f.SetOutput(errs)
	if err := noPositional(f, args); err != nil {
		return err
	}
	var listed json.RawMessage
	err := worker.CallWithRetries(ctx, "reading entries", defaultRetryLimit, func() error {
		r, err := h.newRequest(ctx, http.MethodGet, "entries", nil, nil)
		if err != nil {
			return err
		}
		response, err := h.send(r)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		listed, err = io.ReadAll(response.Body)
		return err
	})
	if err != nil {
		return err
	}
	_, err = out.Write(append(bytes.TrimSpace(listed), '\n'))
	return err
}

func putEntry(ctx context.Context, h *host, args []string, errs io.Writer) error {
	f := flag.NewFlagSet("ordosw entries put", flag.ContinueOnError)
	f.SetOutput(errs)
	f.String("title", "", "title; required to create the entry")
	f.String("section", "", "section key")
	f.String("state", "", "open, done, failed or cancelled")
	f.String("who", "", "who must act on an open entry: person or ordos")
	f.String("link", "", "http or https address")
	f.String("detail", "", "short text shown beside the title")
	var cleared fieldList
	f.Var(&cleared, "clear", "field to clear, repeatable: "+strings.Join(entryFields, ", "))
	positional, err := cliargs.Parse(f, args)
	if err != nil {
		return err
	}
	if len(positional) != 1 {
		return errors.New("put requires one entry key")
	}
	key := positional[0]
	body := specifiedFlags(f, entryFields...)
	for _, field := range cleared {
		if !slices.Contains(entryFields, field) {
			return fmt.Errorf("--clear names a field: %s", strings.Join(entryFields, ", "))
		}
		if _, set := body[field]; set {
			return fmt.Errorf("--%s and --clear %s are exclusive", field, field)
		}
		body[field] = nil
	}
	for field, value := range body {
		if value == "" {
			body[field] = nil
		}
	}
	if len(body) == 0 {
		return errors.New("put requires at least one field")
	}
	var written struct {
		Warnings []string `json:"warnings"`
	}
	if err := h.callJSON(ctx, "writing entry "+key, http.MethodPut, "entries/"+url.PathEscape(key), body, &written); err != nil {
		return err
	}
	for _, warning := range written.Warnings {
		fmt.Fprintln(errs, "warning:", warning)
	}
	return nil
}

func deleteEntry(ctx context.Context, h *host, args []string, errs io.Writer) error {
	f := flag.NewFlagSet("ordosw entries delete", flag.ContinueOnError)
	f.SetOutput(errs)
	positional, err := cliargs.Parse(f, args)
	if err != nil {
		return err
	}
	if len(positional) != 1 {
		return errors.New("delete requires one entry key")
	}
	key := positional[0]
	err = h.callJSON(ctx, "deleting entry "+key, http.MethodDelete, "entries/"+url.PathEscape(key), nil, nil)
	if isNotFound(err) {
		// A retried deletion finds nothing to delete; the entry is gone either way.
		fmt.Fprintf(errs, "entry %s does not exist\n", key)
		return nil
	}
	return err
}

// callJSON sends payload, when not nil, retrying transient failures, and
// decodes the response into answer when not nil.
func (h *host) callJSON(ctx context.Context, operation, method, call string, payload, answer any) error {
	var body []byte
	if payload != nil {
		var err error
		if body, err = json.Marshal(payload); err != nil {
			return err
		}
	}
	return worker.CallWithRetries(ctx, operation, defaultRetryLimit, func() error {
		var content io.Reader
		if body != nil {
			content = bytes.NewReader(body)
		}
		r, err := h.newRequest(ctx, method, call, nil, content)
		if err != nil {
			return err
		}
		if body != nil {
			r.Header.Set("Content-Type", "application/json")
		}
		response, err := h.send(r)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		if answer == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxRefusalBytes))
			return nil
		}
		return json.NewDecoder(response.Body).Decode(answer)
	})
}

// specifiedFlags returns the named flags the command line sets, with their values.
func specifiedFlags(f *flag.FlagSet, names ...string) map[string]any {
	values := map[string]any{}
	f.Visit(func(set *flag.Flag) {
		if slices.Contains(names, set.Name) {
			values[set.Name] = set.Value.String()
		}
	})
	return values
}

func noPositional(f *flag.FlagSet, args []string) error {
	rest, err := cliargs.Parse(f, args)
	if err == nil && len(rest) != 0 {
		err = fmt.Errorf("unexpected argument %q", rest[0])
	}
	return err
}

// fieldList collects a repeatable flag.
type fieldList []string

func (l *fieldList) String() string { return strings.Join(*l, ",") }
func (l *fieldList) Set(value string) error {
	*l = append(*l, value)
	return nil
}
