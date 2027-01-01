//go:build integration

package main

import (
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/execution"
	"code.kilantis.com/ordos/internal/execution/protocol"
	executionstore "code.kilantis.com/ordos/internal/execution/store"
	logfiles "code.kilantis.com/ordos/internal/repository/logs"
	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

func TestLogs_IdentityAndArchivePagination(t *testing.T) {
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	for _, schema := range []schema{workflowSchema, executionSchema} {
		name, files, err := schema()
		if err != nil {
			t.Fatal(err)
		}
		if err := database.Migrate(t.Context(), name, files); err != nil {
			t.Fatal(err)
		}
	}
	disk, err := blobstore.OnDisk(blobstore.Disk{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = disk.Close() })
	runs, err := workflowstore.New[definitions.Job](database, workflowTablePrefix, workflow.QueuePolicy{})
	if err != nil {
		t.Fatal(err)
	}
	logs, err := executionstore.New(database, executionTablePrefix)
	if err != nil {
		t.Fatal(err)
	}
	element := workflow.Element{Type: "branch", ID: "main"}
	if err := runs.CreateWorkflow(t.Context(), "build", workflow.Spec[definitions.Job]{}); err != nil {
		t.Fatal(err)
	}
	if err := runs.CreateRun(t.Context(), workflow.Run{
		ID: "run", Spec: workflow.RunSpec{WorkflowID: "build", WorkflowRevision: 1, Element: element},
		Status: workflow.RunStatus{State: workflow.RunRunning, Step: "test", StepEntry: 1, CreationTime: time.Now()},
	}, workflow.Spec[definitions.Job]{}); err != nil {
		t.Fatal(err)
	}
	for visit, id := range []string{"first", "second"} {
		if visit == 1 {
			recoverySQL(t, database, "UPDATE ordos_workflow_runs SET step_entry=2 WHERE id='run'")
		}
		attempt := workflow.JobRun[definitions.Job]{
			ID: id,
			Spec: workflow.JobRunSpec[definitions.Job]{RunID: "run", WorkflowID: "build", StepName: "test",
				JobName: "compile", StepEntry: visit + 1, Attempt: 1, Element: element},
			Status: workflow.JobRunStatus{State: workflow.JobRunSucceeded, StateSince: time.Now()},
		}
		if err := runs.CreateJobRuns(t.Context(), []workflow.JobRun[definitions.Job]{attempt}); err != nil {
			t.Fatal(err)
		}
		if _, err := logs.Log(id).Add(t.Context(), protocol.Batch{Attempt: 1, Number: 1, Records: []protocol.Record{
			{Type: protocol.OutputRecord, Stream: protocol.Out, Text: id},
			{Type: protocol.OutputRecord, Stream: protocol.Out, Text: "tail"},
		}}); err != nil {
			t.Fatal(err)
		}
	}
	p := logsPort{server: &server{executions: logs, engine: workflow.New[definitions.Job](nil, runs, workflow.Config{}),
		launcher: &launcher{files: disk.Files()}}}
	for _, id := range []string{"first", "second"} {
		page, err := p.ReadLog(t.Context(), id, api.LogQuery{Limit: 1})
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Records) != 1 || page.Records[0].Text != id || page.Next != 1 || page.Archived {
			t.Fatalf("live page for %s = %+v", id, page)
		}
	}
	if err := execution.Archive(t.Context(), logs.Log("first"), logfiles.NewStore(disk.Files(), "first")); err != nil {
		t.Fatal(err)
	}
	page, err := p.ReadLog(t.Context(), "first", api.LogQuery{After: 1, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Records) != 1 || page.Records[0].Text != "tail" || page.Next != 2 || !page.Archived {
		t.Fatalf("page after archiving = %+v", page)
	}
	page, err = p.ReadLog(t.Context(), "first", api.LogQuery{After: 99, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Records) != 0 || page.Next != 99 || !page.Archived {
		t.Fatalf("offset beyond archived EOF moved backwards: %+v", page)
	}
}
