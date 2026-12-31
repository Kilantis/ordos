// Command ordosw runs inside a job container. With no arguments it fetches the
// manifest, executes commands, uploads logs and reports the outcome. The job's
// commands invoke it with a subcommand to read their context, exchange
// resources with the server or report measurements. Invoked as ordos, it runs
// the commands of the standard API with the roles of the job.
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

	"code.kilantis.com/ordos/internal/cliargs"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/execution/protocol"
	files "code.kilantis.com/ordos/internal/objects/cli"
	"code.kilantis.com/ordos/internal/ordoscli"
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
		name := "ordosw"
		if filepath.Base(os.Args[0]) == clientName {
			name = clientName
		}
		fmt.Println(name, version)
		return
	}
	// Forward container stop signals through the context to the current command.
	// Execution reports final logs/outcomes using a context without cancellation.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if filepath.Base(os.Args[0]) == clientName {
		os.Exit(runClient(ctx, os.Args[1:], os.Getenv, os.Stderr))
	}
	os.Exit(run(ctx, os.Args[1:], os.Getenv, os.Stderr))
}

// clientName is how a job calls this executable to use the standard API.
const clientName = "ordos"

// runClient runs an ordos command as the job.
func runClient(ctx context.Context, args []string, env func(string) string, errs io.Writer) int {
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
	return ordoscli.Job{Server: client.server, Transport: client.client.Transport, Token: client.accessToken}.Main(ctx, version, args)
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
		return runOutput(ctx, client, args[1:], os.Stdout, errs)
	case "input":
		return runInput(ctx, client, args[1:], os.Stdout, errs)
	case "secret":
		return runSecret(ctx, client, args[1:], errs)
	case "variable", "parameter":
		return runValue(ctx, client, args[0], args[1:], os.Stdout, errs)
	case "files", "scratch", "resources":
		return runFiles(ctx, client, files.Target(args[0]), args[0], args[1:], os.Stdin, os.Stdout, errs)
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
	case "brief":
		return showBrief(ctx, client, args[1:], os.Stdout, errs)
	case "context":
		return showContext(ctx, client, args[1:], os.Stdout, errs)
	case "identity-token":
		return identityToken(ctx, client, args[1:], os.Stdout, errs)
	case "usage":
		return sendUsage(ctx, client, args[1:], errs)
	case "tokens":
		return sendTokens(ctx, client, args[1:], errs)
	}
	fmt.Fprintf(errs, "unknown subcommand %q; use brief, context, input, output, memory, knowledge, files, scratch, resources, search, cache, elements, entries, identity-token, secret, variable, parameter, validate, usage, tokens, or no arguments to run the job\n", args[0])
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
	restorePath, err := putSelfOnPath()
	if err != nil {
		fmt.Fprintln(errs, err)
		return failureExitCode
	}
	defer restorePath()
	if err := worker.Run(ctx, job, streams, client); err != nil {
		// Manifest validation failures occur before any outcome is reported.
		fmt.Fprintln(errs, err)
		return failureExitCode
	}
	// Job outcomes, including command failures, have already been reported.
	return 0
}

// Use a private directory so an existing ordos beside the worker cannot
// select another client or connection. Leave the image's files untouched.
func putSelfOnPath() (func(), error) {
	self, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("locating worker executable: %w", err)
	}
	dir, err := os.MkdirTemp(filepath.Dir(self), ".ordos-bin-")
	if err != nil {
		return nil, fmt.Errorf("creating job command directory: %w", err)
	}
	alias := filepath.Join(dir, clientName)
	previous := os.Getenv("PATH")
	restore := func() {
		_ = os.Setenv("PATH", previous)
		_ = os.Remove(alias)
		_ = os.Remove(dir)
	}
	if err := os.Symlink(self, alias); err != nil {
		restore()
		return nil, fmt.Errorf("making the ordos command available: %w", err)
	}
	path := dir + string(os.PathListSeparator) + filepath.Dir(self)
	if previous != "" {
		path += string(os.PathListSeparator) + previous
	}
	if err := os.Setenv("PATH", path); err != nil {
		restore()
		return nil, fmt.Errorf("updating PATH for job commands: %w", err)
	}
	return restore, nil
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
	positional, err := cliargs.Parse(set, args)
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
	if err != nil || (server.Scheme != "http" && server.Scheme != "https") || server.Hostname() == "" || server.User != nil || strings.Contains(config.server, "#") || server.RawQuery != "" || server.ForceQuery || server.Fragment != "" {
		return environment{}, fmt.Errorf("%s must be an HTTP or HTTPS base URL without credentials, query or fragment", serverVariable)
	}
	return config, nil
}
