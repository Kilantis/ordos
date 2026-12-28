package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"slices"

	"code.kilantis.com/ordos/internal/cliargs"
)

const (
	inputUsage    = "ordosw input"
	inputGetUsage = "ordosw input get ID/KEY DESTINATION"
)

// runInput prints the inputs of the job's step, or downloads a file of one.
func runInput(ctx context.Context, h *host, args []string, out, errs io.Writer) int {
	if len(args) > 0 && args[0] == "get" {
		return getInput(ctx, h, args[1:], out, errs)
	}
	flags := flag.NewFlagSet("input", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	filter := inputFilter{}
	flags.BoolVar(&filter.last, "last", false, "only the latest of the selected inputs")
	flags.StringVar(&filter.step, "step", "", "only what this step produced")
	flags.StringVar(&filter.name, "name", "", "only the inputs with this name")
	run := func() error {
		positional, err := cliargs.Parse(flags, args)
		if err != nil {
			return err
		}
		if len(positional) > 0 {
			return fmt.Errorf("unknown command %q; use get, or options alone", positional[0])
		}
		return printInputs(ctx, h, filter, out)
	}
	err := run()
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(out, inputGetUsage)
	}
	return finishCommand(err, "input", inputUsage, flags, out, errs)
}

type inputFilter struct {
	last       bool
	step, name string
}

func (f inputFilter) accepts(raw json.RawMessage) (bool, error) {
	var item struct {
		Name   string `json:"name"`
		Origin struct {
			Step string `json:"step"`
		} `json:"origin"`
	}
	err := json.Unmarshal(raw, &item)
	return (f.name == "" || item.Name == f.name) && (f.step == "" || item.Origin.Step == f.step), err
}

// printInputs prints an array whatever the number of items.
func printInputs(ctx context.Context, h *host, filter inputFilter, out io.Writer) error {
	request, err := h.newRequest(ctx, http.MethodGet, "input", nil, nil)
	if err != nil {
		return err
	}
	response, err := h.send(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	var answer struct {
		Items []json.RawMessage `json:"items"`
	}
	if err := json.NewDecoder(response.Body).Decode(&answer); err != nil {
		return fmt.Errorf("reading the inputs: %w", err)
	}
	selected := []json.RawMessage{}
	for _, item := range answer.Items {
		accepted, err := filter.accepts(item)
		if err != nil {
			return fmt.Errorf("reading an input: %w", err)
		}
		if accepted {
			selected = append(selected, item)
		}
	}
	if filter.last && len(selected) > 1 {
		selected = slices.Clip(selected[len(selected)-1:])
	}
	return json.NewEncoder(out).Encode(selected)
}

func getInput(ctx context.Context, h *host, args []string, out, errs io.Writer) int {
	flags := flag.NewFlagSet("input get", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	err := h.filesCaller("input", errs).GetInput(ctx, flags, args, out)
	return finishCommand(err, "input", inputGetUsage, flags, out, errs)
}
