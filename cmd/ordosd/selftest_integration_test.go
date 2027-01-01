//go:build integration

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/configuration"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/execution/protocol"
	executionstore "code.kilantis.com/ordos/internal/execution/store"
	"code.kilantis.com/ordos/internal/objects"
	objectstore "code.kilantis.com/ordos/internal/objects/store"
	"code.kilantis.com/ordos/internal/selftest"
	selfteststore "code.kilantis.com/ordos/internal/selftest/store"
	"code.kilantis.com/ordos/internal/settings"
	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

// checkRuntime stands in for Docker and a container's worker. Starting an
// attempt records the contact, log records and outcome a real worker would
// deliver, so the checker reads the same execution state it reads in production.
type checkRuntime struct {
	server *server
	// failStep names a step whose attempts report a failed outcome instead.
	failStep string
	// silentStep names a step whose container starts without the worker ever
	// contacting the server.
	silentStep      string
	creationFailure workflow.FailureKind
	started         []string
}

func (r *checkRuntime) Start(ctx context.Context, jobRunID string, spec workflow.JobRunSpec[definitions.Job]) error {
	r.started = append(r.started, spec.StepName)
	if r.creationFailure != "" {
		return r.server.engine.EndJobRun(ctx, jobRunID, workflow.JobRunFailed,
			workflow.Result{Failure: workflow.Failure{Kind: r.creationFailure}, Detail: "container settings rejected"})
	}
	log := r.server.executions.Log(jobRunID)
	if spec.StepName == r.silentStep {
		return r.server.engine.EndJobRun(ctx, jobRunID, workflow.JobRunFailed,
			workflow.Result{Failure: workflow.Failure{Kind: workflow.FailureStart}, Detail: "the worker never contacted the server"})
	}
	if err := log.RecordContact(ctx, time.Now().UTC()); err != nil {
		return err
	}
	batch := protocol.Batch{Attempt: 1, Number: 1, Records: []protocol.Record{
		{Type: protocol.JobRecord, Attempt: 1, Commands: []string{"probe"}},
		{Type: protocol.OutputRecord, Stream: protocol.Out, Text: "checking " + spec.StepName},
	}}
	if _, err := log.Add(ctx, batch); err != nil {
		return err
	}
	state, result := workflow.JobRunSucceeded, workflow.Result{}
	outcome := protocol.Outcome{Status: new(int)}
	if spec.StepName == r.failStep {
		outcome = protocol.Outcome{Failed: "downloading artifact selftest: storage unavailable"}
		state = workflow.JobRunFailed
		result = workflow.Result{Failure: workflow.Failure{Kind: workflow.FailureWorker}, Detail: outcome.Failed}
	}
	if err := log.RecordOutcome(ctx, outcome); err != nil {
		return err
	}
	// The launcher binds and closes the log when the container ends; archival
	// waits for every attempt of the run to be closed.
	if err := r.server.executions.BindRun(ctx, jobRunID, spec.RunID, 64<<20); err != nil {
		return err
	}
	if err := log.Close(ctx); err != nil {
		return err
	}
	return r.server.engine.EndJobRun(ctx, jobRunID, state, result)
}

func (r *checkRuntime) Stop(context.Context, string, time.Duration) (string, error) { return "", nil }

// healthyRuntime answers the component probe without creating containers.
type healthyRuntime struct{ observedRuntime }

func (healthyRuntime) CheckHealth(context.Context) error { return nil }

// checkerServer assembles the pieces a check needs: definitions, execution
// state, the object catalogue and a runtime that plays the worker's part.
func checkerServer(t *testing.T) (*server, *checkRuntime) {
	t.Helper()
	// The watcher and log archiver run concurrently; use production WAL locking.
	database, err := db.Open(t.Context(), db.Settings{Path: filepath.Join(t.TempDir(), "ordos.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	for _, folder := range []schema{workflowSchema, executionSchema, configurationSchema, selftestSchema} {
		name, files, err := folder()
		if err != nil {
			t.Fatal(err)
		}
		if err := database.Migrate(t.Context(), name, files); err != nil {
			t.Fatal(err)
		}
	}
	runs, err := workflowstore.New[definitions.Job](database, workflowTablePrefix, workflow.QueuePolicy{})
	if err != nil {
		t.Fatal(err)
	}
	executions, err := executionstore.New(database, executionTablePrefix)
	if err != nil {
		t.Fatal(err)
	}
	disk, err := blobstore.OnDisk(blobstore.Disk{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = disk.Close() })
	s := &server{
		database:   database,
		executions: executions,
		workflows:  runs,
		store:      disk,
		runner:     healthyRuntime{},
		settings:   settings.Settings{Driver: settings.Driver{Name: settings.Docker}},
		rounds:     make(chan struct{}, 1),
		log:        slog.New(slog.NewTextHandler(t.Output(), nil)),
	}
	defaults := configuration.Defaults()
	s.runtimeSettings = &runtimeSettings{server: s}
	s.runtimeSettings.current.Store(&defaults)
	attachVault(t, s)
	runtime := &checkRuntime{server: s}
	s.engine = workflow.New[definitions.Job](runtime, runs, defaults.WorkflowConfig())
	migrateContext(t, database)
	s.openContext(disk.Files())
	s.launcher = &launcher{lifetime: t.Context(), engine: s.engine, executions: executions, files: disk.Files(), conversations: s.conversations, log: s.log}
	reports, err := selfteststore.New(database, "ordos_")
	if err != nil {
		t.Fatal(err)
	}
	s.checker = &checker{server: s, reports: reports}
	return s, runtime
}

// settleCheck drives scheduling and archiving until the check settles, standing
// in for the server's own rounds.
func settleCheck(t *testing.T, s *server) selftest.Report {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if err := s.engine.RunScheduler(t.Context()); err != nil {
			t.Fatalf("scheduling round: %v", err)
		}
		s.archiveRunLogs(t.Context())
		report, err := s.checker.Latest(t.Context())
		if err != nil {
			t.Fatalf("read the check report: %v", err)
		}
		if report.State.Terminal() {
			return report
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the check did not settle")
	return selftest.Report{}
}

// A passing check removes its run, attempts, logs and scratch files.
func TestSelftest_PassesAndRemovesItsRun(t *testing.T) {
	s, runtime := checkerServer(t)
	if err := s.checker.Prepare(t.Context()); err != nil {
		t.Fatalf("prepare the checker: %v", err)
	}
	started, err := s.checker.Start(t.Context())
	if err != nil {
		t.Fatalf("start the check: %v", err)
	}
	if started.State != selftest.Running || started.RunID == "" {
		t.Fatalf("started check: state=%s run=%q, want a running check with a run", started.State, started.RunID)
	}

	report := settleCheck(t, s)

	if stage, _ := started.Stage(selftest.StageProbeJob); stage.State != selftest.Pending {
		t.Errorf("the watcher changed the initial report: %+v", stage)
	}
	if report.State != selftest.Passed {
		t.Fatalf("check state = %s, want passed; stages: %+v", report.State, report.Stages)
	}
	for _, stage := range report.Stages {
		if stage.State != selftest.Succeeded {
			t.Errorf("stage %s = %s (%s), want succeeded", stage.Name, stage.State, stage.Detail)
		}
	}
	if !report.Removed || report.RemovalDetail != "" {
		t.Errorf("removal: removed=%t detail=%q, want a complete removal", report.Removed, report.RemovalDetail)
	}
	if want := []string{selftest.ProbeStep, selftest.VerifyStep}; !slices.Equal(runtime.started, want) {
		t.Errorf("started steps = %v, want %v", runtime.started, want)
	}
	if _, err := s.engine.GetRun(t.Context(), report.RunID); err == nil {
		t.Error("the check run still exists after its report settled")
	}
	remaining, err := s.store.Files().List(t.Context(), "run/"+report.RunID)
	if err != nil {
		t.Fatalf("list stored objects: %v", err)
	}
	if len(remaining) != 0 {
		t.Errorf("stored objects after removal = %v, want none", remaining)
	}
	// Repeating cleanup after deletion succeeds and clears any previous error.
	report.Removed = false
	report.RemovalDetail = "previous cleanup error"
	s.checker.remove(t.Context(), &report)
	if !report.Removed || report.RemovalDetail != "" {
		t.Fatalf("repeated cleanup: %+v", report)
	}

}

// A failing job names the stage that broke, leaves the later stages unreached,
// and still removes the run: a failed check must not accumulate state either.
func TestSelftest_NamesTheBrokenStage(t *testing.T) {
	s, runtime := checkerServer(t)
	runtime.failStep = selftest.VerifyStep
	if err := s.checker.Prepare(t.Context()); err != nil {
		t.Fatalf("prepare the checker: %v", err)
	}
	if _, err := s.checker.Start(t.Context()); err != nil {
		t.Fatalf("start the check: %v", err)
	}

	report := settleCheck(t, s)

	if report.State != selftest.Failed {
		t.Fatalf("check state = %s, want failed", report.State)
	}
	verify, _ := report.Stage(selftest.StageVerifyJob)
	if verify.State != selftest.StageFailed || verify.Detail == "" {
		t.Errorf("verify stage = %s (%q), want a broken stage with a diagnostic", verify.State, verify.Detail)
	}
	probe, _ := report.Stage(selftest.StageProbeJob)
	if probe.State != selftest.Succeeded {
		t.Errorf("probe stage = %s, want succeeded before the failure", probe.State)
	}
	if !report.Removed {
		t.Errorf("a failed check kept its run: %s", report.RemovalDetail)
	}
}

// A container that starts without the worker ever calling back is the failure
// an installation check exists to name.
func TestSelftest_ReportsAWorkerThatNeverCallsBack(t *testing.T) {
	s, runtime := checkerServer(t)
	runtime.silentStep = selftest.ProbeStep
	if err := s.checker.Prepare(t.Context()); err != nil {
		t.Fatalf("prepare the checker: %v", err)
	}
	if _, err := s.checker.Start(t.Context()); err != nil {
		t.Fatalf("start the check: %v", err)
	}

	report := settleCheck(t, s)

	worker, _ := report.Stage(selftest.StageWorker)
	if worker.State != selftest.StageFailed {
		t.Fatalf("worker stage = %s (%q), want broken", worker.State, worker.Detail)
	}
	container, _ := report.Stage(selftest.StageContainer)
	if container.State != selftest.Succeeded {
		t.Errorf("container stage = %s, want succeeded before the worker failed", container.State)
	}
	verify, _ := report.Stage(selftest.StageVerifyJob)
	if verify.State != selftest.Skipped {
		t.Errorf("verify stage = %s, want unreached", verify.State)
	}
}

// A second check is refused while one is running: both would claim the same
// reserved lane, and only the latest report is kept.
func TestSelftest_RefusesConcurrentChecks(t *testing.T) {
	s, _ := checkerServer(t)
	if err := s.checker.Prepare(t.Context()); err != nil {
		t.Fatalf("prepare the checker: %v", err)
	}
	if _, err := s.checker.Start(t.Context()); err != nil {
		t.Fatalf("start the check: %v", err)
	}
	if _, err := s.checker.Start(t.Context()); err == nil {
		t.Error("starting a second check: got no error, want a refusal")
	}
	settleCheck(t, s)
	if _, err := s.checker.Start(t.Context()); err != nil {
		t.Errorf("starting a check after the previous settled: %v", err)
	}
}

// A check runs on an ordos project whose admission is closed: standby stops ordinary
// work, not the operator's ability to diagnose the installation.
func TestSelftest_RunsWhileTheProjectIsOnStandby(t *testing.T) {
	s, _ := checkerServer(t)
	if err := s.checker.Prepare(t.Context()); err != nil {
		t.Fatalf("prepare the checker: %v", err)
	}
	if err := s.engine.Pause(t.Context()); err != nil {
		t.Fatalf("pause ordos: %v", err)
	}
	if _, err := s.checker.Start(t.Context()); err != nil {
		t.Fatalf("start the check: %v", err)
	}

	report := settleCheck(t, s)

	if report.State != selftest.Passed {
		t.Fatalf("check state on standby = %s, want passed; stages: %+v", report.State, report.Stages)
	}
}

// A paused check workflow is an explicit operator decision. The check refuses
// and says how to undo it, rather than waiting for work that cannot start.
func TestSelftest_RefusesWhenItsWorkflowIsPaused(t *testing.T) {
	s, _ := checkerServer(t)
	if err := s.checker.Prepare(t.Context()); err != nil {
		t.Fatalf("prepare the checker: %v", err)
	}
	if err := s.engine.PauseWorkflow(t.Context(), selftest.WorkflowID); err != nil {
		t.Fatalf("pause the check workflow: %v", err)
	}

	report, err := s.checker.Start(t.Context())
	if err != nil {
		t.Fatalf("start the check: %v", err)
	}
	if report.State != selftest.Failed {
		t.Fatalf("check state = %s, want failed", report.State)
	}
	container, _ := report.Stage(selftest.StageContainer)
	if container.State != selftest.StageFailed {
		t.Fatalf("container stage = %s, want broken", container.State)
	}
	if report.RunID != "" {
		t.Errorf("a refused check created the run %s", report.RunID)
	}
}

// A server stopped during a removal must not leave the run behind: startup
// sweeps finished check runs no report is watching.
func TestSelftest_SweepsALeftoverRunAtStartup(t *testing.T) {
	s, _ := checkerServer(t)
	if err := s.checker.Prepare(t.Context()); err != nil {
		t.Fatalf("prepare the checker: %v", err)
	}
	if _, err := s.checker.Start(t.Context()); err != nil {
		t.Fatalf("start the check: %v", err)
	}
	report := settleCheck(t, s)
	// Recreate the state a stopped server leaves: a finished check run that no
	// report is watching any more.
	leftover := workflow.Run{
		ID:     "leftover",
		Spec:   workflow.RunSpec{WorkflowID: selftest.WorkflowID, WorkflowRevision: 1, Element: workflow.Element{Type: selftest.ElementType, ID: "old"}},
		Status: workflow.RunStatus{State: workflow.RunSucceeded, Step: selftest.ProbeStep, CreationTime: time.Now().UTC()},
	}
	if err := s.workflows.CreateRun(t.Context(), leftover, selftest.Definition("")); err != nil {
		t.Fatalf("create the leftover run: %v", err)
	}

	if err := s.checker.Prepare(t.Context()); err != nil {
		t.Fatalf("prepare the checker again: %v", err)
	}

	if _, err := s.engine.GetRun(t.Context(), leftover.ID); err == nil {
		t.Error("a leftover check run survived startup")
	}
	stored, err := s.checker.Latest(t.Context())
	if err != nil {
		t.Fatalf("read the latest check: %v", err)
	}
	if stored.ID != report.ID || stored.State != report.State {
		t.Errorf("the sweep changed the stored report: %+v", stored)
	}
}

// The stage that broke is the answer; the stages after it are not judged, so a
// consequence is never reported as a second, competing cause.
func TestSelftest_DoesNotReportConsequencesOfTheFirstFailure(t *testing.T) {
	s, runtime := checkerServer(t)
	runtime.silentStep = selftest.ProbeStep
	if err := s.checker.Prepare(t.Context()); err != nil {
		t.Fatalf("prepare the checker: %v", err)
	}
	if _, err := s.checker.Start(t.Context()); err != nil {
		t.Fatalf("start the check: %v", err)
	}

	report := settleCheck(t, s)

	broken, found := report.Broken()
	if !found || broken.Name != selftest.StageWorker {
		t.Fatalf("first broken stage = %+v, want the worker stage", broken)
	}
	for _, name := range []string{selftest.StageLogs, selftest.StageLogArchive} {
		stage, _ := report.Stage(name)
		if stage.State != selftest.Skipped {
			t.Errorf("stage %s = %s (%q), want unreached after an earlier failure", name, stage.State, stage.Detail)
		}
	}
}

// Cancelling the HTTP request after acceptance must not abandon its check.
type cancelCheckRequest struct {
	healthyRuntime
	cancel context.CancelFunc
}

func (r cancelCheckRequest) CheckHealth(ctx context.Context) error {
	r.cancel()
	return ctx.Err()
}

func TestSelftest_ContinuesAfterRequestCancellation(t *testing.T) {
	s, _ := checkerServer(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.runner = cancelCheckRequest{cancel: cancel}
	if _, err := s.checker.Start(ctx); err != nil {
		t.Fatalf("start accepted check: %v", err)
	}
	if ctx.Err() == nil {
		t.Fatal("request was not cancelled")
	}
	if report := settleCheck(t, s); report.State != selftest.Passed {
		t.Fatalf("check after request cancellation: %+v", report)
	}
}

func TestSelftest_PublishesProgressBeforeCompletion(t *testing.T) {
	s, _ := checkerServer(t)
	if _, err := s.checker.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Run both jobs but leave archival pending, so the check cannot finish yet.
	for range 3 {
		if err := s.engine.RunScheduler(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		report, err := s.checker.Latest(ctx)
		if err != nil {
			t.Fatal(err)
		}
		verified, _ := report.Stage(selftest.StageVerifyJob)
		if verified.State == selftest.Succeeded {
			if report.State != selftest.Running {
				t.Fatalf("state before archival = %s, want running", report.State)
			}
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("completed jobs are absent from the running report: %+v", report)
		case <-ticker.C:
		}
	}
	if report := settleCheck(t, s); report.State != selftest.Passed {
		t.Fatalf("completed check: %+v", report)
	}
}

func TestSelftest_RefusedCleanupPreservesData(t *testing.T) {
	cases := []struct {
		name       string
		reserved   bool
		rounds     int
		cancelRead bool
	}{
		{name: "ordinary finished run", rounds: 3},
		{name: "reserved active run", reserved: true, rounds: 1},
		{name: "read failure", reserved: true, rounds: 3, cancelRead: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := checkerServer(t)
			definition := selftest.Definition("")
			publish := s.workflows.CreateWorkflow
			if tc.reserved {
				publish = s.workflows.PutReservedWorkflow
			}
			if err := publish(t.Context(), "cleanup-test", definition); err != nil {
				t.Fatal(err)
			}
			run, err := s.engine.CreateRun(t.Context(), workflow.RunRequest{
				WorkflowID: "cleanup-test", Element: workflow.Element{Type: "test", ID: "one"},
			})
			if err != nil {
				t.Fatal(err)
			}
			for range tc.rounds {
				if err := s.engine.RunScheduler(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			run, err = s.engine.GetRun(t.Context(), run.ID)
			if err != nil {
				t.Fatal(err)
			}
			if run.Status.State.IsTerminal() != (tc.rounds == 3) {
				t.Fatalf("unexpected run state: %s", run.Status.State)
			}
			attempts, err := s.checker.attempts(t.Context(), run.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(attempts) == 0 {
				t.Fatal("no attempts to protect")
			}
			attempt := attempts[0].ID
			progress, err := s.executions.Log(attempt).Progress(t.Context())
			if err != nil || progress.FirstContactAt.IsZero() {
				t.Fatalf("missing execution state before cleanup: %v", err)
			}
			if err := s.vault.PutSecret(t.Context(), "key", "private-value", true); err != nil {
				t.Fatal(err)
			}
			if err := s.vault.PutParameter(t.Context(), "region", "eu-west", "operator", true); err != nil {
				t.Fatal(err)
			}
			if _, err := s.vault.CaptureAttemptValues(t.Context(), attempt, []string{"key"}, []string{"region"}); err != nil {
				t.Fatal(err)
			}
			objects := []string{"run/" + run.ID + "/artifact", "log/" + attempt}
			for _, key := range objects {
				if err := s.store.Files().Write(t.Context(), key, strings.NewReader("retained"), 8); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.cancelRead {
				cancel()
			}
			report := selftest.Report{RunID: run.ID}
			s.checker.remove(ctx, &report)
			if report.Removed || report.RemovalDetail == "" {
				t.Fatalf("cleanup was not refused: %+v", report)
			}
			for _, key := range objects {
				reader, _, err := s.store.Files().Read(t.Context(), key)
				if err != nil {
					t.Fatalf("object %s was removed: %v", key, err)
				}
				content, err := io.ReadAll(reader)
				reader.Close()
				if err != nil || string(content) != "retained" {
					t.Fatalf("object %s changed", key)
				}
			}
			after, err := s.executions.Log(attempt).Progress(t.Context())
			if err != nil || !after.FirstContactAt.Equal(progress.FirstContactAt) {
				t.Fatalf("execution state changed: %v", err)
			}
			secrets, err := s.vault.AttemptSecrets(t.Context(), attempt)
			if err != nil || secrets["key"] != "private-value" {
				t.Fatal("captured secret was removed")
			}
			replayed, err := s.vault.CaptureAttemptValues(t.Context(), attempt, nil, nil)
			if err != nil || replayed.Parameters["region"] != "eu-west" {
				t.Fatalf("captured parameter was removed: %+v %v", replayed, err)
			}
			if _, err := s.engine.GetRun(t.Context(), run.ID); err != nil {
				t.Fatalf("run was removed: %v", err)
			}
		})
	}
}

func TestSelftest_CleanupRetainsFailedLogDeletionForRetry(t *testing.T) {
	s, _ := checkerServer(t)
	if err := s.workflows.PutReservedWorkflow(t.Context(), selftest.WorkflowID, selftest.Definition("")); err != nil {
		t.Fatal(err)
	}
	run, err := s.engine.CreateRun(t.Context(), workflow.RunRequest{
		WorkflowID: selftest.WorkflowID, Element: workflow.Element{Type: selftest.ElementType, ID: "cleanup"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := s.engine.RunScheduler(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	attempts, err := s.checker.attempts(t.Context(), run.ID)
	if err != nil || len(attempts) == 0 {
		t.Fatalf("attempts = %v, %v", attempts, err)
	}
	key := "log/" + attempts[0].ID
	files := s.launcher.files
	if err := files.Write(t.Context(), key, strings.NewReader("retained"), 8); err != nil {
		t.Fatal(err)
	}
	unavailable, err := blobstore.OnDisk(blobstore.Disk{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	s.launcher.files = unavailable.Files()
	if err := unavailable.Close(); err != nil {
		t.Fatal(err)
	}
	report := selftest.Report{RunID: run.ID}
	s.checker.remove(t.Context(), &report)
	if report.Removed || report.RemovalDetail == "" {
		t.Fatalf("failed deletion reported success: %+v", report)
	}
	if _, err := s.engine.GetRun(t.Context(), run.ID); err != nil {
		t.Fatalf("failed log deletion lost its run: %v", err)
	}
	retained, err := s.checker.attempts(t.Context(), run.ID)
	if err != nil || len(retained) != len(attempts) {
		t.Fatalf("failed log deletion lost its attempt IDs: %v, %v", retained, err)
	}
	s.launcher.files = files
	s.checker.remove(t.Context(), &report)
	if !report.Removed || report.RemovalDetail != "" {
		t.Fatalf("retry failed: %+v", report)
	}
	reader, _, err := files.Read(t.Context(), key)
	if reader != nil {
		reader.Close()
	}
	if !errors.Is(err, blobstore.ErrNotFound) {
		t.Fatalf("retry retained log: %v", err)
	}
}

func TestSelftest_CleanupReleasesObjectActivity(t *testing.T) {
	s, _ := checkerServer(t)
	if err := s.workflows.PutReservedWorkflow(t.Context(), selftest.WorkflowID, selftest.Definition("")); err != nil {
		t.Fatal(err)
	}
	run, err := s.engine.CreateRun(t.Context(), workflow.RunRequest{
		WorkflowID: selftest.WorkflowID, Element: workflow.Element{Type: selftest.ElementType, ID: "activity"},
	})
	if err != nil {
		t.Fatal(err)
	}
	scratch := s.objects.Bind(objectstore.Binding{Caller: activity.Caller{RunID: run.ID, JobRunID: "probe", API: activity.Context}, Resource: activity.Scratch})
	address := objects.Address{Namespace: objects.Scratch(run.ID), Key: "selftest/probe.txt"}
	if _, err := scratch.Put(t.Context(), address, objects.Object{Kind: objects.File, Mode: 0o644}, strings.NewReader("probe"), 5, objectstore.PutOptions{}); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := s.engine.RunScheduler(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	filter := activity.Filter{RunID: run.ID, Limit: 10}
	before, err := s.activity.List(t.Context(), filter)
	if err != nil || len(before.Calls) == 0 {
		t.Fatalf("missing probe activity: %+v, %v", before, err)
	}
	report := selftest.Report{RunID: run.ID}
	s.checker.remove(t.Context(), &report)
	if !report.Removed {
		t.Fatalf("cleanup failed: %+v", report)
	}
	after, err := s.activity.List(t.Context(), filter)
	if err != nil || len(after.Calls) != 0 {
		t.Fatalf("deleted self-test retained activity: %+v, %v", after, err)
	}
	if _, err := s.objects.Head(t.Context(), address); !errors.Is(err, objects.ErrNotFound) {
		t.Fatalf("deleted self-test retained its scratch files: %v", err)
	}
}

func TestSelftest_SweepsEveryPageOfLeftoverRuns(t *testing.T) {
	s, _ := checkerServer(t)
	definition := selftest.Definition("")
	if err := s.workflows.PutReservedWorkflow(t.Context(), selftest.WorkflowID, definition); err != nil {
		t.Fatal(err)
	}
	for i := range maxPage + 1 {
		run := workflow.Run{
			ID: fmt.Sprintf("leftover-%03d", i),
			Spec: workflow.RunSpec{WorkflowID: selftest.WorkflowID, WorkflowRevision: 1,
				Element: workflow.Element{Type: selftest.ElementType, ID: fmt.Sprint(i)}},
			Status: workflow.RunStatus{State: workflow.RunSucceeded, Step: selftest.ProbeStep, CreationTime: time.Now().UTC()},
		}
		if err := s.workflows.CreateRun(t.Context(), run, definition); err != nil {
			t.Fatal(err)
		}
	}
	s.checker.sweepReservedRuns(t.Context())
	remaining, err := s.engine.ListRuns(t.Context(), workflow.RunQuery{WorkflowID: selftest.WorkflowID, Limit: maxPage})
	if err != nil || len(remaining.Items) != 0 {
		t.Fatalf("startup sweep left %d runs: %v", len(remaining.Items), err)
	}
}

func TestSelftest_ConfigurationFailureDoesNotClaimContainerStarted(t *testing.T) {
	s, runtime := checkerServer(t)
	runtime.creationFailure = workflow.FailureConfiguration
	if _, err := s.checker.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	report := settleCheck(t, s)
	container, _ := report.Stage(selftest.StageContainer)
	worker, _ := report.Stage(selftest.StageWorker)
	if report.State != selftest.Failed || container.State != selftest.StageFailed || worker.State != selftest.Skipped {
		t.Fatalf("configuration refusal misreported: %+v", report)
	}
	if !strings.Contains(container.Detail, "container settings rejected") {
		t.Fatalf("missing cause: %+v", container)
	}
}
