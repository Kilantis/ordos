//go:build integration

package store_test

import (
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/db"
	_ "code.kilantis.com/ordos/internal/db/driver"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/definitions/store"
	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

func draftStores(t *testing.T, database *db.Database) (*store.Store, *workflowstore.Store[definitions.Job]) {
	t.Helper()
	return publishingStores(t, database, "draft_")
}

// publishingStores migrates and connects the definitions and workflow stores
// as the server does.
func publishingStores(t *testing.T, database *db.Database, prefix string) (*store.Store, *workflowstore.Store[definitions.Job]) {
	t.Helper()
	defs := openStore(t, database, prefix)
	workflows, err := workflowstore.New[definitions.Job](database, prefix, workflow.QueuePolicy{})
	if err != nil {
		t.Fatal(err)
	}
	defs.SetWorkflowPublisher(workflows.ReplaceDefinitionsTx)
	workflows.SetDefinitionsVersionReader(defs.CurrentVersionTx)
	return defs, workflows
}

func draftWorkflow(target string) workflow.Spec[definitions.Job] {
	step := workflow.Step[definitions.Job]{Name: "build"}
	if target != "" {
		step.Transitions = []workflow.Transition{{On: "continue", Workflow: target, Step: "build"}}
	}
	return workflow.Spec[definitions.Job]{Steps: []workflow.Step[definitions.Job]{step}}
}

func TestDraftsListOrdersFractionalSaveTimes(t *testing.T) {
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	defs, _ := draftStores(t, database)
	start := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	for _, offset := range []time.Duration{time.Nanosecond, 0, time.Second, 100*time.Millisecond + time.Nanosecond, 100 * time.Millisecond} {
		if _, err := defs.CreateDraft(t.Context(), definitions.DraftEdit{At: start.Add(offset)}); err != nil {
			t.Fatal(err)
		}
	}
	drafts, err := defs.ListDrafts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []time.Duration{time.Second, 100*time.Millisecond + time.Nanosecond, 100 * time.Millisecond, time.Nanosecond, 0}
	if len(drafts) != len(want) {
		t.Fatalf("got %d drafts, want %d", len(drafts), len(want))
	}
	for index, offset := range want {
		if !drafts[index].SavedAt.Equal(start.Add(offset)) {
			t.Errorf("draft %d saved at %s, want %s", index, drafts[index].SavedAt, start.Add(offset))
		}
	}
}

func TestDraft_CyclicDefinitionsPublishesTogether(t *testing.T) {
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	defs, workflows := draftStores(t, database)
	draft, err := defs.CreateDraft(t.Context(), definitions.DraftEdit{})
	if err != nil {
		t.Fatal(err)
	}
	firstSpec := draftWorkflow("second")
	firstSpec.Triggers = []workflow.TriggerSubscription{{Endpoint: "hook", Trigger: "first"}}
	draft.Definitions.Workflows["first"] = firstSpec
	draft.Definitions.Workflows["second"] = draftWorkflow("first")
	draft.Definitions.Endpoints["hook"] = hookDefinition("/api/v1/hooks/build", "first")
	draft, err = defs.SaveDraft(t.Context(), draft.ID, draft.Definitions, draft.Revision, definitions.DraftEdit{})
	if err != nil {
		t.Fatal(err)
	}
	if err := defs.CheckDraft(t.Context(), draft.ID, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := workflows.GetWorkflow(t.Context(), "first"); !errors.Is(err, workflow.ErrNoWorkflow) {
		t.Fatalf("check published workflow: %v", err)
	}
	if _, err := defs.GetTrigger(t.Context(), "hook"); !errors.Is(err, definitions.ErrNoHookEndpoint) {
		t.Fatalf("check published endpoint: %v", err)
	}
	// Check leaves the draft available for publication.
	if _, err := defs.PublishDraft(t.Context(), draft.ID, draft.Revision, definitions.Publication{}); err != nil {
		t.Fatal(err)
	}
	first, err := workflows.GetWorkflow(t.Context(), "first")
	if err != nil || !reflect.DeepEqual(first.Spec, draft.Definitions.Workflows["first"]) {
		t.Fatalf("published first: %+v, %v", first, err)
	}
	if _, err := workflows.GetWorkflow(t.Context(), "second"); err != nil {
		t.Fatal(err)
	}
	if _, err := defs.GetTrigger(t.Context(), "hook"); err != nil {
		t.Fatal(err)
	}
	if _, err := defs.PublishDraft(t.Context(), draft.ID, draft.Revision, definitions.Publication{}); !errors.Is(err, definitions.ErrNoDraft) {
		t.Fatalf("publication replay: %v", err)
	}
	// Removing a whole cycle and its hook is also one valid publication.
	empty, err := defs.CreateDraft(t.Context(), definitions.DraftEdit{})
	if err != nil {
		t.Fatal(err)
	}
	empty, err = defs.SaveDraft(t.Context(), empty.ID, definitions.Definitions{}, empty.Revision, definitions.DraftEdit{})
	if err != nil {
		t.Fatal(err)
	}
	if len(empty.Definitions.Workflows) != 0 || len(empty.Definitions.Endpoints) != 0 {
		t.Fatalf("save kept deleted entries: %+v", empty)
	}
	if _, err := defs.PublishDraft(t.Context(), empty.ID, empty.Revision, definitions.Publication{}); err != nil {
		t.Fatal(err)
	}
}

func TestDraft_InvalidEndpointIDCannotBePublished(t *testing.T) {
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	defs, _ := draftStores(t, database)
	draft, err := defs.CreateDraft(t.Context(), definitions.DraftEdit{})
	if err != nil {
		t.Fatal(err)
	}
	draft.Definitions.Workflows["build"] = draftWorkflow("")
	draft.Definitions.Endpoints["nested/id"] = hookDefinition("/api/v1/hooks/build", "build")
	draft, err = defs.SaveDraft(t.Context(), draft.ID, draft.Definitions, draft.Revision, definitions.DraftEdit{})
	if err != nil {
		t.Fatal(err)
	}
	var refusal *definitions.Refusal
	if err := defs.CheckDraft(t.Context(), draft.ID, nil); !errors.As(err, &refusal) {
		t.Fatalf("unaddressable endpoint accepted: %v", err)
	}
	if len(refusal.Faults) != 1 || refusal.Faults[0].Field != "triggers.nested/id.id" {
		t.Fatalf("wrong refusal: %+v", refusal.Faults)
	}
	for _, id := range []string{"bad\x1b[2J", strings.Repeat("large", 1000) + "/"} {
		draft.Definitions.Endpoints = map[string]definitions.EndpointDeclaration{id: hookDefinition("/api/v1/hooks/build", "build")}
		if draft, err = defs.SaveDraft(t.Context(), draft.ID, draft.Definitions, draft.Revision, definitions.DraftEdit{}); err != nil {
			t.Fatal(err)
		}
		err := defs.CheckDraft(t.Context(), draft.ID, nil)
		if !errors.As(err, &refusal) || len(refusal.Faults) != 1 || refusal.Faults[0].Field != "triggers[0].id" {
			t.Fatalf("wrong invalid-ID diagnostic: %v", err)
		}
		if strings.Contains(err.Error(), "\x1b") || len(err.Error()) > 300 {
			t.Fatalf("diagnostic echoes unsafe or oversized ID: %q", err)
		}
	}
}

func TestDraft_IncompleteDefinitionsPersistsWithoutPublishing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "definitions.db")
	database, err := db.Open(t.Context(), db.Settings{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	defs, workflows := draftStores(t, database)
	draft, err := defs.CreateDraft(t.Context(), definitions.DraftEdit{})
	if err != nil {
		t.Fatal(err)
	}
	draft.Definitions.Workflows["first"] = draftWorkflow("missing")
	draft, err = defs.SaveDraft(t.Context(), draft.ID, draft.Definitions, draft.Revision, definitions.DraftEdit{})
	if err != nil {
		t.Fatalf("incomplete edit refused: %v", err)
	}
	for _, operation := range []func() error{
		func() error { return defs.CheckDraft(t.Context(), draft.ID, nil) },
		func() error {
			_, err := defs.PublishDraft(t.Context(), draft.ID, draft.Revision, definitions.Publication{})
			return err
		},
	} {
		var refused *workflow.Refusal
		if err := operation(); !errors.As(err, &refused) {
			t.Fatalf("missing destination accepted: %v", err)
		}
		if _, err := workflows.GetWorkflow(t.Context(), "first"); !errors.Is(err, workflow.ErrNoWorkflow) {
			t.Fatalf("failed operation published: %v", err)
		}
	}
	secondDB, err := db.Open(t.Context(), db.Settings{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { secondDB.Close() })
	reopened, _ := draftStores(t, secondDB)
	stored, err := reopened.GetDraft(t.Context(), draft.ID)
	if err != nil || !reflect.DeepEqual(stored, draft) {
		t.Fatalf("draft lost: %+v, %v", stored, err)
	}
	if err := defs.DeleteDraft(t.Context(), draft.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := defs.SaveDraft(t.Context(), draft.ID, definitions.Definitions{}, draft.Revision, definitions.DraftEdit{}); !errors.Is(err, definitions.ErrNoDraft) {
		t.Fatalf("save recreated a discarded draft: %v", err)
	}
	if err := defs.DeleteDraft(t.Context(), draft.ID); !errors.Is(err, definitions.ErrNoDraft) {
		t.Fatalf("delete missing draft: %v", err)
	}
}

func TestDraft_ConcurrentCreationsMakeSeparateDraftsAndEditsConflict(t *testing.T) {
	path := filepath.Join(t.TempDir(), "definitions.db")
	var repositories []*store.Store
	for range 2 {
		database, err := db.Open(t.Context(), db.Settings{Path: path})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { database.Close() })
		repository, _ := draftStores(t, database)
		repositories = append(repositories, repository)
	}
	if drafts, err := repositories[0].ListDrafts(t.Context()); err != nil || len(drafts) != 0 {
		t.Fatalf("unexpected drafts: %+v, %v", drafts, err)
	}
	type result struct {
		draft definitions.Draft
		err   error
	}
	start, results := make(chan struct{}), make(chan result, 2)
	for _, repository := range repositories {
		go func() {
			<-start
			draft, err := repository.CreateDraft(t.Context(), definitions.DraftEdit{})
			results <- result{draft, err}
		}()
	}
	close(start)
	var created []definitions.Draft
	for range 2 {
		got := <-results
		if got.err != nil {
			t.Fatalf("creation: %v", got.err)
		}
		created = append(created, got.draft)
	}
	if created[0].ID == created[1].ID {
		t.Fatalf("both creations returned draft %s", created[0].ID)
	}
	if drafts, err := repositories[1].ListDrafts(t.Context()); err != nil || len(drafts) != 2 {
		t.Fatalf("drafts after two creations: %+v, %v", drafts, err)
	}
	original := created[0]
	start = make(chan struct{})
	for index, repository := range repositories {
		go func() {
			<-start
			defs := definitions.Definitions{Workflows: map[string]workflow.Spec[definitions.Job]{[]string{"first", "second"}[index]: draftWorkflow("")}}
			draft, err := repository.SaveDraft(t.Context(), original.ID, defs, original.Revision, definitions.DraftEdit{})
			results <- result{draft, err}
		}()
	}
	close(start)
	var saved definitions.Draft
	conflicts := 0
	for range 2 {
		got := <-results
		if errors.Is(got.err, definitions.ErrDraftChanged) {
			conflicts++
			continue
		}
		if got.err != nil {
			t.Fatal(got.err)
		}
		saved = got.draft
	}
	if conflicts != 1 {
		t.Fatalf("concurrent edits: %d conflicts", conflicts)
	}
	current, err := repositories[1].GetDraft(t.Context(), original.ID)
	if err != nil || !reflect.DeepEqual(current, saved) {
		t.Fatalf("saved draft: %+v, %v", current, err)
	}
	if _, err := repositories[0].SaveDraft(t.Context(), original.ID, original.Definitions, original.Revision, definitions.DraftEdit{}); !errors.Is(err, definitions.ErrDraftChanged) {
		t.Fatalf("stale edit: %v", err)
	}
	previous, err := repositories[1].GetDraftRevision(t.Context(), original.ID, original.Revision)
	if err != nil || !reflect.DeepEqual(previous, original) {
		t.Fatalf("original revision: %+v, %v", previous, err)
	}
	if _, err := repositories[0].PublishDraft(t.Context(), original.ID, original.Revision, definitions.Publication{}); !errors.Is(err, definitions.ErrDraftChanged) {
		t.Fatalf("stale publication: %v", err)
	}

	snapshot, err := repositories[1].Snapshot(t.Context())
	if err != nil || len(snapshot.Workflows) != 0 {
		t.Fatalf("save published the draft: %+v, %v", snapshot, err)
	}
	if err := repositories[0].CheckDraft(t.Context(), current.ID, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := repositories[0].PublishDraft(t.Context(), current.ID, current.Revision, definitions.Publication{}); err != nil {
		t.Fatal(err)
	}
	if _, err := repositories[1].GetDraft(t.Context(), current.ID); !errors.Is(err, definitions.ErrNoDraft) {
		t.Fatalf("publication kept draft: %v", err)
	}
	if other, err := repositories[1].GetDraft(t.Context(), created[1].ID); err != nil || other.BaseVersion != 0 {
		t.Fatalf("the other draft after publication: %+v, %v", other, err)
	}
	next, err := repositories[1].CreateDraft(t.Context(), definitions.DraftEdit{})
	if err != nil || next.ID == original.ID || !reflect.DeepEqual(next.Definitions.Workflows, current.Definitions.Workflows) {
		t.Fatalf("next draft: %+v, %v", next, err)
	}
}

func TestDraft_SchemaAllowsSeveralDrafts(t *testing.T) {
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	draftStores(t, database)
	for _, id := range []string{"first", "second"} {
		if err := database.Write(t.Context(), func(tx *sql.Tx) error {
			_, err := tx.ExecContext(t.Context(), `INSERT INTO draft_definitions_drafts(id,definitions) VALUES (?,'{}')`, id)
			return err
		}); err != nil {
			t.Fatalf("draft %s: %v", id, err)
		}
	}
}

func TestDraft_ProtectsActiveSnapshotsAndPreservesPause(t *testing.T) {
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	defs, workflows := draftStores(t, database)
	if err := workflows.CreateWorkflow(t.Context(), "target", draftWorkflow("")); err != nil {
		t.Fatal(err)
	}
	if err := workflows.CreateWorkflow(t.Context(), "source", draftWorkflow("target")); err != nil {
		t.Fatal(err)
	}
	run := workflow.Run{ID: "active", Spec: workflow.RunSpec{WorkflowID: "source", WorkflowRevision: 1}, Status: workflow.RunStatus{State: workflow.RunQueued, CreationTime: time.Now()}}
	if err := workflows.CreateRun(t.Context(), run, draftWorkflow("target")); err != nil {
		t.Fatal(err)
	}
	draft, err := defs.CreateDraft(t.Context(), definitions.DraftEdit{})
	if err != nil {
		t.Fatal(err)
	}
	draft.Definitions.Workflows["source"] = draftWorkflow("")
	delete(draft.Definitions.Workflows, "target")
	draft, err = defs.SaveDraft(t.Context(), draft.ID, draft.Definitions, draft.Revision, definitions.DraftEdit{})
	if err != nil {
		t.Fatal(err)
	}
	if err := workflows.SetWorkflowPaused(t.Context(), "source", true, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, check := range []bool{true, false} {
		var err error
		if check {
			err = defs.CheckDraft(t.Context(), draft.ID, nil)
		} else {
			_, err = defs.PublishDraft(t.Context(), draft.ID, draft.Revision, definitions.Publication{})
		}
		var refused *workflow.Refusal
		if !errors.As(err, &refused) {
			t.Fatalf("active snapshot dependency lost: %v", err)
		}
	}
	if err := workflows.EndRun(t.Context(), run.ID, workflow.RunSucceeded, workflow.Result{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := defs.PublishDraft(t.Context(), draft.ID, draft.Revision, definitions.Publication{}); err != nil {
		t.Fatal(err)
	}
	source, err := workflows.GetWorkflow(t.Context(), "source")
	if err != nil || !source.Status.Paused {
		t.Fatalf("pause lost: %+v, %v", source, err)
	}
	snapshot, err := workflows.GetRunWorkflow(t.Context(), run.ID)
	if err != nil || !reflect.DeepEqual(snapshot.Spec, draftWorkflow("target")) {
		t.Fatalf("run snapshot changed: %+v, %v", snapshot, err)
	}
}

func TestDraft_RevisionsRecordTheirAuthorAndTime(t *testing.T) {
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	defs, _ := draftStores(t, database)
	// Times are kept to the nanosecond and read back in UTC.
	created := time.Date(2026, 10, 14, 9, 30, 0, 123456789, time.FixedZone("Paris", 2*60*60))
	draft, err := defs.CreateDraft(t.Context(), definitions.DraftEdit{Author: "alice", At: created})
	if err != nil {
		t.Fatal(err)
	}
	if draft.Author != "alice" || !draft.SavedAt.Equal(created) || draft.SavedAt.Location() != time.UTC {
		t.Fatalf("created draft = %+v, want revision 1 by alice at %v in UTC", draft, created)
	}
	first := draft
	saves := []definitions.DraftEdit{{Author: "bob", At: created.Add(time.Minute)}, {Author: "alice", At: created.Add(2 * time.Minute)}}
	for index, edit := range saves {
		next := definitions.Definitions{Workflows: maps.Clone(draft.Definitions.Workflows), Endpoints: draft.Definitions.Endpoints}
		next.Workflows[fmt.Sprintf("build%d", index)] = draftWorkflow("")
		if draft, err = defs.SaveDraft(t.Context(), draft.ID, next, draft.Revision, edit); err != nil {
			t.Fatal(err)
		}
	}
	current, err := defs.GetDraft(t.Context(), draft.ID)
	if err != nil || !reflect.DeepEqual(current, draft) || current.Revision != 3 || current.Author != "alice" || !current.SavedAt.Equal(saves[1].At) {
		t.Fatalf("current draft = %+v, %v; want revision 3 saved by alice as returned %+v", current, err, draft)
	}
	// The revision an editor started from stays readable for a merge.
	for _, want := range []definitions.Draft{first, {ID: draft.ID, Revision: 2, Author: "bob", SavedAt: saves[0].At.UTC()}} {
		got, err := defs.GetDraftRevision(t.Context(), draft.ID, want.Revision)
		if err != nil || got.Author != want.Author || !got.SavedAt.Equal(want.SavedAt) {
			t.Fatalf("revision %d = %+v, %v; want saved by %s at %v", want.Revision, got, err, want.Author, want.SavedAt)
		}
	}
	if got, _ := defs.GetDraftRevision(t.Context(), draft.ID, 1); !reflect.DeepEqual(got, first) {
		t.Fatalf("revision 1 = %+v, want %+v", got, first)
	}

	stale := definitions.DraftEdit{Author: "carol", At: created.Add(time.Hour)}
	want := &definitions.DraftChangedError{Revision: 3, Author: "alice", SavedAt: saves[1].At.UTC()}
	_, saveErr := defs.SaveDraft(t.Context(), draft.ID, first.Definitions, first.Revision, stale)
	_, publishErr := defs.PublishDraft(t.Context(), draft.ID, first.Revision, definitions.Publication{Author: "carol", At: stale.At})
	for operation, err := range map[string]error{"save": saveErr, "publication": publishErr} {
		var changed *definitions.DraftChangedError
		if !errors.As(err, &changed) || !errors.Is(err, definitions.ErrDraftChanged) || !reflect.DeepEqual(changed, want) {
			t.Fatalf("stale %s = %v, want %+v", operation, err, want)
		}
	}
	if current, _ := defs.GetDraft(t.Context(), draft.ID); current.Revision != 3 || current.Author != "alice" {
		t.Fatalf("refused edits changed the draft: %+v", current)
	}

	if _, err := defs.PublishDraft(t.Context(), draft.ID, draft.Revision, definitions.Publication{Author: "alice", At: stale.At}); err != nil {
		t.Fatal(err)
	}
	if _, err := defs.GetDraftRevision(t.Context(), draft.ID, 1); !errors.Is(err, definitions.ErrNoDraft) {
		t.Fatalf("revision of a published draft: %v", err)
	}
}

// A definition the published definitions lack needs a lowercase identifier;
// published identifiers stay valid with the syntax they were published with.
func TestDraft_NewIdentifiersAreLowercase(t *testing.T) {
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	defs, workflows := draftStores(t, database)
	// An installation published these identifiers before the rule existed.
	if err := workflows.CreateWorkflow(t.Context(), "Legacy-Build", draftWorkflow("")); err != nil {
		t.Fatal(err)
	}
	err = database.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), "INSERT INTO draft_hook_endpoints (id, definition) VALUES ('Legacy_Hook', ?)",
			`{"path":"/api/v1/hooks/legacy","proof":{"type":"none"},"triggers":{"push":{"when":"true","identifier":"'issue/1'"}}}`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	draft, err := defs.CreateDraft(t.Context(), definitions.DraftEdit{})
	if err != nil {
		t.Fatal(err)
	}
	draft.Definitions.Workflows["Review"] = draftWorkflow("")
	draft.Definitions.Workflows["release-2"] = draftWorkflow("Legacy-Build")
	draft.Definitions.Endpoints["New_Hook"] = hookDefinition("/api/v1/hooks/new", "push")
	if draft, err = defs.SaveDraft(t.Context(), draft.ID, draft.Definitions, draft.Revision, definitions.DraftEdit{}); err != nil {
		t.Fatal(err)
	}
	check := defs.CheckDraft(t.Context(), draft.ID, nil)
	_, publication := defs.PublishDraft(t.Context(), draft.ID, draft.Revision, definitions.Publication{})
	for operation, err := range map[string]error{"check": check, "publication": publication} {
		var refusal *definitions.Refusal
		if !errors.As(err, &refusal) {
			t.Fatalf("%s accepted new uppercase identifiers: %v", operation, err)
		}
		var fields []string
		for _, fault := range refusal.Faults {
			fields = append(fields, fault.Field)
		}
		if want := []string{"workflows.Review.id", "triggers.New_Hook.id"}; !reflect.DeepEqual(fields, want) {
			t.Fatalf("%s faults on %v, want %v: %v", operation, fields, want, err)
		}
	}
	delete(draft.Definitions.Workflows, "Review")
	delete(draft.Definitions.Endpoints, "New_Hook")
	draft.Definitions.Endpoints["new-hook"] = hookDefinition("/api/v1/hooks/new", "push")
	if draft, err = defs.SaveDraft(t.Context(), draft.ID, draft.Definitions, draft.Revision, definitions.DraftEdit{}); err != nil {
		t.Fatal(err)
	}
	if _, err := defs.PublishDraft(t.Context(), draft.ID, draft.Revision, definitions.Publication{}); err != nil {
		t.Fatalf("published identifiers refused: %v", err)
	}
	if legacy, err := workflows.GetWorkflow(t.Context(), "Legacy-Build"); err != nil || legacy.Revision != 1 {
		t.Fatalf("published workflow after republication: %+v, %v; want revision 1", legacy, err)
	}
	if legacy, err := defs.GetTrigger(t.Context(), "Legacy_Hook"); err != nil || legacy.Revision != 1 {
		t.Fatalf("published trigger after republication: %+v, %v; want revision 1", legacy, err)
	}
}

// Names are stored with the definitions; definitions without one keep the
// stored form they had before names existed, so their revisions stay.
func TestDraft_NamesAreOptional(t *testing.T) {
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	defs, workflows := draftStores(t, database)
	draft, err := defs.CreateDraft(t.Context(), definitions.DraftEdit{})
	if err != nil {
		t.Fatal(err)
	}
	named := draftWorkflow("")
	named.Name = "Revue des changements"
	trigger := hookDefinition("/api/v1/hooks/forge", "opened")
	trigger.Name = "Forge"
	draft.Definitions.Workflows["review"] = named
	draft.Definitions.Workflows["build"] = draftWorkflow("")
	draft.Definitions.Endpoints["forge"] = trigger
	draft.Definitions.Endpoints["plain"] = hookDefinition("/api/v1/hooks/plain", "push")
	if draft, err = defs.SaveDraft(t.Context(), draft.ID, draft.Definitions, draft.Revision, definitions.DraftEdit{}); err != nil {
		t.Fatal(err)
	}
	if _, err := defs.PublishDraft(t.Context(), draft.ID, draft.Revision, definitions.Publication{}); err != nil {
		t.Fatal(err)
	}
	var buildJSON, plainTriggerJSON string
	err = database.Write(t.Context(), func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(t.Context(), "SELECT spec FROM draft_workflows WHERE id = 'build'").Scan(&buildJSON); err != nil {
			return err
		}
		return tx.QueryRowContext(t.Context(), "SELECT definition FROM draft_hook_endpoints WHERE id = 'plain'").Scan(&plainTriggerJSON)
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(buildJSON), `"name":""`) || strings.Contains(plainTriggerJSON, `"name"`) {
		t.Fatalf("definitions without a name store one: %s, %s", buildJSON, plainTriggerJSON)
	}
	review, err := workflows.GetWorkflow(t.Context(), "review")
	if err != nil || review.Spec.Name != "Revue des changements" {
		t.Fatalf("named workflow: %+v, %v", review, err)
	}
	forge, err := defs.GetTrigger(t.Context(), "forge")
	if err != nil || forge.Definition.Name != "Forge" {
		t.Fatalf("named trigger: %+v, %v", forge, err)
	}

	// Renaming changes only the renamed definitions.
	draft, err = defs.CreateDraft(t.Context(), definitions.DraftEdit{})
	if err != nil {
		t.Fatal(err)
	}
	renamed := draft.Definitions.Workflows["build"]
	renamed.Name = "Construction"
	draft.Definitions.Workflows["build"] = renamed
	if draft, err = defs.SaveDraft(t.Context(), draft.ID, draft.Definitions, draft.Revision, definitions.DraftEdit{}); err != nil {
		t.Fatal(err)
	}
	if _, err := defs.PublishDraft(t.Context(), draft.ID, draft.Revision, definitions.Publication{}); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]int64{"build": 2, "review": 1} {
		if got, err := workflows.GetWorkflow(t.Context(), id); err != nil || got.Revision != want {
			t.Errorf("workflow %s: revision %d, %v; want %d", id, got.Revision, err, want)
		}
	}
	for _, id := range []string{"forge", "plain"} {
		if got, err := defs.GetTrigger(t.Context(), id); err != nil || got.Revision != 1 {
			t.Errorf("trigger %s: revision %d, %v; want 1", id, got.Revision, err)
		}
	}
}
