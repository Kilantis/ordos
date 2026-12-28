// Command ordosw runs inside a job container. With no arguments it fetches the
// manifest, executes commands, uploads logs,
// and reports the outcome. Jobs invoke context to read their run context, or
// objects, input, output, memory, knowledge, search, elements, entries, cache,
// secret and variable to exchange resources, or usage and tokens to report
// measurements.
//
// A reported job failure still exits zero: a nonzero container exit signals a
// worker failure and causes a retry, which would otherwise repeat failed job
// commands. Invalid manifests and worker invocation errors exit nonzero.
//
// Transient host failures are retried until success or cancellation by the
// engine. Permanent refusals, such as expired tokens or denied scopes, fail
// immediately. A permanent log refusal stops log delivery while commands and
// outcome reporting continue.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/worker"
)

// failureExitCode signals a worker failure at the container level. For action or
// resource commands invoked by a job command, it is instead that command's failure status.
const failureExitCode = 1

// defaultRetryLimit caps backoff before a manifest supplies the configured cap,
// and for action calls that do not fetch a manifest. Five minutes is the worker's
// policy balancing retry traffic during outages against recovery delay.
const defaultRetryLimit = 5 * time.Minute

// version is set by the build script; plain go builds report dev.
var version = "dev"

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "--version" || os.Args[1] == "version") {
		fmt.Println("ordosw " + version)
		return
	}
	// Forward container stop signals through the context to the current command.
	// Execution reports final logs/outcomes using a context without cancellation.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Getenv, os.Stderr))
}

// run dispatches the command and returns its exit status.
func run(ctx context.Context, args []string, env func(string) string, errs io.Writer) int {
	if len(args) > 0 && args[0] == "validate" {
		return runValidate(args[1:], os.Stdin, errs)
	}
	config, err := readEnvironment(env)
	if err != nil {
		fmt.Fprintln(errs, err)
		return failureExitCode
	}
	client, err := newHost(config)
	if err != nil {
		fmt.Fprintln(errs, err)
		return failureExitCode
	}
	if len(args) == 0 {
		return runJob(ctx, client, errs)
	}
	switch args[0] {
	case "output":
		if len(args) > 1 && args[1] == "action" {
			return sendAction(ctx, client, args[2:], errs)
		}
		return runResources(ctx, client, args[0], args[1:], os.Stdout, errs)
	case "secret":
		return runSecret(ctx, client, args[1:], errs)
	case "variable":
		return runVariable(ctx, client, args[1:], os.Stdout, errs)
	case "objects", "input":
		return runResources(ctx, client, args[0], args[1:], os.Stdout, errs)
	case "cache":
		return runCache(ctx, client, args[1:], os.Stdout, errs)
	case "elements":
		return runElements(ctx, client, args[1:], os.Stdout, errs)
	case "entries":
		return runEntries(ctx, client, args[1:], os.Stdout, errs)
	case "memory", "knowledge":
		return runCollection(ctx, client, corpus.Collection(args[0]), args[1:], os.Stdin, os.Stdout, errs)
	case "search":
		return runSearch(ctx, client, args[1:], os.Stdout, errs)
	case "context":
		return showContext(ctx, client, args[1:], os.Stdout, errs)
	case "identity-token":
		return identityToken(ctx, client, args[1:], os.Stdout, errs)
	case "usage":
		return sendUsage(ctx, client, args[1:], errs)
	case "tokens":
		return sendTokens(ctx, client, args[1:], errs)
	}
	fmt.Fprintf(errs, "unknown subcommand %q; use objects, input, output, cache, elements, entries, memory, knowledge, search, context, identity-token, secret, variable, validate, usage, tokens, or no arguments to run the job\n", args[0])
	return failureExitCode
}

// runJob executes the job attempt assigned to this container.
func runJob(ctx context.Context, client *host, errs io.Writer) int {
	job, err := fetchManifest(ctx, client)
	if err != nil {
		fmt.Fprintln(errs, err)
		return failureExitCode
	}
	// Commands inherit this credential; mask it even if the manifest omits it.
	job.MaskValues = append(job.MaskValues, client.token, client.refreshToken)
	stopRenewal := client.keepCredentialsActive(context.WithoutCancel(ctx))
	defer stopRenewal()
	// Pass real stream files. A non-file stdin reader makes os/exec start a copy
	// goroutine that can delay command completion until the copy finishes.
	streams := worker.IO{In: os.Stdin, Out: os.Stdout, Errs: os.Stderr}
	putSelfOnPath(errs)
	if err := worker.Run(ctx, job, streams, client); err != nil {
		// Manifest validation failures occur before any outcome is reported.
		fmt.Fprintln(errs, err)
		return failureExitCode
	}
	// Job outcomes, including command failures, have already been reported.
	return 0
}

// putSelfOnPath prepends this executable's directory so job shells can invoke
// ordosw subcommands, even when the worker was downloaded outside PATH.
// Prepending also overrides older workers included in the image. os.Executable
// handles alternate installation locations without coupling execution to ordos.
// Failures are logged but do not abort the job: commands not invoking ordosw can
// still run, and retrying the container would not fix its PATH setup.
func putSelfOnPath(errs io.Writer) {
	self, err := os.Executable()
	if err != nil {
		fmt.Fprintf(errs, "locating worker executable for PATH: %v\n", err)
		return
	}
	path := filepath.Dir(self)
	if existing := os.Getenv("PATH"); existing != "" {
		path += string(os.PathListSeparator) + existing
	}
	if err := os.Setenv("PATH", path); err != nil {
		fmt.Fprintf(errs, "updating PATH to include the worker directory: %v\n", err)
	}
}

// sendAction reports an action, optional element ID and body. The workflow
// transition determines the emitted event; the job supplies only its action.
func sendAction(ctx context.Context, to *host, args []string, errs io.Writer) int {
	set := flag.NewFlagSet("ordosw output action", flag.ContinueOnError)
	set.SetOutput(errs)
	element := set.String("element", "", "element type for the successor run")
	id := set.String("id", "", "element identifier for the successor run")
	file := set.String("body", "", "file containing the action body")
	inline := set.String("body-json", "", "inline action body")
	named, err := readFlags(set, args)
	if err != nil {
		return failureExitCode
	}
	switch {
	case named == "":
		fmt.Fprintln(errs, "action name required")
		return failureExitCode
	case *file != "" && *inline != "":
		fmt.Fprintln(errs, "--body and --body-json are mutually exclusive")
		return failureExitCode
	}
	body := *inline
	if *file != "" {
		input, err := os.Open(*file)
		if err != nil {
			fmt.Fprintf(errs, "opening action %s body: %v\n", named, err)
			return failureExitCode
		}
		content, err := io.ReadAll(io.LimitReader(input, protocol.MaxActionBytes+1))
		_ = input.Close()
		if err != nil {
			fmt.Fprintf(errs, "reading action %s body: %v\n", named, err)
			return failureExitCode
		}
		body = string(content)
	}
	if len(body) > protocol.MaxActionBytes {
		fmt.Fprintf(errs, "action %s: body exceeds %d bytes\n", named, protocol.MaxActionBytes)
		return failureExitCode
	}
	// JSON replaces invalid UTF-8 silently. Reject it before encoding, reporting
	// only the size so potentially sensitive body contents do not reach stderr.
	if !utf8.ValidString(body) {
		fmt.Fprintf(errs, "action %s: body contains invalid UTF-8 (%d bytes)\n",
			named, len(body))
		return failureExitCode
	}
	payload := protocol.Action{Name: named, ElementType: *element, ElementID: *id, Body: body}
	encoded, err := json.Marshal(payload)
	if err != nil || len(encoded) > protocol.MaxActionBytes {
		fmt.Fprintf(errs, "action %s: encoded request exceeds %d bytes\n", named, protocol.MaxActionBytes)
		return failureExitCode
	}
	if err := worker.CallWithRetries(ctx, "reporting step action", defaultRetryLimit,
		func() error { return to.Act(ctx, payload) }); err != nil {
		fmt.Fprintln(errs, err)
		return failureExitCode
	}
	return 0
}

// fetchManifest retries transient failures until success or cancellation, so a
// server restart does not turn manifest retrieval into a job failure.
func fetchManifest(ctx context.Context, to *host) (protocol.Job, error) {
	var job protocol.Job
	err := worker.CallWithRetries(ctx, "fetching job manifest", defaultRetryLimit, func() error {
		manifest, err := to.Manifest(ctx)
		job = manifest
		return err
	})
	return job, err
}

// readFlags accepts flags before or after one positional argument, matching ordos.
func readFlags(set *flag.FlagSet, args []string) (string, error) {
	positional, err := parseFlags(set, args)
	if err != nil {
		return "", err
	}
	if len(positional) == 0 {
		return "", nil
	}
	if len(positional) > 1 {
		fmt.Fprintf(set.Output(), "unexpected positional argument %q; want exactly one\n", positional[1])
		return "", errors.New("too many positional arguments")
	}
	return positional[0], nil
}

// environment identifies the server and the execution authorized by the token.
type environment struct {
	refreshToken string
	server       string
	token        string
	execution    string
	// caPEM adds public CA certificates to system trust.
	caPEM string
	// insecure skips certificate verification entirely, mirroring what
	// ignore-certificate already does for the bootstrap download.
	insecure bool
}

// Worker connection environment variables.
const (
	serverVariable       = "ORDOS_SERVER"
	tokenVariable        = "ORDOS_TOKEN"
	refreshTokenVariable = "ORDOS_REFRESH_TOKEN"
	executionVariable    = "ORDOS_EXECUTION"
	caPEMVariable        = "ORDOS_CA_PEM"
	insecureVariable     = "ORDOS_INSECURE"
)

// readEnvironment validates connection settings before any retryable API call.
func readEnvironment(env func(string) string) (environment, error) {
	config := environment{
		server:       strings.TrimRight(strings.TrimSpace(env(serverVariable)), "/"),
		token:        strings.TrimSpace(env(tokenVariable)),
		refreshToken: strings.TrimSpace(env(refreshTokenVariable)),
		execution:    strings.TrimSpace(env(executionVariable)),
		caPEM:        env(caPEMVariable),
		insecure:     strings.TrimSpace(env(insecureVariable)) != "",
	}
	for _, field := range []struct {
		name string
		want string
		got  string
	}{
		{serverVariable, "a server URL", config.server},
		{tokenVariable, "a job token", config.token},
		{executionVariable, "an execution identifier", config.execution},
	} {
		if field.got == "" {
			return environment{}, fmt.Errorf("field %s of the environment: want %s, got nothing", field.name, field.want)
		}
	}
	server, err := url.Parse(config.server)
	if err != nil || (server.Scheme != "http" && server.Scheme != "https") || server.Host == "" || server.RawQuery != "" || server.ForceQuery || server.Fragment != "" {
		return environment{}, fmt.Errorf("%s must be an HTTP or HTTPS base URL without a query or fragment, got %q",
			serverVariable, config.server)
	}
	return config, nil
}
