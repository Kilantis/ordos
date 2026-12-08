//go:build integration

package main

import (
	"errors"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/memories"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

func TestMemoryMutationRechecksAttemptAndRetainsMemory(t *testing.T) {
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
	job := definitions.Job{Image: "alpine", Commands: []definitions.Command{{Run: new("true")}}, Access: objects.Access{Read: objects.ReadAccess{Memory: []objects.Scope{objects.Run}}, Write: objects.WriteAccess{Memory: []objects.Scope{objects.Run}}}}
	definition := workflow.Spec[definitions.Job]{Steps: []workflow.Step[definitions.Job]{{Name: "code", Jobs: []workflow.Job[definitions.Job]{{Name: "code", Spec: job}}}}}
	if err := s.engine.AddWorkflow(t.Context(), "build", definition); err != nil {
		t.Fatal(err)
	}
	run, err := s.engine.CreateRun(t.Context(), workflow.RunRequest{WorkflowID: "build", Element: workflow.Element{Type: "intent", ID: "one"}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	attempt := workflow.JobRun[definitions.Job]{ID: "attempt-knowledge", Spec: workflow.JobRunSpec[definitions.Job]{RunID: run.ID, WorkflowID: "build", StepName: "code", StepEntry: 1, JobName: "code", Attempt: 1, Element: run.Spec.Element, Job: job}, Status: workflow.JobRunStatus{State: workflow.JobRunRunning, StateSince: now, StartedAt: now}}
	if err := s.workflows.CreateJobRuns(t.Context(), []workflow.JobRun[definitions.Job]{attempt}); err != nil {
		t.Fatal(err)
	}
	port := &corpusPort{server: s}
	claims := &access.Job{Execution: attempt.ID}
	session, err := port.OpenMemories(t.Context(), access.Caller{}, claims)
	if err != nil {
		t.Fatal(err)
	}
	id := memories.Identity{Scope: corpus.Scope{Kind: corpus.RunScope, ID: run.ID}, Key: "notes"}
	publication := memories.Publication{Metadata: memories.Metadata{MediaType: "text/plain"}, Text: "retained notes"}
	written, err := session.Service.Create(t.Context(), id, publication)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := session.Service.ReadContent(t.Context(), written.ID, written.Revision, 0, 1024); err != nil {
		t.Fatal(err)
	}
	ended := workflow.JobRunSucceeded
	if err := s.workflows.UpdateJobRun(t.Context(), attempt.ID, workflow.JobRunRunning, workflow.JobRunUpdate{State: &ended, StateSince: &now, EndedAt: &now}); err != nil {
		t.Fatal(err)
	}
	_, err = session.Service.Replace(t.Context(), written.ID, written.Revision, publication)
	var refusal *api.Failure
	if !errors.As(err, &refusal) || refusal.ErrorCode != api.Forbidden {
		t.Fatalf("admitted mutation after completion: %v", err)
	}
	if _, err := port.OpenMemories(t.Context(), access.Caller{}, claims); !errors.As(err, &refusal) {
		t.Fatalf("new request after completion: %v", err)
	}
	content, err := s.memories.Content(t.Context(), written.ID)
	if err != nil || content.Text != publication.Text || content.Revision != written.Revision {
		t.Fatalf("retained memory: %+v %v", content, err)
	}
	refs, err := s.memories.ReadReferences(t.Context(), run.ID, 10, "")
	if err != nil || len(refs.Items) != 1 {
		t.Fatalf("retained reads: %+v %v", refs, err)
	}
}

func TestKnowledgeResolvedPermissions(t *testing.T) {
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
	port := &corpusPort{server: s}
	for _, permission := range []access.Permission{access.ProjectKnowledgeList, access.KnowledgeSearch} {
		session, err := port.OpenKnowledge(t.Context(), access.Caller{ID: "reader", Permissions: []access.Permission{permission}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := session.Service.Select(nil, nil, permission == access.ProjectKnowledgeList); err != nil {
			t.Fatalf("%s rejected by knowledge entry service: %v", permission, err)
		}
	}
}

// A workflow-scope memory belongs to the run's workflow: a job of another run
// of that workflow reads it once it declares the scope, and a job that does
// not declare it is refused.
func TestMemory_WorkflowScopeIsSharedByTheWorkflowsRuns(t *testing.T) {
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
	declared := objects.Access{Read: objects.ReadAccess{Memory: []objects.Scope{objects.Workflow}}, Write: objects.WriteAccess{Memory: []objects.Scope{objects.Workflow}}}
	job := definitions.Job{Image: "alpine", Commands: []definitions.Command{{Run: new("true")}}, Access: declared}
	definition := workflow.Spec[definitions.Job]{Steps: []workflow.Step[definitions.Job]{{Name: "code", Jobs: []workflow.Job[definitions.Job]{{Name: "code", Spec: job}}}}}
	if err := s.engine.AddWorkflow(t.Context(), "build", definition); err != nil {
		t.Fatal(err)
	}
	port := &corpusPort{server: s}
	open := func(element string, permissions objects.Access) api.MemorySession {
		t.Helper()
		run, err := s.engine.CreateRun(t.Context(), workflow.RunRequest{WorkflowID: "build", Element: workflow.Element{Type: "intent", ID: element}})
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		spec := job
		spec.Access = permissions
		attempt := workflow.JobRun[definitions.Job]{ID: "attempt-" + element, Spec: workflow.JobRunSpec[definitions.Job]{RunID: run.ID, WorkflowID: "build", StepName: "code", StepEntry: 1, JobName: "code", Attempt: 1, Element: run.Spec.Element, Job: spec}, Status: workflow.JobRunStatus{State: workflow.JobRunRunning, StateSince: now, StartedAt: now}}
		if err := s.workflows.CreateJobRuns(t.Context(), []workflow.JobRun[definitions.Job]{attempt}); err != nil {
			t.Fatal(err)
		}
		session, err := port.OpenMemories(t.Context(), access.Caller{}, &access.Job{Execution: attempt.ID})
		if err != nil {
			t.Fatal(err)
		}
		return session
	}
	writer := open("one", declared)
	scope, err := writer.Service.ResolveScope(corpus.Scope{Kind: corpus.WorkflowScope})
	if err != nil || scope != (corpus.Scope{Kind: corpus.WorkflowScope, ID: "build"}) {
		t.Fatalf("job workflow scope = %+v, %v", scope, err)
	}
	identity := memories.Identity{Scope: scope, Key: "lessons"}
	if _, err := writer.Service.Create(t.Context(), identity, memories.Publication{Metadata: memories.Metadata{MediaType: "text/plain"}, Text: "kept across runs"}); err != nil {
		t.Fatal(err)
	}
	reader := open("two", declared)
	if memory, err := reader.Service.GetByIdentity(t.Context(), identity); err != nil || memory.Key != "lessons" {
		t.Fatalf("another run of the workflow: %+v, %v", memory, err)
	}
	undeclared := open("three", objects.Access{})
	if _, err := undeclared.Service.GetByIdentity(t.Context(), identity); err == nil {
		t.Fatal("a job read the workflow scope without declaring it")
	}
}
