//go:build integration

package main

import (
	"io"
	"log/slog"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/configuration"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

func TestKnowledgeContextPreservesRunLanguages(t *testing.T) {
	dir, config := startupFixture(t)
	s, err := open(t.Context(), dir, config, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	grants := objects.Access{Write: objects.WriteAccess{Memory: []objects.Scope{objects.Element}}}
	job := definitions.Job{Image: "alpine", Commands: []definitions.Command{{Run: new("true")}}, Access: grants}
	definition := workflow.Spec[definitions.Job]{Steps: []workflow.Step[definitions.Job]{{Name: "work", Jobs: []workflow.Job[definitions.Job]{{Name: "code", Spec: job}}}}}
	if err = s.workflows.CreateWorkflow(t.Context(), "context", definition); err != nil {
		t.Fatal(err)
	}
	fr := "fr"
	if _, err = s.runtimeSettings.Patch(t.Context(), configuration.Patch{Languages: &configuration.LanguagesPatch{Exchange: &fr}}); err != nil {
		t.Fatal(err)
	}
	run, err := s.engine.CreateRun(t.Context(), workflow.RunRequest{WorkflowID: "context", Element: workflow.Element{Type: "intent", ID: "42"}})
	if err != nil {
		t.Fatal(err)
	}
	de := "de"
	if _, err = s.runtimeSettings.Patch(t.Context(), configuration.Patch{Languages: &configuration.LanguagesPatch{Exchange: &de}}); err != nil {
		t.Fatal(err)
	}
	attempt := workflow.JobRun[definitions.Job]{ID: "context-attempt", Spec: workflow.JobRunSpec[definitions.Job]{RunID: run.ID, WorkflowID: "context", StepName: "work", StepEntry: 1, JobName: "code", Attempt: 1, Element: run.Spec.Element, Job: job}, Status: workflow.JobRunStatus{State: workflow.JobRunRunning, StateSince: time.Now().UTC()}}
	if err = s.workflows.CreateJobRuns(t.Context(), []workflow.JobRun[definitions.Job]{attempt}); err != nil {
		t.Fatal(err)
	}
	context, err := (&jobsPort{server: s}).Context(t.Context(), attempt.ID)
	if err != nil || context.Languages.Exchange != "fr" || context.RunID != run.ID || context.Element.ID != "42" || len(context.Access.Write.Memory) != 1 {
		t.Fatalf("context: %+v %v", context, err)
	}
	next, err := s.engine.CreateRun(t.Context(), workflow.RunRequest{WorkflowID: "context", Element: workflow.Element{Type: "intent", ID: "43"}})
	if err != nil {
		t.Fatal(err)
	}
	languages, err := s.executions.RunLanguages(t.Context(), next.ID)
	if err != nil || languages.Exchange != "de" {
		t.Fatalf("new run: %+v %v", languages, err)
	}
}
