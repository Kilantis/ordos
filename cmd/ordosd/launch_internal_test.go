package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/configuration"
	"code.kilantis.com/ordos/internal/execution"

	"code.kilantis.com/ordos/internal/compute"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/runner"
	"code.kilantis.com/ordos/internal/workflow"
)

func TestCompose_IdentityAndShortLivedToken(t *testing.T) {
	declared := workflow.Spec[definitions.Job]{Steps: []workflow.Step[definitions.Job]{{Name: "build", Jobs: []workflow.Job[definitions.Job]{{
		Name: "compile", Timeout: workflow.Duration(5 * time.Minute),
		Spec: definitions.Job{Image: "alpine", Commands: []definitions.Command{{Run: new("true")}}},
	}}}}}
	signer, err := access.NewSigner(access.HS256, []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatalf("creating signer: %v", err)
	}
	launcher := &launcher{signer: signer}
	_, token, err := launcher.compose(t.Context(), "attempt-1", workflow.JobRunSpec[definitions.Job]{
		RunID: "run-1", StepName: "build", JobName: "compile", Job: declared.Steps[0].Jobs[0].Spec,
	})
	if err != nil {
		t.Fatalf("composing attempt: %v", err)
	}
	claims, err := signer.Parse(token, time.Now())
	if err != nil {
		t.Fatalf("reading worker token: %v", err)
	}
	if claims.Execution != "attempt-1" || claims.Run != "run-1" || claims.Step != "build" || claims.Name != "compile" {
		t.Errorf("worker identity = %+v", claims)
	}
	if _, err := signer.Parse(token, time.Now().Add(4*time.Minute)); err != nil {
		t.Errorf("token expired before the declared execution timeout: %v", err)
	}
	if _, err := signer.Parse(token, time.Now().Add(access.JobTokenLifetime)); !errors.Is(err, access.ErrExpired) {
		t.Errorf("token after access lifetime: got %v, want ErrExpired", err)
	}
}

func TestKindOf_FailureCategories(t *testing.T) {
	for _, tc := range []struct {
		failure runner.Failure
		want    workflow.FailureKind
	}{
		{runner.CreateError, workflow.FailureCreate},
		{runner.ConfigurationError, workflow.FailureConfiguration},
		{runner.StartError, workflow.FailureStart},
		{runner.RunError, workflow.FailureRuntimeLost},
	} {
		if got := kindOf(tc.failure); got != tc.want {
			t.Errorf("kindOf(%s) = %q, want %q", tc.failure, got, tc.want)
		}
	}
}

func TestEntrypoint_WorkerDownload(t *testing.T) {
	command := entrypoint(false, false)
	if len(command) != 3 || command[0] != "/bin/sh" || command[1] != "-c" {
		t.Fatalf("entrypoint = %v, want a shell command", command)
	}
	for _, want := range []string{"$ORDOS_SERVER/api/v1/workers/", "uname -m", runner.Binary, "exec"} {
		if !strings.Contains(command[2], want) {
			t.Errorf("download command is missing %q", want)
		}
	}
	for _, unwanted := range []string{"--no-check-certificate", "-k", "--cacert", "ORDOS_CA_PEM"} {
		if strings.Contains(command[2], unwanted) {
			t.Errorf("plain download unexpectedly mentions %q", unwanted)
		}
	}
}

// ignore-certificate always wins: it disables verification outright for the
// bootstrap download, regardless of whether a generated CA is also supplied.
func TestEntrypoint_IgnoreCertificateTakesPriority(t *testing.T) {
	for _, trustedCA := range []bool{false, true} {
		command := entrypoint(true, trustedCA)[2]
		if !strings.Contains(command, "curl -fsS -k ") {
			t.Errorf("trustedCA=%t: curl does not skip verification: %s", trustedCA, command)
		}
		if !strings.Contains(command, "wget -q --no-check-certificate ") {
			t.Errorf("trustedCA=%t: wget does not skip verification: %s", trustedCA, command)
		}
		if strings.Contains(command, "ORDOS_CA_PEM") {
			t.Errorf("trustedCA=%t: ignored certificate still references the generated CA: %s", trustedCA, command)
		}
	}
}

// fakeRuntime provides container inventory and records calls without a daemon.
type fakeRuntime struct {
	containers []runner.Container
	stopped    []runner.Handle
	started    []runner.Job
	starts     int

	healthFault  error
	startFault   error
	runningFault error
}

func (r *fakeRuntime) CheckHealth(context.Context) error { return r.healthFault }

func (r *fakeRuntime) Start(_ context.Context, job runner.Job) (runner.Handle, error) {
	r.starts++
	r.started = append(r.started, job)
	return runner.Handle(""), r.startFault
}

func (r *fakeRuntime) Watch(context.Context, runner.Handle) (int32, error) { return 0, nil }

func (r *fakeRuntime) Stop(_ context.Context, handle runner.Handle, _ time.Duration) error {
	r.stopped = append(r.stopped, handle)
	return nil
}

func (r *fakeRuntime) ListContainers(context.Context) ([]runner.Container, error) {
	return r.containers, r.runningFault
}

func TestStopContainer_CancelsLocalCreation(t *testing.T) {
	// An image pull may still be running before a container is discoverable.
	runtime := &fakeRuntime{}
	launching, stopLaunch := context.WithCancel(context.Background())
	l := &launcher{
		runner:   runtime,
		log:      slog.New(slog.DiscardHandler),
		watching: map[string]attemptWatch{"an-attempt": {stop: stopLaunch}},
	}
	if _, err := l.stopContainer(context.Background(), "an-attempt", time.Second); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if launching.Err() == nil {
		t.Error("creation context was not cancelled")
	}
}

func TestStopContainer_MissingContainerWithoutLocalCreation(t *testing.T) {
	// A restarted server cannot cancel the previous process's creation context.
	l := &launcher{
		runner:   &fakeRuntime{},
		log:      slog.New(slog.DiscardHandler),
		watching: map[string]attemptWatch{},
	}
	_, err := l.stopContainer(context.Background(), "an-attempt", time.Second)
	if err == nil {
		t.Fatal("missing container: want a stop error")
	}
	if !strings.Contains(err.Error(), "an-attempt") {
		t.Errorf("stop error does not identify the attempt: %v", err)
	}
}

func TestStopContainer_DiscoveredContainer(t *testing.T) {
	runtime := &fakeRuntime{containers: []runner.Container{{ExecutionID: "an-attempt", Handle: runner.Handle("abc")}}}
	l := &launcher{runner: runtime, log: slog.New(slog.DiscardHandler), watching: map[string]attemptWatch{}}
	if _, err := l.stopContainer(context.Background(), "an-attempt", time.Second); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if len(runtime.stopped) != 1 || runtime.stopped[0] != runner.Handle("abc") {
		t.Errorf("stopped containers = %v, want abc", runtime.stopped)
	}
}

func TestForget_ReleasesCreationContext(t *testing.T) {
	_, stopLaunch := context.WithCancel(context.Background())
	released := false
	l := &launcher{watching: map[string]attemptWatch{"an-attempt": {stop: func() { released = true; stopLaunch() }}}}
	l.forget("an-attempt")
	if !released {
		t.Error("creation context was not released")
	}
	if l.hasWatch("an-attempt") {
		t.Error("attempt is still tracked")
	}
}

func TestLaunchContainer_MarksRuntimeUnavailable(t *testing.T) {
	// Runtime unavailability leaves the attempt for reconciliation.
	runtime := &fakeRuntime{startFault: fmt.Errorf("dialing the daemon: %w", runner.ErrRuntimeDown)}
	l := &launcher{
		lifetime: context.Background(),
		runner:   runtime,
		log:      slog.New(slog.DiscardHandler),
		watching: map[string]attemptWatch{"an-attempt": {}},
	}
	l.launchContainer(context.Background(), "an-attempt", execution.Launch{})
	if !l.down.Load() {
		t.Error("runtime was not marked unavailable")
	}
	if l.hasWatch("an-attempt") {
		t.Error("failed launch retained local watch state")
	}
}

func TestLaunchContainer_SkipsUnavailableRuntime(t *testing.T) {
	runtime := &fakeRuntime{}
	l := &launcher{
		lifetime: context.Background(),
		runner:   runtime,
		log:      slog.New(slog.DiscardHandler),
		watching: map[string]attemptWatch{"an-attempt": {}},
	}
	l.down.Store(true)
	l.launchContainer(context.Background(), "an-attempt", execution.Launch{})
	if runtime.starts != 0 {
		t.Errorf("starts while runtime unavailable = %d, want 0", runtime.starts)
	}
}

func TestReconcile_ProbesRuntimeRecovery(t *testing.T) {
	runtime := &fakeRuntime{healthFault: errors.New("daemon unavailable")}
	s := &server{
		log:      slog.New(slog.DiscardHandler),
		runner:   runtime,
		launcher: &launcher{watching: map[string]attemptWatch{}},
	}
	policy := configuration.Defaults()
	policy.CleanupTimeout = workflow.Duration(time.Second)
	s.runtimeSettings = &runtimeSettings{}
	s.runtimeSettings.current.Store(&policy)
	s.launcher.down.Store(true)
	s.reconcile(context.Background())
	if !s.launcher.down.Load() {
		t.Error("failed health check cleared unavailable state")
	}
	// A successful probe clears the flag before inventory is requested.
	runtime.healthFault = nil
	runtime.runningFault = errors.New("container inventory unavailable")
	s.reconcile(context.Background())
	if s.launcher.down.Load() {
		t.Error("successful health check retained unavailable state")
	}
}

func TestCompose_CAEnvironment(t *testing.T) {
	signer, err := access.NewSigner(access.HS256, []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	for _, insecure := range []bool{false, true} {
		l := &launcher{signer: signer, trustedCA: "public CA\n", ignoreCertificate: insecure}
		launch, _, err := l.compose(t.Context(), "attempt", workflow.JobRunSpec[definitions.Job]{RunID: "run"})
		if err != nil {
			t.Fatal(err)
		}
		want := l.trustedCA
		if insecure {
			want = ""
		}
		if launch.Environment[caPEMVariable] != want {
			t.Fatalf("CA = %q, want %q", launch.Environment[caPEMVariable], want)
		}
		if _, found := launch.Environment["ORDOS_CA_FILE"]; found {
			t.Fatal("CA path must be resolved by the entrypoint using the container HOME")
		}
	}
}

// Declared runner tags reach the runtime unchanged: the server does not
// interpret them, and the adapter decides what they mean.
func TestLaunch_CarriesRunnerTagsToTheRuntime(t *testing.T) {
	signer, err := access.NewSigner(access.HS256, []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatalf("creating signer: %v", err)
	}
	// Report the runtime as unavailable: the launch stops at Start, without
	// the engine this test does not provide.
	runtime := &fakeRuntime{startFault: fmt.Errorf("dialing the daemon: %w", runner.ErrRuntimeDown)}
	l := &launcher{
		lifetime: context.Background(),
		signer:   signer,
		runner:   runtime,
		log:      slog.New(slog.DiscardHandler),
		watching: map[string]attemptWatch{"an-attempt": {}},
	}
	job := definitions.Job{Image: "alpine", RunnerTags: []string{"claude", "cache"}}

	launch, _, err := l.compose(t.Context(), "an-attempt", workflow.JobRunSpec[definitions.Job]{RunID: "run-1", StepName: "build", JobName: "compile", Job: job})
	if err != nil {
		t.Fatalf("composing attempt: %v", err)
	}
	l.launchContainer(context.Background(), "an-attempt", launch)

	if len(runtime.started) != 1 {
		t.Fatalf("started jobs = %v, want one", runtime.started)
	}
	if got := runtime.started[0].RunnerTags; !reflect.DeepEqual(got, job.RunnerTags) {
		t.Errorf("runner tags = %#v, want %#v", got, job.RunnerTags)
	}
}

// Project defaults fill the amounts a job leaves unset and the project maximum
// lowers larger ones, so the runtime receives the effective resources.
func TestLaunch_ResolvesComputeWithProjectSettings(t *testing.T) {
	signer, err := access.NewSigner(access.HS256, []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatalf("creating signer: %v", err)
	}
	runtime := &fakeRuntime{startFault: fmt.Errorf("dialing the daemon: %w", runner.ErrRuntimeDown)}
	settings := configuration.Defaults()
	settings.Compute = compute.Policy{
		Defaults: compute.Resources{Requests: compute.Amounts{CPU: "250m", Memory: "256Mi"}},
		Maximum:  compute.Amounts{Memory: "1Gi"},
	}
	l := &launcher{
		lifetime:      context.Background(),
		signer:        signer,
		runner:        runtime,
		log:           slog.New(slog.DiscardHandler),
		configuration: func() configuration.Settings { return settings },
		watching:      map[string]attemptWatch{"an-attempt": {}},
	}
	job := definitions.Job{Image: "alpine", Compute: compute.Resources{Limits: compute.Amounts{CPU: "2", Memory: "4Gi"}}}

	launch, _, err := l.compose(t.Context(), "an-attempt", workflow.JobRunSpec[definitions.Job]{RunID: "run-1", StepName: "build", JobName: "compile", Job: job})
	if err != nil {
		t.Fatalf("composing attempt: %v", err)
	}
	l.launchContainer(context.Background(), "an-attempt", launch)

	if len(runtime.started) != 1 {
		t.Fatalf("started jobs = %v, want one", runtime.started)
	}
	started := runtime.started[0]
	if want := (compute.Values{CPU: 250, Memory: 256 << 20}); started.Requests != want {
		t.Errorf("requests = %+v, want the project defaults %+v", started.Requests, want)
	}
	if want := (compute.Values{CPU: 2000, Memory: 1 << 30}); started.Limits != want {
		t.Errorf("limits = %+v, want the declared CPU and ordos memory maximum %+v", started.Limits, want)
	}
}

// The declared workdir overrides environment values. An empty declaration
// clears ORDOS_WORKDIR so the entrypoint keeps the image's working directory.
func TestCompose_PassesTheDeclaredWorkdir(t *testing.T) {
	signer, err := access.NewSigner(access.HS256, []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	l := &launcher{signer: signer, log: slog.New(slog.DiscardHandler)}
	spec := workflow.JobRunSpec[definitions.Job]{RunID: "run-1", StepName: "build", JobName: "compile", Job: definitions.Job{Image: "alpine", Workdir: "/work", Env: map[string]string{workdirVariable: "/unexpected"}}}
	launch, _, err := l.compose(t.Context(), "an-attempt", spec)
	if err != nil {
		t.Fatal(err)
	}
	if got := launch.Environment[workdirVariable]; got != "/work" {
		t.Errorf("%s = %q, want /work", workdirVariable, got)
	}
	spec.Job.Workdir = ""
	if launch, _, err = l.compose(t.Context(), "an-attempt", spec); err != nil {
		t.Fatal(err)
	}
	if value, set := launch.Environment[workdirVariable]; !set || value != "" {
		t.Errorf("%s = %q (set=%v), want an explicit empty value to override image and job environment", workdirVariable, value, set)
	}
}

// Job variables identify the attempt and replace any declaration of the same
// name captured with the run.
func TestCompose_SetsJobVariables(t *testing.T) {
	signer, err := access.NewSigner(access.HS256, []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	l := &launcher{signer: signer, log: slog.New(slog.DiscardHandler)}
	spec := workflow.JobRunSpec[definitions.Job]{
		RunID: "run-1", WorkflowID: "review", StepName: "build", JobName: "compile", Attempt: 3,
		Element: workflow.Element{Type: "intent", ID: "42"},
		Job:     definitions.Job{Image: "alpine", Env: map[string]string{"ORDOS_STEP": "declared"}},
	}
	launch, _, err := l.compose(t.Context(), "an-attempt", spec)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"ORDOS_ELEMENT_TYPE": "intent", "ORDOS_ELEMENT_ID": "42", "ORDOS_RUN_ID": "run-1", "ORDOS_WORKFLOW": "review",
		"ORDOS_STEP": "build", "ORDOS_JOB": "compile", "ORDOS_ATTEMPT": "3",
	} {
		if got, set := launch.Environment[name]; !set || got != want {
			t.Errorf("%s = %q (set=%v), want %q", name, got, set, want)
		}
	}
}

func TestCompose_SecureServerOverridesInsecureEnvironment(t *testing.T) {
	signer, err := access.NewSigner(access.HS256, []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	l := &launcher{signer: signer}
	launch, _, err := l.compose(t.Context(), "attempt", workflow.JobRunSpec[definitions.Job]{RunID: "run", Job: definitions.Job{Env: map[string]string{insecureVariable: "1"}}})
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := launch.Environment[insecureVariable]; !ok || v != "" {
		t.Fatal("the image or job can disable worker TLS checks")
	}
}
