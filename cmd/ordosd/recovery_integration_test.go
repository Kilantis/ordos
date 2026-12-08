//go:build integration

package main

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/configuration"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/definitions"
	executionstore "code.kilantis.com/ordos/internal/execution/store"
	objectstore "code.kilantis.com/ordos/internal/objects/store"
	"code.kilantis.com/ordos/internal/runner"
	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

type observedRuntime struct {
	runner.Runner
	observe    func(context.Context) (int32, error)
	remove     func() error
	start      func(context.Context, runner.Job) (runner.Handle, error)
	containers []runner.Container
}

func (r observedRuntime) Start(ctx context.Context, job runner.Job) (runner.Handle, error) {
	return r.start(ctx, job)
}

func (r observedRuntime) ListContainers(context.Context) ([]runner.Container, error) {
	return r.containers, nil
}

func (r observedRuntime) Watch(ctx context.Context, _ runner.Handle) (int32, error) {
	return r.observe(ctx)
}

func (r observedRuntime) Stop(context.Context, runner.Handle, time.Duration) error { return r.remove() }

func TestReconcile_ResumesCreatedContainerBeforeWatching(t *testing.T) {
	l, database := recoveryLauncher(t)
	recoverySQL(t, database, `UPDATE ordos_job_runs SET state = 'creating' WHERE id = 'attempt'`)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	l.lifetime = ctx
	var err error
	l.signer, err = access.NewSigner(access.HS256, []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan runner.Job, 1)
	l.runner = observedRuntime{
		containers: []runner.Container{{ExecutionID: "attempt", Handle: "container"}},
		start: func(ctx context.Context, job runner.Job) (runner.Handle, error) {
			started <- job
			<-ctx.Done()
			return "", ctx.Err()
		},
	}
	s := &server{database: database, launcher: l, engine: l.engine, runner: l.runner, log: l.log}
	policy := configuration.Defaults()
	policy.CleanupTimeout = workflow.Duration(time.Second)
	s.runtimeSettings = &runtimeSettings{}
	s.runtimeSettings.current.Store(&policy)
	s.reconcile(t.Context())
	select {
	case job := <-started:
		if job.ExecutionID != "attempt" {
			t.Fatalf("resumed execution = %q", job.ExecutionID)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("existing creating container was watched without resuming startup")
	}
}

func TestWatch_KeepsRuntimeOutcomeUntilCompletionIsDurable(t *testing.T) {
	for _, interruption := range []string{"server shutdown", "database failure", "cleanup failure"} {
		t.Run(interruption, func(t *testing.T) {
			l, database := recoveryLauncher(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			l.lifetime = ctx
			removed := 0
			l.runner = observedRuntime{
				observe: func(context.Context) (int32, error) {
					if interruption == "server shutdown" {
						cancel()
						return 0, ctx.Err()
					}
					return 17, nil
				},
				remove: func() error {
					attempt, err := l.engine.GetJobRun(t.Context(), "attempt")
					if err != nil || !attempt.Status.State.IsTerminal() {
						t.Errorf("cleanup before durable completion: %+v, %v", attempt.Status, err)
					}
					removed++
					return errors.New("runtime temporarily unavailable")
				},
			}
			if interruption == "database failure" {
				recoverySQL(t, database, `CREATE TRIGGER refuse_completion BEFORE UPDATE ON ordos_job_runs BEGIN SELECT RAISE(ABORT, 'completion unavailable'); END`)
			}
			l.watch("attempt", "container")
			attempt, err := l.engine.GetJobRun(t.Context(), "attempt")
			if err != nil {
				t.Fatal(err)
			}
			if interruption == "cleanup failure" {
				if removed != 1 || attempt.Status.State != workflow.JobRunFailed {
					t.Fatalf("cleanup failure changed durable result: removes=%d, state=%s", removed, attempt.Status.State)
				}
				closed, err := l.executions.Log("attempt").IsClosed(t.Context())
				if err != nil || !closed {
					t.Fatalf("confirmed exit did not close log: %t, %v", closed, err)
				}
				return
			}
			if removed != 0 || attempt.Status.State != workflow.JobRunRunning {
				t.Fatalf("interruption lost recoverable attempt: removes=%d, state=%s", removed, attempt.Status.State)
			}
			if interruption == "database failure" {
				recoverySQL(t, database, `DROP TRIGGER refuse_completion`)
			}
			l.lifetime = t.Context()
			l.runner = observedRuntime{
				observe: func(context.Context) (int32, error) { return 17, nil },
				remove:  func() error { removed++; return nil },
			}
			l.watch("attempt", "container")
			attempt, err = l.engine.GetJobRun(t.Context(), "attempt")
			if err != nil || removed != 1 || attempt.Status.State != workflow.JobRunFailed || attempt.Status.Result.Failure.Kind != workflow.FailureWorkerLost || attempt.Status.Result.Failure.ExitCode != 17 {
				t.Fatalf("recovered outcome: %+v, removes=%d, error=%v", attempt.Status, removed, err)
			}
		})
	}
}

func TestReconcile_ArchivesSettledAttemptAfterRecoveredCleanup(t *testing.T) {
	l, database := recoveryLauncher(t)
	if !l.settle("attempt", workflow.JobRunSucceeded, workflow.Failure{}, "") {
		t.Fatal("settling attempt failed")
	}
	recoverySQL(t, database, `UPDATE ordos_workflow_runs SET state='succeeded' WHERE id='run'`)
	removed := false
	l.runner = observedRuntime{
		containers: []runner.Container{{ExecutionID: "attempt", Handle: "container"}},
		remove: func() error {
			progress, err := l.executions.Log("attempt").Progress(t.Context())
			if err != nil || progress.LogArchived {
				t.Fatalf("archive preceded runtime cleanup: %+v, %v", progress, err)
			}
			removed = true
			return nil
		},
	}
	s := &server{database: database, launcher: l, engine: l.engine, runner: l.runner, log: l.log}
	policy := configuration.Defaults()
	policy.CleanupTimeout = workflow.Duration(time.Second)
	s.runtimeSettings = &runtimeSettings{}
	s.runtimeSettings.current.Store(&policy)
	s.reconcile(t.Context())
	s.archiveRunLogs(t.Context())
	progress, err := l.executions.Log("attempt").Progress(t.Context())
	if err != nil || !removed || !progress.LogArchived {
		t.Fatalf("recovered cleanup: removed=%t, progress=%+v, error=%v", removed, progress, err)
	}
}

func recoverySQL(t *testing.T, database *db.Database, statement string) {
	t.Helper()
	if err := database.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), statement)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func recoveryLauncher(t *testing.T) (*launcher, *db.Database) {
	t.Helper()
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	for _, schema := range []schema{workflowSchema, executionSchema, objectsSchema} {
		name, files, err := schema()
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
	job := definitions.Job{Image: "busybox", Commands: []definitions.Command{{Run: new("true")}}}
	definition := workflow.Spec[definitions.Job]{Steps: []workflow.Step[definitions.Job]{
		{Name: "build", Jobs: []workflow.Job[definitions.Job]{{Name: "compile", Spec: job}}},
	}}
	if err := runs.CreateWorkflow(t.Context(), "build", definition); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	element := workflow.Element{Type: "branch", ID: "main"}
	if err := runs.CreateRun(t.Context(), workflow.Run{
		ID: "run", Spec: workflow.RunSpec{WorkflowID: "build", WorkflowRevision: 1, Element: element},
		Status: workflow.RunStatus{State: workflow.RunRunning, Step: "build", StepEntry: 1,
			CreationTime: now, StartTime: now, StepSince: now},
	}, definition); err != nil {
		t.Fatal(err)
	}
	if err := runs.CreateJobRuns(t.Context(), []workflow.JobRun[definitions.Job]{{
		ID: "attempt", Spec: workflow.JobRunSpec[definitions.Job]{RunID: "run", WorkflowID: "build",
			StepName: "build", StepEntry: 1, JobName: "compile", Attempt: 1, Element: element, Job: job},
		Status: workflow.JobRunStatus{State: workflow.JobRunRunning, StateSince: now, StartedAt: now},
	}}); err != nil {
		t.Fatal(err)
	}
	policy := configuration.Defaults()
	policy.CleanupTimeout = workflow.Duration(time.Second)
	return &launcher{
		lifetime: t.Context(), engine: workflow.New[definitions.Job](nil, runs, workflow.Config{}), executions: executions,
		files: disk.Files(), objects: objectstore.New(database, disk.Files()), log: slog.New(slog.DiscardHandler), wake: func() {}, configuration: func() configuration.Settings { return policy },
		watching: map[string]attemptWatch{}, maxRunLogBytes: 64 << 20,
	}, database
}
