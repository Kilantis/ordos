//go:build integration

package main

import (
	"errors"
	"log/slog"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/execution"
	"code.kilantis.com/ordos/internal/execution/protocol"
	executionstore "code.kilantis.com/ordos/internal/execution/store"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/runner"
	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

func TestAction_NewLauncherUsesPersistedAction(t *testing.T) {
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	for _, schema := range []schema{workflowSchema, executionSchema, activity.Schema} {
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
	job := definitions.Job{Access: objects.Access{Write: objects.WriteAccess{Output: true}}, Image: "busybox", Commands: []definitions.Command{{Run: new("true")}}}
	definition := workflow.Spec[definitions.Job]{Steps: []workflow.Step[definitions.Job]{
		{Name: "build", Jobs: []workflow.Job[definitions.Job]{{Name: "compile", SetsOutput: true, Spec: job}, {Name: "helper", Spec: job}}},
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
	engine := workflow.New[definitions.Job](nil, runs, workflow.Config{})
	log := slog.New(slog.DiscardHandler)
	port := jobsPort{server: &server{database: database, workflows: runs, activity: activity.New(database), engine: engine, executions: executions, log: log}}
	helper, err := engine.GetJobRun(t.Context(), "attempt")
	if err != nil {
		t.Fatal(err)
	}
	helper.ID, helper.Spec.JobName = "helper-attempt", "helper"
	if err := runs.CreateJobRuns(t.Context(), []workflow.JobRun[definitions.Job]{helper}); err != nil {
		t.Fatal(err)
	}
	err = port.SetAction(t.Context(), helper.ID, protocol.Action{Name: "forbidden"})
	var refusal *api.Failure
	if !errors.As(err, &refusal) || refusal.ErrorCode != api.Forbidden {
		t.Fatalf("non-output job action = %v, want forbidden", err)
	}
	denied, err := executions.Log(helper.ID).Progress(t.Context())
	if err != nil || denied.Action != nil {
		t.Fatalf("non-output job persisted action = %+v, %v", denied.Action, err)
	}
	if err := port.SetAction(t.Context(), "attempt", protocol.Action{Name: "publish", ElementType: "../invalid"}); err == nil {
		t.Fatal("accepted invalid target element")
	}
	action := protocol.Action{Name: "publish", ElementID: "release", Body: `{"version":1}`}
	for range 2 {
		if err := port.SetAction(t.Context(), "attempt", action); err != nil {
			t.Fatalf("record or retry action: %v", err)
		}
	}
	action = protocol.Action{Name: "replace", ElementType: "intent", ElementID: "release-two", Body: `{"version":2}`}
	if err := port.SetAction(t.Context(), "attempt", action); err != nil {
		t.Fatalf("replace action: %v", err)
	}
	// This new launcher must recover the action from persistent state.
	launcher := &launcher{lifetime: t.Context(), engine: engine, executions: executions,
		files: disk.Files(), conversations: openConversations(t, database, disk.Files()), log: log, wake: func() {}}
	launcher.settle("attempt", workflow.JobRunSucceeded, workflow.Failure{}, "")
	attempt, err := engine.GetJobRun(t.Context(), "attempt")
	if err != nil {
		t.Fatal(err)
	}
	if err := port.SetAction(t.Context(), "attempt", protocol.Action{Name: "too-late"}); err == nil {
		t.Fatal("completed attempt accepted another action")
	}
	progress, err := executions.Log("attempt").Progress(t.Context())
	if err != nil || progress.Action == nil || *progress.Action != action {
		t.Fatalf("action after rejected late update = %+v, %v", progress.Action, err)
	}
	result := attempt.Status.Result
	if attempt.Status.State != workflow.JobRunSucceeded || result.Action != "replace" || result.OutputContent != action.Body ||
		result.Element == nil || *result.Element != (workflow.Element{Type: "intent", ID: "release-two"}) {
		t.Fatalf("completed attempt = %+v, want latest persisted action and element", attempt.Status)
	}
}

func TestAction_StopAcceptsFinalActionDuringGrace(t *testing.T) {
	l, _ := recoveryLauncher(t)
	final := protocol.Action{Name: "stopped"}
	l.runner = observedRuntime{
		containers: []runner.Container{{ExecutionID: "attempt", Handle: "container"}},
		remove: func() error {
			return l.executions.Log("attempt").RecordAction(t.Context(), final)
		},
	}
	if _, err := l.Stop(t.Context(), "attempt", time.Second); err != nil {
		t.Fatal(err)
	}
	if err := l.executions.Log("attempt").RecordAction(t.Context(), protocol.Action{Name: "late"}); !errors.Is(err, execution.ErrActionsClosed) {
		t.Fatalf("action after stop = %v, want actions closed", err)
	}
	progress, err := l.executions.Log("attempt").Progress(t.Context())
	if err != nil || progress.Action == nil || *progress.Action != final {
		t.Fatalf("final action = %+v, %v", progress.Action, err)
	}
}
