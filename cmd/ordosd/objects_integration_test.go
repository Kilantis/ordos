//go:build integration

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

// key64 encodes a raw object key the way every keyed objects/activity route
// addresses it: base64url (RFC 4648 §5, unpadded).
func key64(key string) string { return base64.RawURLEncoding.EncodeToString([]byte(key)) }

func resourceAttempt(t *testing.T, s *server, name string, permissions objects.Access, events []workflow.Event, producer bool) access.Job {
	t.Helper()
	job := definitions.Job{Image: "alpine", Commands: []definitions.Command{{Run: new("true")}}, Access: permissions}
	spec := workflow.Spec[definitions.Job]{Steps: []workflow.Step[definitions.Job]{{Name: "work", Jobs: []workflow.Job[definitions.Job]{{Name: "code", Spec: job, SetsOutput: producer}}}}}
	if err := s.engine.AddWorkflow(t.Context(), name, spec); err != nil {
		t.Fatal(err)
	}
	run, err := s.engine.CreateRun(t.Context(), workflow.RunRequest{WorkflowID: name, Element: workflow.Element{Type: "intent", ID: name}, Events: events})
	if err != nil {
		t.Fatal(err)
	}
	attempt := workflow.JobRun[definitions.Job]{ID: "attempt-" + name, Spec: workflow.JobRunSpec[definitions.Job]{RunID: run.ID, WorkflowID: name, StepName: "work", StepEntry: 1, JobName: "code", Attempt: 1, Element: run.Spec.Element, Events: run.Spec.Events, Job: job}, Status: workflow.JobRunStatus{State: workflow.JobRunRunning, StateSince: time.Now().UTC()}}
	if err := s.workflows.CreateJobRuns(t.Context(), []workflow.JobRun[definitions.Job]{attempt}); err != nil {
		t.Fatal(err)
	}
	return access.Job{Execution: attempt.ID, Run: run.ID, Element: run.Spec.Element.String(), Step: "work", Name: "code"}
}

func TestObjects_ScopesAndLifecycle(t *testing.T) {
	s := definitionServer(t)
	port := &objectsPort{server: s}
	permissions := objects.Access{Write: objects.WriteAccess{Objects: []objects.Scope{objects.Element, objects.Run}}}
	first := resourceAttempt(t, s, "first", permissions, nil, false)
	second := resourceAttempt(t, s, "second", objects.Access{}, nil, false)
	first.Element, first.Run = "intent/second", second.Run // Token hints are not authority.
	session, err := port.OpenObjects(t.Context(), access.Caller{}, &first, api.ObjectTarget{Scope: objects.Element}, true)
	if err != nil {
		t.Fatal(err)
	}
	address := objects.Address{Namespace: session.Namespace, Key: "notes/design.md"}
	original, err := session.Objects.Put(t.Context(), address, objects.Object{Kind: objects.File, Mode: 0o644}, strings.NewReader("first"), 5, objects.Condition{})
	if err != nil {
		t.Fatal(err)
	}
	neighbor, err := port.OpenObjects(t.Context(), access.Caller{}, &second, api.ObjectTarget{Scope: objects.Element}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := neighbor.Objects.Head(t.Context(), objects.Address{Namespace: neighbor.Namespace, Key: address.Key}); !errors.Is(err, objects.ErrNotFound) {
		t.Fatalf("neighbor read = %v", err)
	}
	if _, err := port.OpenObjects(t.Context(), access.Caller{}, &first, api.ObjectTarget{Scope: objects.Element, ElementType: "intent", ElementID: "second"}, false); err == nil {
		t.Fatal("accepted an identity override")
	}
	if _, err := port.OpenObjects(t.Context(), access.Caller{}, &second, api.ObjectTarget{Scope: objects.Run}, true); err == nil {
		t.Fatal("default grants allowed run writes")
	}
	ended := workflow.JobRunSucceeded
	endedAt := time.Now().UTC()
	if err := s.workflows.UpdateJobRun(t.Context(), first.Execution, workflow.JobRunRunning, workflow.JobRunUpdate{State: &ended, StateSince: &endedAt, EndedAt: &endedAt}); err != nil {
		t.Fatal(err)
	}
	// The session was authorized before completion; the publication guard must still reject it.
	_, err = session.Objects.Put(t.Context(), address, objects.Object{Kind: objects.File, Mode: 0o644}, strings.NewReader("late"), 4, objects.Condition{ETag: original.ETag})
	var failure *api.Failure
	if !errors.As(err, &failure) || failure.ErrorCode != api.Forbidden {
		t.Fatalf("late write = %v", err)
	}
	current, err := s.objects.Head(t.Context(), address)
	if err != nil || current.ETag != original.ETag {
		t.Fatalf("late upload changed published version: %+v, %v", current, err)
	}
	if _, err := port.OpenObjects(t.Context(), access.Caller{}, &first, api.ObjectTarget{Scope: objects.Element}, false); err == nil {
		t.Fatal("terminal job retained reads")
	}
}

func TestObjects_InputManifestAndOutputDefaults(t *testing.T) {
	s := definitionServer(t)
	port := &objectsPort{server: s}
	key, err := port.prepareInput(t.Context(), []byte("attached payload"))
	if err != nil {
		t.Fatal(err)
	}
	before, err := s.objects.Head(t.Context(), objects.Address{Namespace: key, Key: "payload"})
	if err != nil {
		t.Fatal(err)
	}
	repeated, err := port.prepareInput(t.Context(), []byte("attached payload"))
	if err != nil || repeated != key {
		t.Fatalf("repeated input = %q, %v", repeated, err)
	}
	after, err := s.objects.Head(t.Context(), objects.Address{Namespace: key, Key: "payload"})
	if err != nil || before.ETag != after.ETag {
		t.Fatalf("input version changed: %+v, %v", after, err)
	}
	staging := "input-staging/" + strings.TrimPrefix(key, "input/")
	if _, err := s.objects.Head(t.Context(), objects.Address{Namespace: staging, Key: "payload"}); !errors.Is(err, objects.ErrNotFound) {
		t.Fatalf("staging retained: %v", err)
	}
	events := []workflow.Event{{Name: "comment", Content: "first"}, {Name: "comment", Key: key, Content: "second"}}
	producer := resourceAttempt(t, s, "producer", objects.Access{Write: objects.WriteAccess{Objects: []objects.Scope{objects.Output}}}, events, true)
	manifest, err := port.InputManifest(t.Context(), access.Caller{}, &producer, api.ObjectTarget{})
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Latest != "2" || len(manifest.Events) != 2 || len(manifest.Events[0].Files) != 0 || len(manifest.Events[1].Files) != 1 || manifest.Events[1].Files[0].Key != "payload" {
		t.Fatalf("manifest=%+v", manifest)
	}
	activity, err := s.objects.Activity(t.Context(), objects.ActivityFilter{RunID: producer.Run, JobRunID: producer.Execution, Scope: objects.Input, Limit: 10})
	if err != nil || len(activity.Items) != 2 {
		t.Fatalf("input manifest activity: %+v %v", activity, err)
	}
	for _, item := range activity.Items {
		if item.Operation != "list" {
			t.Fatalf("manifest operation: %+v", item)
		}
	}
	for _, id := range []string{"0", "3", "01", "../1"} {
		if _, err := port.OpenObjects(t.Context(), access.Caller{}, &producer, api.ObjectTarget{Scope: objects.Input, Dedicated: true, InputID: id}, false); err == nil {
			t.Fatalf("accepted input %q", id)
		}
	}
	if _, err := port.OpenObjects(t.Context(), access.Caller{}, &producer, api.ObjectTarget{Scope: objects.Output, Dedicated: true}, true); err != nil {
		t.Fatalf("producer output: %v", err)
	}
	for _, target := range []api.ObjectTarget{{Scope: objects.Output}, {Scope: objects.Input}} {
		if _, err := port.OpenObjects(t.Context(), access.Caller{}, &producer, target, false); err == nil {
			t.Fatalf("generic read accepted %s", target.Scope)
		}
	}
	disabled := resourceAttempt(t, s, "disabled", objects.Access{Read: objects.ReadAccess{Objects: []objects.Scope{}}, Write: objects.WriteAccess{Objects: []objects.Scope{}}}, events, true)
	if _, err := port.InputManifest(t.Context(), access.Caller{}, &disabled, api.ObjectTarget{}); err == nil {
		t.Fatal("disabled input readable")
	}
	if _, err := port.OpenObjects(t.Context(), access.Caller{}, &disabled, api.ObjectTarget{Scope: objects.Output, Dedicated: true}, true); err == nil {
		t.Fatal("disabled output writable")
	}
}

// TestOperatorObjects_InputIsReadableAndOutputIsJobOnly covers the two halves
// of the operator's reach into a run's dedicated namespaces: GET /runs/{run}/input
// reads the incoming events and their attachments for a run, while output has
// no operator route at all and stays reachable only through runs.activity, tested
// separately. Neither scope is ever writable by an operator, which is a
// Go-level OpenObjects rule independent of route shape.
func TestOperatorObjects_InputIsReadableAndOutputIsJobOnly(t *testing.T) {
	s := definitionServer(t)
	port := &objectsPort{server: s}
	input, err := port.prepareInput(t.Context(), []byte("incoming"))
	if err != nil {
		t.Fatal(err)
	}
	job := resourceAttempt(t, s, "operator", objects.Access{}, []workflow.Event{{Name: "comment", Key: input}}, true)
	data := definitionRequest(t, s, http.MethodGet, "/api/v1/runs/"+job.Run+"/input", nil, http.StatusOK)
	var manifest api.InputManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Latest != "1" || len(manifest.Events) != 1 || manifest.Events[0].Event != "comment" || len(manifest.Events[0].Files) != 1 {
		t.Fatalf("operator input manifest=%+v", manifest)
	}
	definitionRequest(t, s, http.MethodGet, "/api/v1/runs/no-such-run/input", nil, http.StatusNotFound)
	definitionRequest(t, s, http.MethodGet, "/api/v1/objects?scope=input&runId="+job.Run, nil, http.StatusNotFound)
	if _, err := s.objects.Put(t.Context(), objects.Address{Namespace: "output/" + job.Execution, Key: "proof"}, objects.Object{Kind: objects.File, Mode: 0o644}, strings.NewReader("published"), 9, objects.Condition{}); err != nil {
		t.Fatal(err)
	}
	definitionRequest(t, s, http.MethodGet, "/api/v1/objects?scope=output&jobRunId="+job.Execution, nil, http.StatusNotFound)
	for _, scope := range []objects.Scope{objects.Input, objects.Output} {
		if _, err := port.OpenObjects(t.Context(), access.Caller{}, nil, api.ObjectTarget{Scope: scope, RunID: job.Run, JobRunID: job.Execution}, true); err == nil {
			t.Fatalf("operator wrote %s", scope)
		}
	}
}

func TestObjectActivityVersions(t *testing.T) {
	s := definitionServer(t)
	permissions := objects.Access{Write: objects.WriteAccess{Objects: []objects.Scope{objects.Element}}}
	job := resourceAttempt(t, s, "history", permissions, nil, false)
	signer, err := access.NewSigner(access.HS256, []byte("test-signing-key"))
	if err != nil {
		t.Fatal(err)
	}
	token, err := signer.Issue(access.Job{Execution: job.Execution, Run: job.Run, Element: job.Element, Step: job.Step, Name: job.Name}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	jobRequest := func(method, path string, body []byte, status int) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(method, path, bytes.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+token)
		if method == http.MethodPut {
			request.Header.Set("Content-Type", "application/octet-stream")
		}
		response := httptest.NewRecorder()
		s.api.ServeHTTP(response, request)
		if response.Code != status {
			t.Fatalf("%s %s = %d, want %d: %s", method, path, response.Code, status, response.Body.String())
		}
		return response
	}
	// runs.activity spans objects, knowledge entries and memories; this run touches only
	// objects, so the objects filter keeps the answer to the rows under test.
	type activityItem struct {
		Resource  string `json:"resource"`
		ID        int64  `json:"id"`
		Operation string `json:"operation"`
		Key       string `json:"key"`
		Objects   struct {
			ID             string `json:"id"`
			Revision       int64  `json:"revision"`
			BeforeRevision int64  `json:"beforeRevision"`
			Namespace      string `json:"namespace"`
			BeforeETag     string `json:"beforeETag"`
		} `json:"objects"`
	}
	activity := func() []activityItem {
		t.Helper()
		var page struct {
			Items []activityItem `json:"items"`
			Next  string         `json:"next,omitempty"`
		}
		body := definitionRequest(t, s, http.MethodGet, "/api/v1/runs/"+job.Run+"/activity?resource=objects", nil, http.StatusOK)
		if err := json.Unmarshal(body, &page); err != nil {
			t.Fatal(err)
		}
		return page.Items
	}

	content := "/api/v1/jobRuns/" + job.Execution + "/objects/" + key64("notes/design.md") + "?scope=element"
	jobRequest(http.MethodPut, content+"&allowMissing=true", []byte("first draft"), http.StatusOK)

	items := activity()
	if len(items) != 1 || items[0].Resource != "objects" || items[0].Operation != "write" || items[0].Objects.Namespace == "" || items[0].Key != "notes/design.md" {
		t.Fatalf("activity after write = %+v", items)
	}
	written := items[0]
	other := resourceAttempt(t, s, "other-history", permissions, nil, false)
	definitionRequest(t, s, http.MethodGet, fmt.Sprintf("/api/v1/runs/%s/activity/objects/%s/revisions/%d", other.Run, written.Objects.ID, written.Objects.Revision), nil, http.StatusNotFound)

	got := definitionRequest(t, s, http.MethodGet, fmt.Sprintf("/api/v1/runs/%s/activity/objects/%s/revisions/%d", job.Run, written.Objects.ID, written.Objects.Revision), nil, http.StatusOK)
	if string(got) != "first draft" {
		t.Fatalf("diff content = %q, want %q", got, "first draft")
	}

	jobRequest(http.MethodPut, content+"&force=true", []byte("second draft"), http.StatusOK)
	jobRequest(http.MethodDelete, "/api/v1/jobRuns/"+job.Execution+"/objects/"+key64("notes/design.md")+"?scope=element&force=true", nil, http.StatusNoContent)

	items = activity()
	// 4, not 3: the second write omits allowMissing, so objectPut's
	// existence check reads the object's metadata first (an extra recorded
	// "head" entry) before the write itself.
	if len(items) != 4 {
		t.Fatalf("activity after delete = %+v", items)
	}
	deleted := items[0] // newest first
	if deleted.Operation != "delete" || deleted.Objects.BeforeETag == "" {
		t.Fatalf("delete entry = %+v", deleted)
	}
	got = definitionRequest(t, s, http.MethodGet, fmt.Sprintf("/api/v1/runs/%s/activity/objects/%s/revisions/%d", job.Run, deleted.Objects.ID, deleted.Objects.BeforeRevision), nil, http.StatusOK)
	if string(got) != "second draft" {
		t.Fatalf("delete entry content (before_etag) = %q, want %q", got, "second draft")
	}

	// The original write's own entry, and the original object's content,
	// remain resolvable through history after both the overwrite and delete.
	got = definitionRequest(t, s, http.MethodGet, fmt.Sprintf("/api/v1/runs/%s/activity/objects/%s/revisions/%d", job.Run, written.Objects.ID, written.Objects.Revision), nil, http.StatusOK)
	if string(got) != "first draft" {
		t.Fatalf("original entry content after overwrite = %q, want %q", got, "first draft")
	}
}

func TestWorkflowObjects_GroupedListingHonorsPageLimit(t *testing.T) {
	s := definitionServer(t)
	catalog := workflowObjects{ObjectCatalog: s.objects, storage: workflowStorageNamespace("build"), assets: versionAssetsNamespace(1)}
	for _, address := range []objects.Address{
		{Namespace: catalog.storage, Key: "notes/one.md"},
		{Namespace: catalog.assets, Key: "guide.md"},
	} {
		if _, err := s.objects.Put(t.Context(), address, objects.Object{Kind: objects.File, Mode: 0o644}, strings.NewReader("x"), 1, objects.Condition{}); err != nil {
			t.Fatal(err)
		}
	}
	options := objects.ListOptions{Limit: 1, Delimiter: "/"}
	var prefixes []string
	for pages := 0; ; pages++ {
		if pages > 2 {
			t.Fatal("listing did not finish")
		}
		page, err := catalog.List(t.Context(), catalog.storage, options)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Items)+len(page.Prefixes) > options.Limit {
			t.Fatalf("page exceeded limit: %+v", page)
		}
		prefixes = append(prefixes, page.Prefixes...)
		if page.Next == "" {
			break
		}
		options.Cursor = page.Next
	}
	if strings.Join(prefixes, ",") != "notes/,assets/" {
		t.Fatalf("listing lost or duplicated a prefix: %v", prefixes)
	}
}

func TestWorkflowObjects_GroupedListingPreservesDescendingOrder(t *testing.T) {
	s := definitionServer(t)
	catalog := workflowObjects{ObjectCatalog: s.objects, storage: workflowStorageNamespace("build"), assets: versionAssetsNamespace(1)}
	for _, address := range []objects.Address{
		{Namespace: catalog.storage, Key: "notes/one.md"},
		{Namespace: catalog.assets, Key: "guide.md"},
	} {
		if _, err := s.objects.Put(t.Context(), address, objects.Object{Kind: objects.File, Mode: 0o644}, strings.NewReader("x"), 1, objects.Condition{}); err != nil {
			t.Fatal(err)
		}
	}
	page, err := catalog.List(t.Context(), catalog.storage, objects.ListOptions{Limit: 10, Delimiter: "/", Order: objects.Descending})
	if err != nil || strings.Join(page.Prefixes, ",") != "notes/,assets/" {
		t.Fatalf("descending groups = %+v, %v", page, err)
	}
}
