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
	job := definitions.Job{Image: "alpine", Commands: []definitions.Command{{Run: new("true")}}, Access: objects.Access{Read: objects.ReadAccess{Memory: []objects.Scope{objects.Element}}, Write: objects.WriteAccess{Memory: []objects.Scope{objects.Element}}}}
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
	id := memories.Identity{Scope: corpus.Scope{Kind: corpus.ElementScope, Type: "intent", ID: "one"}, Key: "notes"}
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

// An element memory belongs to the run's element: with the default access, a
// job writes it and a job of a later run of the same element reads it, while a
// job of another element cannot, and a job declaring no memory write cannot
// write.
func TestMemory_ElementScopeIsSharedByTheElementsRuns(t *testing.T) {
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
	job := definitions.Job{Image: "alpine", Commands: []definitions.Command{{Run: new("true")}}}
	definition := workflow.Spec[definitions.Job]{Steps: []workflow.Step[definitions.Job]{{Name: "code", Jobs: []workflow.Job[definitions.Job]{{Name: "code", Spec: job}}}}}
	if err := s.engine.AddWorkflow(t.Context(), "build", definition); err != nil {
		t.Fatal(err)
	}
	port := &corpusPort{server: s}
	open := func(name, element string, permissions objects.Access) api.MemorySession {
		t.Helper()
		run, err := s.engine.CreateRun(t.Context(), workflow.RunRequest{WorkflowID: "build", Element: workflow.Element{Type: "intent", ID: element}})
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		spec := job
		spec.Access = permissions
		attempt := workflow.JobRun[definitions.Job]{ID: "attempt-" + name, Spec: workflow.JobRunSpec[definitions.Job]{RunID: run.ID, WorkflowID: "build", StepName: "code", StepEntry: 1, JobName: "code", Attempt: 1, Element: run.Spec.Element, Job: spec}, Status: workflow.JobRunStatus{State: workflow.JobRunRunning, StateSince: now, StartedAt: now}}
		if err := s.workflows.CreateJobRuns(t.Context(), []workflow.JobRun[definitions.Job]{attempt}); err != nil {
			t.Fatal(err)
		}
		session, err := port.OpenMemories(t.Context(), access.Caller{}, &access.Job{Execution: attempt.ID})
		if err != nil {
			t.Fatal(err)
		}
		return session
	}
	writer := open("first", "one", objects.Access{})
	scope, err := writer.Service.ResolveScope(corpus.Scope{Kind: corpus.ElementScope})
	if err != nil || scope != (corpus.Scope{Kind: corpus.ElementScope, Type: "intent", ID: "one"}) {
		t.Fatalf("job element scope = %+v, %v", scope, err)
	}
	identity := memories.Identity{Scope: scope, Key: "decisions"}
	publication := memories.Publication{Metadata: memories.Metadata{MediaType: "text/plain"}, Text: "kept across runs"}
	if _, err := writer.Service.Create(t.Context(), identity, publication); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Service.Create(t.Context(), memories.Identity{Scope: corpus.Scope{Kind: corpus.ProjectScope}, Key: "habits"}, publication); err == nil {
		t.Fatal("the default access wrote project memory")
	}
	reader := open("second", "one", objects.Access{})
	if memory, err := reader.Service.GetByIdentity(t.Context(), identity); err != nil || memory.Key != "decisions" {
		t.Fatalf("a later run of the element: %+v, %v", memory, err)
	}
	other := open("other", "two", objects.Access{})
	if _, err := other.Service.GetByIdentity(t.Context(), identity); err == nil {
		t.Fatal("a job read another element's memory")
	}
	readOnly := open("read-only", "one", objects.Access{Write: objects.WriteAccess{Memory: []objects.Scope{}}})
	if _, err := readOnly.Service.Create(t.Context(), memories.Identity{Scope: scope, Key: "more"}, publication); err == nil {
		t.Fatal("a job declaring no memory write wrote")
	}
}

// A job declaring an element type in access.read.memoryElements reads the
// memories of every element of that type it names, lists those elements, and
// writes none of them. A request naming no element reads its declared scopes
// alone, and other types stay out of reach.
func TestMemory_ElementTypeGrantReadsEveryElementOfTheType(t *testing.T) {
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
	job := definitions.Job{Image: "alpine", Commands: []definitions.Command{{Run: new("true")}}}
	definition := workflow.Spec[definitions.Job]{Steps: []workflow.Step[definitions.Job]{{Name: "code", Jobs: []workflow.Job[definitions.Job]{{Name: "code", Spec: job}}}}}
	if err := s.engine.AddWorkflow(t.Context(), "build", definition); err != nil {
		t.Fatal(err)
	}
	port := &corpusPort{server: s}
	open := func(name string, element workflow.Element, permissions objects.Access) api.MemorySession {
		t.Helper()
		run, err := s.engine.CreateRun(t.Context(), workflow.RunRequest{WorkflowID: "build", Element: element})
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		spec := job
		spec.Access = permissions
		attempt := workflow.JobRun[definitions.Job]{ID: "attempt-" + name, Spec: workflow.JobRunSpec[definitions.Job]{RunID: run.ID, WorkflowID: "build", StepName: "code", StepEntry: 1, JobName: "code", Attempt: 1, Element: run.Spec.Element, Job: spec}, Status: workflow.JobRunStatus{State: workflow.JobRunRunning, StateSince: now, StartedAt: now}}
		if err := s.workflows.CreateJobRuns(t.Context(), []workflow.JobRun[definitions.Job]{attempt}); err != nil {
			t.Fatal(err)
		}
		session, err := port.OpenMemories(t.Context(), access.Caller{}, &access.Job{Execution: attempt.ID})
		if err != nil {
			t.Fatal(err)
		}
		return session
	}
	publication := memories.Publication{Metadata: memories.Metadata{MediaType: "text/plain"}, Text: "a pitfall met while coding"}
	write := func(name string, element workflow.Element, keys ...string) {
		t.Helper()
		session := open(name, element, objects.Access{})
		for _, key := range keys {
			if _, err := session.Service.Create(t.Context(), memories.Identity{Scope: corpus.Scope{Kind: corpus.ElementScope, Type: element.Type, ID: element.ID}, Key: key}, publication); err != nil {
				t.Fatal(err)
			}
		}
	}
	write("one", workflow.Element{Type: "intent", ID: "one"}, "decisions", "pitfalls")
	between := time.Now().UTC()
	time.Sleep(2 * time.Millisecond)
	write("two", workflow.Element{Type: "intent", ID: "two"}, "decisions")
	write("topic", workflow.Element{Type: "topic", ID: "ideas"}, "answers")

	batch := open("batch", workflow.Element{Type: "dreaming", ID: "batch"}, objects.Access{
		Read:  objects.ReadAccess{Memory: []objects.Scope{objects.Project}, MemoryElements: []string{"intent"}},
		Write: objects.WriteAccess{Memory: []objects.Scope{objects.Project}},
	})
	one := corpus.Scope{Kind: corpus.ElementScope, Type: "intent", ID: "one"}
	topic := corpus.Scope{Kind: corpus.ElementScope, Type: "topic", ID: "ideas"}

	if scope, err := batch.Service.ResolveScope(one); err != nil || scope != one {
		t.Fatalf("granted element scope = %+v, %v", scope, err)
	}
	if _, err := batch.Service.ResolveScope(topic); err == nil {
		t.Fatal("resolved an element of a type the job does not read")
	}
	if memory, err := batch.Service.GetByIdentity(t.Context(), memories.Identity{Scope: one, Key: "pitfalls"}); err != nil || memory.Key != "pitfalls" {
		t.Fatalf("read a granted element's memory: %+v, %v", memory, err)
	}
	if _, err := batch.Service.GetByIdentity(t.Context(), memories.Identity{Scope: topic, Key: "answers"}); !errors.Is(err, corpus.ErrForbidden) {
		t.Fatalf("read another type's memory: %v", err)
	}

	filter, err := batch.Service.Select([]corpus.Scope{one}, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	page, err := batch.Service.List(t.Context(), memories.ListQuery{Filter: filter, Limit: 10})
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("list a granted element: %+v, %v", page.Items, err)
	}
	filter, err = batch.Service.Select(nil, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if page, err = batch.Service.List(t.Context(), memories.ListQuery{Filter: filter, Limit: 10}); err != nil || len(page.Items) != 0 {
		t.Fatalf("a request naming no element listed %+v, %v", page.Items, err)
	}
	filter, err = batch.Service.Select([]corpus.Scope{one}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	found, err := batch.Service.Search(t.Context(), memories.SearchQuery{Filter: filter, Text: "pitfall", Limit: 10}, "text")
	if err != nil || len(found.Results) != 2 {
		t.Fatalf("search a granted element: %+v, %v", found.Results, err)
	}

	if _, err := batch.Service.Create(t.Context(), memories.Identity{Scope: one, Key: "more"}, publication); !errors.Is(err, corpus.ErrForbidden) {
		t.Fatalf("wrote a granted element's memory: %v", err)
	}
	existing, err := batch.Service.ResolveIdentity(t.Context(), memories.Identity{Scope: one, Key: "decisions"})
	if err != nil {
		t.Fatal(err)
	}
	// A refused change to an existing memory answers not found, as for any job.
	if _, err := batch.Service.Apply(t.Context(), existing.ID, existing.Revision, memories.Delete); !errors.Is(err, corpus.ErrNotFound) {
		t.Fatalf("deleted a granted element's memory: %v", err)
	}
	if _, err := batch.Service.Replace(t.Context(), existing.ID, existing.Revision, publication); !errors.Is(err, corpus.ErrNotFound) {
		t.Fatalf("replaced a granted element's memory: %v", err)
	}
	if kept, err := batch.Service.GetByIdentity(t.Context(), memories.Identity{Scope: one, Key: "decisions"}); err != nil || kept.State != corpus.Active || kept.Revision != existing.Revision {
		t.Fatalf("the refused changes altered the memory: %+v, %v", kept, err)
	}
	if _, err := batch.Service.Create(t.Context(), memories.Identity{Scope: corpus.Scope{Kind: corpus.ProjectScope}, Key: "habits"}, publication); err != nil {
		t.Fatalf("project write: %v", err)
	}

	elements, err := batch.Service.Elements(t.Context(), memories.ElementsQuery{Type: "intent", Limit: 10})
	if err != nil || len(elements.Items) != 2 || elements.Next != "" {
		t.Fatalf("elements: %+v, %v", elements, err)
	}
	if first := elements.Items[0]; first.Scope != one || first.Memories != 2 || !first.UpdatedAt.Before(elements.Items[1].UpdatedAt) {
		t.Fatalf("elements order: %+v", elements.Items)
	}
	recent, err := batch.Service.Elements(t.Context(), memories.ElementsQuery{Type: "intent", UpdatedAfter: between, Limit: 10})
	if err != nil || len(recent.Items) != 1 || recent.Items[0].Scope.ID != "two" {
		t.Fatalf("elements changed after %s: %+v, %v", between, recent.Items, err)
	}
	paged, err := batch.Service.Elements(t.Context(), memories.ElementsQuery{Type: "intent", Limit: 1})
	if err != nil || len(paged.Items) != 1 || paged.Next == "" {
		t.Fatalf("first page: %+v, %v", paged, err)
	}
	paged, err = batch.Service.Elements(t.Context(), memories.ElementsQuery{Type: "intent", Limit: 1, Cursor: paged.Next})
	if err != nil || len(paged.Items) != 1 || paged.Items[0].Scope.ID != "two" || paged.Next != "" {
		t.Fatalf("second page: %+v, %v", paged, err)
	}
	if _, err := batch.Service.Elements(t.Context(), memories.ElementsQuery{Type: "topic", Limit: 10}); !errors.Is(err, corpus.ErrForbidden) {
		t.Fatalf("listed another type: %v", err)
	}
	plain := open("plain", workflow.Element{Type: "intent", ID: "one"}, objects.Access{})
	if _, err := plain.Service.Elements(t.Context(), memories.ElementsQuery{Type: "intent", Limit: 10}); !errors.Is(err, corpus.ErrForbidden) {
		t.Fatalf("a job without the grant listed elements: %v", err)
	}
	if _, err := plain.Service.ResolveScope(corpus.Scope{Kind: corpus.ElementScope, Type: "intent", ID: "two"}); err == nil {
		t.Fatal("a job without the grant named another element")
	}
}
