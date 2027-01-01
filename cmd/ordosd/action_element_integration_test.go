//go:build integration

package main

import (
	"errors"
	"log/slog"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/execution/protocol"
	executionstore "code.kilantis.com/ordos/internal/execution/store"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

// An action that names an element part selects a new identity, which must be a
// slug. An action without one keeps the run's stored element, even when that
// element does not satisfy the current rule.
func TestSetAction_ChecksOnlyNewElementIdentities(t *testing.T) {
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
	job := definitions.Job{Access: objects.Access{Write: objects.WriteAccess{Output: true}}, Image: "busybox", Commands: []definitions.Command{{Run: new("true")}}}
	definition := workflow.Spec[definitions.Job]{Steps: []workflow.Step[definitions.Job]{
		{Name: "build", Jobs: []workflow.Job[definitions.Job]{{Name: "compile", SetsOutput: true, Spec: job}}},
	}}
	if err := runs.CreateWorkflow(t.Context(), "build", definition); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	stored := workflow.Element{Type: "branch-", ID: "main--old"}
	if err := runs.CreateRun(t.Context(), workflow.Run{
		ID: "run", Spec: workflow.RunSpec{WorkflowID: "build", WorkflowRevision: 1, Element: stored},
		Status: workflow.RunStatus{State: workflow.RunRunning, Step: "build", StepEntry: 1,
			CreationTime: now, StartTime: now, StepSince: now},
	}, definition); err != nil {
		t.Fatal(err)
	}
	if err := runs.CreateJobRuns(t.Context(), []workflow.JobRun[definitions.Job]{{
		ID: "attempt", Spec: workflow.JobRunSpec[definitions.Job]{RunID: "run", WorkflowID: "build",
			StepName: "build", StepEntry: 1, JobName: "compile", Attempt: 1, Element: stored, Job: job},
		Status: workflow.JobRunStatus{State: workflow.JobRunRunning, StateSince: now, StartedAt: now},
	}}); err != nil {
		t.Fatal(err)
	}
	port := jobsPort{server: &server{database: database, workflows: runs, activity: activity.New(database), engine: workflow.New[definitions.Job](nil, runs, workflow.Config{}),
		executions: executions, log: slog.New(slog.DiscardHandler)}}

	for _, tt := range []struct {
		name    string
		action  protocol.Action
		refused bool
	}{
		{"stored element kept", protocol.Action{Name: "done"}, false},
		{"ID only, stored type", protocol.Action{Name: "publish", ElementID: "release"}, true},
		{"repeated hyphen", protocol.Action{Name: "publish", ElementType: "branch", ElementID: "release--two"}, true},
		{"trailing hyphen", protocol.Action{Name: "publish", ElementType: "branch-", ElementID: "release"}, true},
		{"slugs", protocol.Action{Name: "publish", ElementType: "branch", ElementID: "release-two"}, false},
	} {
		err := port.SetAction(t.Context(), "attempt", tt.action)
		var refusal *api.Failure
		switch {
		case tt.refused && (!errors.As(err, &refusal) || refusal.ErrorCode != api.InvalidArgument):
			t.Errorf("%s: SetAction = %v, want an invalid argument", tt.name, err)
		case !tt.refused && err != nil:
			t.Errorf("%s: SetAction = %v, want accepted", tt.name, err)
		}
	}
}
