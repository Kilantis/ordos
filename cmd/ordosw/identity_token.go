package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"

	"code.kilantis.com/ordos/internal/cliargs"
)

// identityToken prints a job identity token for use with another service.
func identityToken(ctx context.Context, client *host, args []string, out, errs io.Writer) int {
	set := flag.NewFlagSet("ordosw identity-token", flag.ContinueOnError)
	set.SetOutput(errs)
	audience := set.String("audience", "", "requested token audience")
	positional, err := cliargs.Parse(set, args)
	if err != nil {
		return failureExitCode
	}
	if len(positional) != 0 || *audience == "" {
		fmt.Fprintln(errs, "usage: ordosw identity-token --audience <AUDIENCE>")
		return failureExitCode
	}
	response, err := client.sendJSON(ctx, "identityToken", struct {
		Audience string `json:"audience"`
	}{Audience: *audience})
	if err != nil {
		fmt.Fprintln(errs, "issue identity token:", err)
		return failureExitCode
	}
	defer response.Body.Close()
	var issued struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&issued); err != nil {
		fmt.Fprintln(errs, "decode identity token response:", err)
		return failureExitCode
	}
	if issued.Token == "" {
		fmt.Fprintln(errs, "server returned an empty identity token")
		return failureExitCode
	}
	if _, err := fmt.Fprintln(out, issued.Token); err != nil {
		fmt.Fprintln(errs, "write identity token:", err)
		return failureExitCode
	}
	return 0
}
