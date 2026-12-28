//go:build integration

package main

import (
	"errors"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/corpus"
	corpusstore "code.kilantis.com/ordos/internal/corpus/store"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

func TestJobReachesMemoryUntilItEnds(t *testing.T) {
	s := openFixture(t, `listen: 127.0.0.1:0
api-url: https://ordos.example.com
project-id: ordos
database:
  sqlite:
    path: data/ordos.db
store:
  disk:
    path: data/store
driver:
  docker:
`)
	job := definitions.Job{Image: "alpine", Commands: []definitions.Command{{Run: new("true")}}, Access: objects.Access{Write: objects.WriteAccess{Memory: true}}}
	definition := workflow.Spec[definitions.Job]{Steps: []workflow.Step[definitions.Job]{{Name: "code", Jobs: []workflow.Job[definitions.Job]{{Name: "code", Spec: job}}}}}
	if err := s.engine.AddWorkflow(t.Context(), "build", definition); err != nil {
		t.Fatal(err)
	}
	run, err := s.engine.CreateRun(t.Context(), workflow.RunRequest{WorkflowID: "build", Element: workflow.Element{Type: "intent", ID: "one"}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	attempt := workflow.JobRun[definitions.Job]{ID: "attempt-memory", Spec: workflow.JobRunSpec[definitions.Job]{RunID: run.ID, WorkflowID: "build", StepName: "code", StepEntry: 1, JobName: "code", Attempt: 1, Element: run.Spec.Element, Job: job}, Status: workflow.JobRunStatus{State: workflow.JobRunRunning, StateSince: now, StartedAt: now}}
	if err := s.workflows.CreateJobRuns(t.Context(), []workflow.JobRun[definitions.Job]{attempt}); err != nil {
		t.Fatal(err)
	}

	port := &corpusPort{server: s}
	entries, captured, err := port.JobEntries(t.Context(), access.Job{Execution: attempt.ID})
	if err != nil {
		t.Fatal(err)
	}
	if captured.RunID != run.ID || captured.Element != "intent/one" || captured.Workflow != "build" || !captured.Access.Write.Memory {
		t.Fatalf("job context: %+v", captured)
	}
	view := corpusstore.View{Collection: corpus.Memory, Element: captured.Element, Overlay: true}
	document := corpus.Document{Metadata: corpus.Metadata{Summary: "Notes"}, Text: "kept notes"}
	if _, err := entries.Put(t.Context(), view, "notes", document, corpusstore.PutOptions{}); err != nil {
		t.Fatal(err)
	}

	ended := workflow.JobRunSucceeded
	if err := s.workflows.UpdateJobRun(t.Context(), attempt.ID, workflow.JobRunRunning, workflow.JobRunUpdate{State: &ended, StateSince: &now, EndedAt: &now}); err != nil {
		t.Fatal(err)
	}
	var refusal *api.Failure
	if _, err := entries.Read(t.Context(), view, "notes"); !errors.As(err, &refusal) || refusal.ErrorCode != api.Forbidden {
		t.Fatalf("a pending read after the job ended: %v", err)
	}
	document.Text = "late notes"
	if _, err := entries.Put(t.Context(), view, "notes", document, corpusstore.PutOptions{}); !errors.As(err, &refusal) || refusal.ErrorCode != api.Forbidden {
		t.Fatalf("a request admitted before the job ended wrote after it: %v", err)
	}
	if _, _, err := port.JobEntries(t.Context(), access.Job{Execution: attempt.ID}); !errors.As(err, &refusal) || refusal.ErrorCode != api.Forbidden {
		t.Fatalf("a request after the job ended: %v", err)
	}

	content, err := port.Entries(access.Caller{ID: "alice"}).Read(t.Context(), corpusstore.View{Collection: corpus.Memory, Element: "intent/one"}, "notes")
	if err != nil || content.Text != "kept notes" || content.UpdatedBy != attempt.ID {
		t.Fatalf("the element's memory: %+v, %v", content, err)
	}
	page, err := s.activity.List(t.Context(), activity.Filter{RunID: run.ID, Limit: 10})
	if err != nil || len(page.Calls) != 1 || page.Calls[0].JobRunID != attempt.ID || page.Calls[0].API != activity.Context {
		t.Fatalf("the run's calls: %+v, %v", page, err)
	}
}
