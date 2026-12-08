package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"code.kilantis.com/ordos/internal/corpus"
)

func showContext(ctx context.Context, client *host, args []string, out, errs io.Writer) int {
	if len(args) != 0 {
		fmt.Fprintln(errs, "usage: ordosw context")
		return failureExitCode
	}
	if err := writeContext(ctx, client, out); err != nil {
		fmt.Fprintln(errs, "read job context:", err)
		return failureExitCode
	}
	return 0
}

func writeContext(ctx context.Context, client *host, out io.Writer) error {
	request, err := client.newRequest(ctx, http.MethodGet, "context", nil, nil)
	if err != nil {
		return err
	}
	response, err := client.send(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	var captured corpus.JobContext
	if err = json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&captured); err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(captured)
}
