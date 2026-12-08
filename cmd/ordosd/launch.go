package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"code.kilantis.com/ordos/internal/access"
	authstore "code.kilantis.com/ordos/internal/access/store"
	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/configuration"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/execution"
	"code.kilantis.com/ordos/internal/execution/protocol"
	executionstore "code.kilantis.com/ordos/internal/execution/store"
	"code.kilantis.com/ordos/internal/objects"
	objectstore "code.kilantis.com/ordos/internal/objects/store"
	"code.kilantis.com/ordos/internal/runner"
	"code.kilantis.com/ordos/internal/workflow"
)

// launcher adapts the runner to workflow.Runtime. It builds container settings
// and job tokens, watches containers, and reports attempt completion to the
// engine. Actions and worker outcomes are read from persistent execution state.
//
// Reconciliation restores container watches after restart. Tokens issued by
// this process are kept only for masking; recovered watches have no local token.
type launcher struct {
	// Watches outlive individual scheduler rounds and use the server lifetime.
	lifetime context.Context

	runner runner.Runner
	engine *workflow.Engine[definitions.Job]
	signer *access.Signer
	log    *slog.Logger

	// wake schedules newly available work without waiting for the next tick.
	wake func()

	executions     *executionstore.Store
	files          *blobstore.Files
	objects        *objectstore.Store
	maxRunLogBytes int64

	// server is the address used by the worker and its download command.
	server string
	// ignoreCertificate disables certificate checks for the worker download
	// and, once received, for ordosw's own calls back to server.
	ignoreCertificate bool
	// trustedCA contains the public root PEM passed to each job.
	trustedCA     string
	vault         *authstore.Vault
	configuration func() configuration.Settings
	logLimit      func() int64

	// down suspends launches after runtime failures. Reconciliation clears it
	// after a successful health check; database failures must not set it.
	down atomic.Bool

	mu sync.Mutex
	// watching tracks launches and watches owned by this process.
	watching map[string]attemptWatch
}

// attemptWatch stores watch state, including the token to mask in worker output.
type attemptWatch struct {
	token        string
	refreshToken string
	// Keep the credentials actually passed to the runtime for masking even
	// if an operator rotates or deletes them before the runtime responds.
	registryPasswords []string
	// stop cancels creation before the runtime exposes a container to stop.
	// It is nil for watches restored by reconciliation.
	stop context.CancelFunc
}

// Start validates launch settings and starts container creation asynchronously.
// The scheduler calls this within a round; waiting for image pulls would block
// other jobs. The engine enforces the configured creating timeout.
func (l *launcher) Start(ctx context.Context, jobRunID string, spec workflow.JobRunSpec[definitions.Job]) error {
	if _, err := l.workerSettings(ctx, jobRunID); err != nil {
		return err
	}
	launch, token, err := l.compose(jobRunID, spec)
	if err != nil {
		return err
	}
	refreshToken, err := l.executions.IssueRefresh(ctx, jobRunID, time.Now().UTC())
	if err != nil {
		l.log.Error("cannot launch attempt: credential preparation failed", "attempt", jobRunID, "reason", l.maskRuntimeError(jobRunID, err))
		return nil
	}
	launch.Environment[refreshTokenVariable] = refreshToken
	// Keep a cancellation handle for creation before a container is discoverable.
	launching, stopLaunch := context.WithCancel(l.lifetime)
	l.mu.Lock()
	l.watching[jobRunID] = attemptWatch{token: token, refreshToken: refreshToken, stop: stopLaunch}
	l.mu.Unlock()
	go l.launchContainer(launching, jobRunID, launch)
	return nil
}

// Stop finds the container by attempt ID, including after a server restart.
// If no container is visible, it cancels creation owned by this process.
// Reconciliation removes any container created concurrently with cancellation.
// A missing container without local watch state returns an error for retry.
func (l *launcher) Stop(ctx context.Context, jobRunID string, grace time.Duration) (string, error) {
	diagnostic, err := l.stopContainer(ctx, jobRunID, grace)
	if err != nil {
		return diagnostic, err
	}
	_, err = l.executions.Log(jobRunID).CloseActions(ctx)
	return diagnostic, err
}

func (l *launcher) stopContainer(ctx context.Context, jobRunID string, grace time.Duration) (string, error) {
	// Allow both the container's shutdown grace and runtime response time.
	settings, err := l.workerSettings(ctx, jobRunID)
	if err != nil {
		return "", err
	}
	stopCtx, cancel := context.WithDeadline(ctx, time.Now().Add(grace).Add(settings.CleanupTimeout))
	defer cancel()
	containers, err := l.runner.ListContainers(stopCtx)
	if err != nil {
		return "", fmt.Errorf("listing containers to stop attempt %s: %w", jobRunID, l.maskRuntimeError(jobRunID, err))
	}
	for _, container := range containers {
		if container.ExecutionID != jobRunID {
			continue
		}
		diagnostic := l.maskRuntimeDiagnostic(jobRunID, container.Diagnostic)
		// Stop the startup wait before deletion can report pod loss as an
		// ordinary launch failure. A completed startup's Watch uses lifetime.
		l.stopLaunch(jobRunID)
		if err := l.runner.Stop(stopCtx, container.Handle, grace); err != nil {
			return "", fmt.Errorf("stopping the attempt %s: %w", jobRunID, l.maskRuntimeError(jobRunID, err))
		}
		return diagnostic, nil
	}
	if l.stopLaunch(jobRunID) {
		return "", nil
	}
	return "", fmt.Errorf("stopping attempt %s: no container or local launch found; retry during reconciliation", jobRunID)
}

// stopLaunch cancels creation if possible and reports whether local watch state
// exists. Recovered watches have no creation cancellation handle.
func (l *launcher) stopLaunch(jobRunID string) bool {
	l.mu.Lock()
	watch, exists := l.watching[jobRunID]
	l.mu.Unlock()
	if !exists {
		return false
	}
	if watch.stop != nil {
		watch.stop()
	}
	return true
}

// compose resolves the job environment and worker token.
func (l *launcher) compose(jobRunID string, spec workflow.JobRunSpec[definitions.Job]) (execution.Launch, string, error) {
	// Job settings and grants come from the captured attempt.
	captured, err := l.attemptValues(jobRunID, spec.Job)
	if err != nil {
		return execution.Launch{}, "", err
	}
	environment, err := resolveEnvironment(spec.Job, captured)
	if err != nil {
		return execution.Launch{}, "", fmt.Errorf("building environment for attempt %s: %w", jobRunID, err)
	}
	token, err := l.signer.Issue(access.Job{
		Execution: jobRunID,
		Run:       spec.RunID,
		Workflow:  spec.WorkflowID,
		Element:   spec.Element.String(),
		Step:      spec.StepName,
		Name:      spec.JobName,
	}, time.Now())
	if err != nil {
		return execution.Launch{}, "", err
	}
	environment[serverVariable] = l.server
	environment[executionVariable] = jobRunID
	environment[tokenVariable] = token
	// Job variables take precedence over declared entries.
	environment[protocol.ElementTypeVariable] = spec.Element.Type
	environment[protocol.ElementIDVariable] = spec.Element.ID
	environment[protocol.RunIDVariable] = spec.RunID
	environment[protocol.WorkflowVariable] = spec.WorkflowID
	environment[protocol.StepVariable] = spec.StepName
	environment[protocol.JobVariable] = spec.JobName
	environment[protocol.AttemptVariable] = strconv.Itoa(spec.Attempt)
	// Clear any image or job environment value when no workdir is declared.
	environment[workdirVariable] = spec.Job.Workdir
	if l.ignoreCertificate {
		// Apply the override to worker API calls as well as the download.
		environment[insecureVariable] = "1"
	} else if l.trustedCA != "" {
		environment[caPEMVariable] = l.trustedCA
	}
	// Project defaults and maximum apply at launch, as the job timeout does,
	// so a settings change affects the next attempt of an admitted run.
	settings := configuration.Defaults()
	if l.configuration != nil {
		settings = l.configuration()
	}
	resources, adjusted, err := settings.Compute.Resolve(spec.Job.Compute)
	if err != nil {
		return execution.Launch{}, "", fmt.Errorf("resolving compute for attempt %s: %w", jobRunID, err)
	}
	for _, change := range adjusted {
		l.log.Warn("job compute adjusted to project settings", "attempt", jobRunID, "change", change)
	}
	return execution.Launch{
		Image:       spec.Job.Image,
		Entrypoint:  entrypoint(l.ignoreCertificate, l.trustedCA != ""),
		Environment: environment,
		Requests:    resources.Requests,
		Limits:      resources.Limits,
		RunnerTags:  spec.Job.RunnerTags,
	}, token, nil
}

// Required worker connection and authentication variables.
const (
	serverVariable       = "ORDOS_SERVER"
	tokenVariable        = "ORDOS_TOKEN"
	refreshTokenVariable = "ORDOS_REFRESH_TOKEN"
	executionVariable    = "ORDOS_EXECUTION"
	// workdirVariable passes the declared working directory to the entrypoint.
	workdirVariable = "ORDOS_WORKDIR"
	// caPEMVariable carries public trust material, never the CA private key.
	caPEMVariable = "ORDOS_CA_PEM"
	// insecureVariable tells ordosw to skip certificate verification entirely,
	// mirroring ignore-certificate's effect on the bootstrap download.
	insecureVariable = "ORDOS_INSECURE"
)

// resolveEnvironment combines ordinary values with the captured secrets and
// variables the declaration names.
func resolveEnvironment(job definitions.Job, captured authstore.AttemptValues) (map[string]string, error) {
	environment := make(map[string]string, len(job.Env)+len(job.Secrets)+len(job.Variables)+3)
	for variable, value := range job.Env {
		environment[variable] = value
	}
	for _, source := range []struct {
		field, noun string
		references  map[string]string
		values      map[string]string
	}{
		{"secrets", "secret", job.Secrets, captured.Secrets},
		{"variables", "variable", job.Variables, captured.Variables},
	} {
		for variable, name := range source.references {
			value, ok := source.values[name]
			if !ok {
				return nil, fmt.Errorf("field %s.%s: unknown %s name %s", source.field, variable, source.noun, quote(name))
			}
			environment[variable] = value
		}
	}
	return environment, nil
}

// launchContainer creates and watches the container. Runtime unavailability leaves the
// attempt pending for reconciliation. Retrying creation by attempt ID reuses
// an existing container rather than starting a duplicate.
func (l *launcher) launchContainer(ctx context.Context, jobRunID string, launch execution.Launch) {
	if l.down.Load() {
		// Reconciliation retries after a successful runtime health check.
		l.log.Info("launch deferred: runtime unavailable", "attempt", jobRunID)
		l.forget(jobRunID)
		return
	}
	// Registry credentials are resolved here rather than captured with the
	// attempt: an image is pulled when the container starts, so a rotated
	// credential must apply to the next launch, including a retry.
	registries, err := l.registries(ctx)
	if err != nil {
		l.log.Error("cannot launch attempt: registry credentials are unavailable", "attempt", jobRunID, "reason", err)
		if ctx.Err() == nil && l.end(jobRunID, workflow.FailureCreate, "registry credentials are unavailable") {
			l.closeLog(jobRunID)
		}
		l.forget(jobRunID)
		return
	}
	if len(registries) > 0 {
		passwords := make([]string, 0, len(registries))
		for _, registry := range registries {
			passwords = append(passwords, registry.Password)
		}
		l.mu.Lock()
		watch := l.watching[jobRunID]
		watch.registryPasswords = passwords
		l.watching[jobRunID] = watch
		l.mu.Unlock()
	}
	handle, err := l.runner.Start(ctx, runner.Job{
		ExecutionID: jobRunID,
		Image:       launch.Image,
		Entrypoint:  launch.Entrypoint,
		Environment: launch.Environment,
		Requests:    launch.Requests,
		Limits:      launch.Limits,
		RunnerTags:  launch.RunnerTags,
		Registries:  registries,
	})
	if err != nil {
		switch {
		case ctx.Err() != nil:
			// Local cancellation or server shutdown must not overwrite the
			// attempt's outcome with a creation failure.
		case errors.Is(err, runner.ErrRuntimeDown):
			l.down.Store(true)
			l.log.Error("launch failed: runtime unavailable",
				"attempt", jobRunID, "reason", l.maskRuntimeError(jobRunID, err))
		default:
			if l.end(jobRunID, kindOf(runner.FailureOf(err)), runner.Diagnostic(err)) {
				l.closeLog(jobRunID)
			}
		}
		l.forget(jobRunID)
		return
	}
	l.watch(jobRunID, handle)
}

// watch records startup and waits for container completion. Callers register
// the attempt in watching first to prevent duplicate reconciliation watches.
func (l *launcher) watch(jobRunID string, handle runner.Handle) {
	defer l.forget(jobRunID)
	// A worker may already have requested its manifest and advanced to running.
	if attempt, err := l.engine.GetJobRun(l.lifetime, jobRunID); err == nil && attempt.Status.State == workflow.JobRunCreating {
		if err := l.engine.SetJobRunState(l.lifetime, jobRunID, workflow.JobRunStarting); err != nil {
			l.log.Info("could not mark attempt starting", "attempt", jobRunID, "reason", l.maskRuntimeError(jobRunID, err))
		}
	}
	code, err := l.runner.Watch(l.lifetime, handle)
	if l.lifetime.Err() != nil {
		// Server shutdown must not record a job failure here. Reconciliation
		// in the next process determines the remaining runtime state.
		return
	}
	var settled bool
	if err != nil {
		if errors.Is(err, runner.ErrRuntimeDown) {
			// A broken runtime connection does not establish job failure.
			l.down.Store(true)
			l.log.Error("watch interrupted: runtime unavailable",
				"attempt", jobRunID, "reason", l.maskRuntimeError(jobRunID, err))
			return
		}
		settled = l.endOnRuntimeLoss(jobRunID, runner.Diagnostic(err))
	} else {
		settled = l.endOnOutcome(jobRunID, code)
	}
	if !settled {
		return
	}
	// Keep the runtime's exit status until completion is durable. A failed
	// cleanup leaves a terminal attempt's container for reconciliation.
	settings, err := l.workerSettings(l.lifetime, jobRunID)
	if err != nil {
		l.log.Error("reading cleanup settings failed", "attempt", jobRunID, "reason", l.maskRuntimeError(jobRunID, err))
		return
	}
	cleanupCtx, cancel := context.WithTimeout(l.lifetime, settings.CleanupTimeout)
	defer cancel()
	if err := l.runner.Stop(cleanupCtx, handle, 0); err != nil {
		l.log.Error("removing settled attempt container failed", "attempt", jobRunID, "reason", l.maskRuntimeError(jobRunID, err))
	}
	l.closeLog(jobRunID)
}

// endOnOutcome settles the attempt from the persisted worker outcome. Command
// failures are reported through the API; a normally completed worker exits zero.
// If no outcome is available, the container exit code is used in the failure
// diagnostic. A recorded outcome takes precedence over that code.
func (l *launcher) endOnOutcome(jobRunID string, code int32) bool {
	progress, err := l.executions.Log(jobRunID).Progress(l.lifetime)
	if err != nil {
		l.log.Error("reading worker outcome failed; completion deferred", "attempt", jobRunID, "reason", l.maskRuntimeError(jobRunID, err))
		return false
	}
	if progress.Outcome == nil {
		return l.settle(jobRunID, workflow.JobRunFailed, workflow.Failure{Kind: workflow.FailureWorkerLost, ExitCode: int(code)},
			fmt.Sprintf("container exited with code %d without a worker outcome", code))
	}
	outcome := *progress.Outcome
	switch {
	case outcome.Status == nil && outcome.Failed == "":
		// A malformed outcome cannot establish command success or failure.
		return l.settle(jobRunID, workflow.JobRunFailed, workflow.Failure{Kind: workflow.FailureWorkerLost, ExitCode: int(code)},
			fmt.Sprintf("container exited with code %d; worker outcome has neither status nor failure", code))
	case outcome.Failed != "":
		// Preparation or artifact failures have no command exit status.
		return l.settle(jobRunID, workflow.JobRunFailed, workflow.Failure{Kind: workflow.FailureWorker, ExitCode: int(code)}, outcome.Failed)
	case *outcome.Status == 0:
		return l.settle(jobRunID, workflow.JobRunSucceeded, workflow.Failure{}, progress.ArtifactError)
	default:
		return l.settle(jobRunID, workflow.JobRunFailed,
			workflow.Failure{Kind: workflow.FailureExited, ExitCode: *outcome.Status},
			fmt.Sprintf("job commands exited with code %d", *outcome.Status))
	}
}

// end records a failed attempt with the supplied failure category and detail.
func (l *launcher) end(jobRunID string, kind workflow.FailureKind, detail string) bool {
	return l.settle(jobRunID, workflow.JobRunFailed, workflow.Failure{Kind: kind}, detail)
}

// settle reads the persisted action and confirms durable completion.
// The engine refuses late completion reports for terminal attempts, preserving
// an outcome already recorded by cancellation or another completion path.
func (l *launcher) settle(jobRunID string, state workflow.JobRunState, failed workflow.Failure, detail string) bool {
	action, err := l.executions.Log(jobRunID).CloseActions(l.lifetime)
	if err != nil {
		l.log.Error("closing attempt actions failed; completion deferred", "attempt", jobRunID, "reason", l.maskRuntimeError(jobRunID, err))
		return false
	}
	var result workflow.Result
	if action != nil {
		result.Action, result.OutputContent = action.Name, action.Body
		if action.ElementID != "" || action.ElementType != "" {
			attempt, err := l.engine.GetJobRun(l.lifetime, jobRunID)
			if err != nil {
				l.log.Error("reading attempt element failed; completion deferred", "attempt", jobRunID, "reason", l.maskRuntimeError(jobRunID, err))
				return false
			}
			element := actionElement(attempt.Spec.Element, *action)
			result.Element = &element
		}
	}
	result.Failure = failed
	if detail != "" {
		result.Detail = l.maskRuntimeDiagnostic(jobRunID, detail)
	}
	if state == workflow.JobRunSucceeded {
		attempt, err := l.engine.GetJobRun(l.lifetime, jobRunID)
		if err != nil {
			l.log.Error("reading attempt for output failed; completion deferred", "attempt", jobRunID, "reason", l.maskRuntimeError(jobRunID, err))
			return false
		}
		if attempt.Status.State.IsTerminal() {
			return true
		}

		definition, err := l.engine.GetRunWorkflow(l.lifetime, attempt.Spec.RunID)
		if err != nil {
			l.log.Error("reading output producer failed; completion deferred", "attempt", jobRunID, "reason", err)
			return false
		}
		producer := jobSetsOutput(definition.Spec, attempt.Spec.StepName, attempt.Spec.JobName)
		if slices.Contains(attempt.Spec.Job.Access.ObjectsWrite(producer), objects.Output) {
			if err := l.objects.Freeze(l.lifetime, "output/"+jobRunID); err != nil {
				l.log.Error("closing attempt output failed; completion deferred", "attempt", jobRunID, "reason", err)
				return false
			}
			files, err := l.objects.List(l.lifetime, "output/"+jobRunID, objects.ListOptions{Limit: 1})
			if err != nil {
				l.log.Error("reading closed attempt output failed; completion deferred", "attempt", jobRunID, "reason", err)
				return false
			}
			if len(files.Items) > 0 {
				result.OutputKey = "input/output/" + jobRunID
				if err := l.objects.Snapshot(l.lifetime, "output/"+jobRunID, result.OutputKey); err != nil && !errors.Is(err, objects.ErrConflict) {
					l.log.Error("preserving attempt output failed; completion deferred", "attempt", jobRunID, "reason", err)
					return false
				}
			}
		}
	}
	switch err := l.engine.EndJobRun(l.lifetime, jobRunID, state, result); {
	case err == nil:
		// Completion can make another attempt or step ready immediately.
		l.wake()
		return true
	case isRefusal(err):
		attempt, readErr := l.engine.GetJobRun(l.lifetime, jobRunID)
		if readErr == nil && attempt.Status.State.IsTerminal() {
			return true
		}
		l.log.Error("attempt completion refused", "attempt", jobRunID, "reason", l.maskRuntimeError(jobRunID, err))
	default:
		l.log.Error("recording attempt completion failed", "attempt", jobRunID, "state", state, "reason", err)
	}
	return false
}

// isRefusal identifies engine validation errors.
func isRefusal(err error) bool {
	var refused *workflow.Refusal
	return errors.As(err, &refused)
}

// forget removes watch state and releases the creation context.
func (l *launcher) forget(jobRunID string) {
	l.mu.Lock()
	watch := l.watching[jobRunID]
	delete(l.watching, jobRunID)
	l.mu.Unlock()
	if watch.stop != nil {
		watch.stop()
	}
}

// registerWatch registers a watch if the attempt is not already tracked locally.
func (l *launcher) registerWatch(jobRunID string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, exists := l.watching[jobRunID]; exists {
		return false
	}
	l.watching[jobRunID] = attemptWatch{}
	return true
}

// hasWatch includes in-flight creation, preventing reconciliation from declaring
// a container lost before the launch has finished.
func (l *launcher) hasWatch(jobRunID string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, exists := l.watching[jobRunID]
	return exists
}

// tokenOf returns the locally issued token, or empty for a recovered watch.
func (l *launcher) tokenOf(jobRunID string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.watching[jobRunID].token
}

// kindOf translates runner failure stages to engine failure categories.
func kindOf(failure runner.Failure) workflow.FailureKind {
	switch failure {
	case runner.ConfigurationError:
		return workflow.FailureConfiguration
	case runner.StartError:
		return workflow.FailureStart
	case runner.RunError:
		return workflow.FailureRuntimeLost
	}
	return workflow.FailureCreate
}

// entrypoint downloads and executes the worker without runtime-specific file
// injection. Architecture is detected inside the container because an ordos project
// can launch on different architectures. Images need a shell and curl or wget.
// Download failures appear on container stderr before the worker API is usable.
// BusyBox wget cannot accept a CA file. Keep those images usable with an
// unverified download and a warning; ordosw still verifies its API calls.
func entrypoint(ignoreCertificate, trustedCA bool) []string {
	curlVerify, wgetDownload := "", `wget -q -O "$worker" "$ORDOS_SERVER/api/v1/workers/$arch"`
	switch {
	case ignoreCertificate:
		curlVerify = " -k"
		wgetDownload = `wget -q --no-check-certificate -O "$worker" "$ORDOS_SERVER/api/v1/workers/$arch"`
	case trustedCA:
		curlVerify = ` --cacert "$ca"`
		wgetDownload = strings.Join([]string{
			`if wget --help 2>&1 | grep -q -- '--ca-certificate'; then`,
			`  wget -q --ca-certificate="$ca" -O "$worker" "$ORDOS_SERVER/api/v1/workers/$arch"`,
			`else`,
			`  echo "warning: this image's wget cannot verify the generated certificate; downloading $worker without verification" >&2`,
			`  wget -q --no-check-certificate -O "$worker" "$ORDOS_SERVER/api/v1/workers/$arch"`,
			`fi`,
		}, "\n  ")
	}
	prepareCA := ""
	if trustedCA && !ignoreCertificate {
		prepareCA = strings.Join([]string{
			`export ORDOS_CA_FILE="${ORDOS_CA_FILE:-$HOME/.ordos/ca.pem}"`,
			`ca="$ORDOS_CA_FILE"`,
			`mkdir -p "$(dirname "$ca")" || { echo "cannot create CA directory for: $ca" >&2; exit 1; }`,
			`printf '%s' "$ORDOS_CA_PEM" > "$ca" || { echo "cannot write CA file: $ca" >&2; exit 1; }`,
		}, "\n")
	}
	return []string{"/bin/sh", "-c", strings.Join([]string{
		"set -e",
		// Use the declared workdir or the image's working directory as HOME.
		// The worker and job files require write access there.
		`if [ -n "${ORDOS_WORKDIR:-}" ]; then`,
		`  cd "$ORDOS_WORKDIR" 2>/dev/null || { echo "workdir $ORDOS_WORKDIR does not exist in the image or cannot be entered" >&2; exit 1; }`,
		`fi`,
		`[ -w . ] || { echo "working directory $(pwd) is not writable by user $(id -u)" >&2; exit 1; }`,
		`export HOME="$(pwd)"`,
		prepareCA,
		`arch="$(uname -m)"`,
		`case "$arch" in x86_64|amd64) arch=amd64 ;; aarch64|arm64) arch=arm64 ;; esac`,
		`worker="` + runner.Binary + `"`,
		`mkdir -p "$(dirname "$worker")"`,
		`if command -v curl >/dev/null 2>&1; then`,
		`  curl -fsS` + curlVerify + ` -o "$worker" "$ORDOS_SERVER/api/v1/workers/$arch"`,
		`elif command -v wget >/dev/null 2>&1; then`,
		`  ` + wgetDownload,
		`else`,
		`  echo "worker download requires curl or wget in the job image" >&2`,
		`  exit 1`,
		`fi`,
		`chmod +x "$worker"`,
		`exec "$worker"`,
	}, "\n")}
}

// registries resolves the configured image-pull credentials for a launch.
// An installation without any pulls anonymously, as it did before credentials
// could be configured.
//
// The returned passwords are credentials: they reach the driver and its
// masking, never a log, an error or a container specification.
func (l *launcher) registries(ctx context.Context) ([]runner.Registry, error) {
	if l.vault == nil {
		return nil, nil
	}
	configured, err := l.vault.ResolveRegistries(ctx)
	if err != nil {
		return nil, err
	}
	credentials := make([]runner.Registry, 0, len(configured))
	for _, one := range configured {
		credentials = append(credentials, runner.Registry{Host: one.Host, Username: one.Username, Password: one.Password})
	}
	return credentials, nil
}

// endOnRuntimeLoss preserves a reported outcome even when the container is gone.
func (l *launcher) endOnRuntimeLoss(jobRunID, detail string) bool {
	progress, err := l.executions.Log(jobRunID).Progress(l.lifetime)
	if err != nil {
		l.log.Error("reading worker outcome failed; completion deferred", "attempt", jobRunID, "reason", l.maskRuntimeError(jobRunID, err))
		return false
	}
	if progress.Outcome != nil && (progress.Outcome.Status != nil || progress.Outcome.Failed != "") {
		return l.endOnOutcome(jobRunID, 0)
	}
	return l.end(jobRunID, workflow.FailureRuntimeLost, detail)
}
