package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"

	"code.kilantis.com/ordos/internal/cliargs"
	files "code.kilantis.com/ordos/internal/objects/cli"
	"code.kilantis.com/ordos/internal/worker"
)

const (
	outputAddUsage    = "ordosw output add NAME"
	outputActionUsage = "ordosw output action NAME"
)

// runOutput hands items over to the later steps, or reports the step's action.
func runOutput(ctx context.Context, h *host, args []string, out, errs io.Writer) int {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(out, outputAddUsage+" [--data TEXT | --data-json JSON] [--file PATH...]")
		fmt.Fprintln(out, outputActionUsage+" [--element TYPE] [--id ID] [--body FILE | --body-json JSON]")
		return 0
	}
	switch args[0] {
	case "action":
		return sendAction(ctx, h, args[1:], errs)
	case "add":
		return addOutput(ctx, h, args[1:], out, errs)
	}
	fmt.Fprintf(errs, "output: unknown command %q; use add or action\n", args[0])
	return failureExitCode
}

// addedOutput is what the command prints: the item as a later step finds it in
// its inputs, and what became of it.
type addedOutput struct {
	ID      string       `json:"id"`
	Name    string       `json:"name"`
	Outcome string       `json:"outcome"`
	Files   []files.Sent `json:"files"`
}

func addOutput(ctx context.Context, h *host, args []string, out, errs io.Writer) int {
	flags := flag.NewFlagSet("output add", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.String("data", "", "text of the item")
	flags.String("data-json", "", "JSON value of the item")
	var paths []string
	flags.Func("file", "file to join, under its own name, or directory to join with its files; repeatable", func(path string) error {
		paths = append(paths, path)
		return nil
	})
	run := func() error {
		positional, err := cliargs.Parse(flags, args)
		if err != nil {
			return err
		}
		if len(positional) != 1 || positional[0] == "" {
			return errors.New("add expects NAME")
		}
		data, err := outputData(flags)
		if err != nil {
			return err
		}
		added, err := h.addOutput(ctx, positional[0], data, paths, errs)
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(added)
	}
	return finishCommand(run(), "output", outputAddUsage, flags, out, errs)
}

func outputData(flags *flag.FlagSet) (json.RawMessage, error) {
	var data json.RawMessage
	var err error
	flags.Visit(func(f *flag.Flag) {
		if f.Name != "data" && f.Name != "data-json" {
			return
		}
		if data != nil {
			err = errors.New("use --data or --data-json, not both")
			return
		}
		if f.Name == "data" {
			data, err = json.Marshal(f.Value.String())
			return
		}
		data = json.RawMessage(f.Value.String())
		if !json.Valid(data) {
			err = errors.New("--data-json is not valid JSON")
		}
	})
	return data, err
}

// addOutput sends the files, then the item that holds them: no step sees a part
// of an item.
func (h *host) addOutput(ctx context.Context, name string, data json.RawMessage, paths []string, errs io.Writer) (addedOutput, error) {
	added := addedOutput{ID: files.NewID(), Name: name}
	var err error
	if added.Files, err = h.filesCaller("output", errs).SendNew(ctx, []string{"outputs", added.ID, "files"}, paths); err != nil {
		return added, err
	}
	item := struct {
		ID   string          `json:"id"`
		Name string          `json:"name"`
		Data json.RawMessage `json:"data,omitempty"`
	}{added.ID, name, data}
	// Adding the same item again changes nothing.
	err = worker.CallWithRetries(ctx, "adding the output", defaultRetryLimit, func() error {
		response, err := h.sendJSON(ctx, "outputs", item)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		var answer struct {
			Outcome string `json:"outcome"`
		}
		err = json.NewDecoder(response.Body).Decode(&answer)
		added.Outcome = answer.Outcome
		return err
	})
	return added, err
}
