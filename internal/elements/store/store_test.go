//go:build integration

package store_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/db"
	_ "code.kilantis.com/ordos/internal/db/driver"
	"code.kilantis.com/ordos/internal/elements"
	elementstore "code.kilantis.com/ordos/internal/elements/store"
	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

const prefix = "flow_"

var began = time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)

type fixture struct {
	database *db.Database
	runs     *workflowstore.Store[string]
	records  *elementstore.Store
}

// open migrates the workflow store, lets prepare create runs, then migrates
// the element store, whose first migration gives those runs' elements a record.
func open(t *testing.T, prepare func(*workflowstore.Store[string])) *fixture {
	t.Helper()
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	name, schema, err := workflowstore.Schema(prefix)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(t.Context(), name, schema); err != nil {
		t.Fatal(err)
	}
	runs, err := workflowstore.New[string](database, prefix, workflow.QueuePolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if prepare != nil {
		prepare(runs)
	}
	name, schema, err = elementstore.Schema(prefix)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := database.Migrate(t.Context(), name, schema); err != nil {
			t.Fatal(err)
		}
	}
	records, err := elementstore.New(database, prefix)
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{database: database, runs: runs, records: records}
}

var spec = workflow.Spec[string]{Steps: []workflow.Step[string]{{Name: "work", Jobs: []workflow.Job[string]{{Name: "job", Spec: "job"}}}}}

func run(t *testing.T, runs *workflowstore.Store[string], id, workflowID, element string, state workflow.RunState, created time.Time) {
	t.Helper()
	status := workflow.RunStatus{State: state, Step: "work", CreationTime: created}
	if state.IsTerminal() {
		status.StartTime, status.EndTime = created, created.Add(time.Hour)
	}
	if err := runs.CreateRun(t.Context(), workflow.Run{ID: id, Spec: workflow.RunSpec{WorkflowID: workflowID, Element: workflow.Element{Type: "issue", ID: element}}, Status: status}, spec); err != nil {
		t.Fatal(err)
	}
}

// At migration, an element with a queued, running or paused run is open and
// the others are closed, at the end of their last run, with a status change
// naming the migration. Runs of reserved workflows have no record.
func TestMigration_GivesExistingElementsARecord(t *testing.T) {
	f := open(t, func(runs *workflowstore.Store[string]) {
		if err := runs.CreateWorkflow(t.Context(), "build", spec); err != nil {
			t.Fatal(err)
		}
		if err := runs.PutReservedWorkflow(t.Context(), "check", spec); err != nil {
			t.Fatal(err)
		}
		run(t, runs, "queued", "build", "1", workflow.RunQueued, began)
		run(t, runs, "old", "build", "1", workflow.RunSucceeded, began.Add(-48*time.Hour))
		run(t, runs, "paused", "build", "2", workflow.RunPaused, began)
		run(t, runs, "first", "build", "3", workflow.RunSucceeded, began.Add(-72*time.Hour))
		run(t, runs, "last", "build", "3", workflow.RunFailed, began.Add(-24*time.Hour))
		run(t, runs, "self", "check", "4", workflow.RunSucceeded, began)
	})
	for id, want := range map[string]elements.Status{"1": elements.Open, "2": elements.Open, "3": elements.Closed} {
		record, err := f.records.Get(t.Context(), "issue", id)
		if err != nil {
			t.Fatalf("element %s: %v", id, err)
		}
		if record.Status != want || record.StatusBy.Kind != "ordos" || record.StatusNote == "" {
			t.Errorf("element %s = %+v, want %s set by ordos with a note", id, record, want)
		}
	}
	closed, _ := f.records.Get(t.Context(), "issue", "3")
	if want := began.Add(-23 * time.Hour); !closed.StatusChangedAt.Equal(want) || !closed.CreatedAt.Equal(began.Add(-72*time.Hour)) {
		t.Errorf("closed element changed at %v, created at %v; want the end of its last run %v", closed.StatusChangedAt, closed.CreatedAt, want)
	}
	if _, err := f.records.Get(t.Context(), "issue", "4"); !errors.Is(err, elements.ErrNotFound) {
		t.Errorf("reserved run's element: %v, want no record", err)
	}
	history, err := f.records.Statuses(t.Context(), "issue", "3")
	if err != nil || len(history) != 1 || history[0].Author.Kind != "ordos" || history[0].Status != elements.Closed {
		t.Fatalf("history = %+v, %v; want one change by ordos", history, err)
	}
}

func openForRun(t *testing.T, f *fixture, id, element string, at time.Time, reopens bool) {
	t.Helper()
	err := f.database.Write(t.Context(), func(tx *sql.Tx) error {
		return f.records.OpenForRunTx(t.Context(), tx, elementstore.RunStart{Type: "issue", ID: element, Run: id, Workflow: "build", At: at, Reopens: reopens})
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The first run opens an element; a run on a closed element reopens it
// unless its workflow declares reopens false.
func TestOpenForRun_OpensAndReopens(t *testing.T) {
	f := open(t, nil)
	openForRun(t, f, "first", "7", began, true)
	record, err := f.records.Get(t.Context(), "issue", "7")
	if err != nil || record.Status != elements.Open || record.StatusBy.Run != "first" || !record.CreatedAt.Equal(began) {
		t.Fatalf("after the first run: %+v, %v", record, err)
	}
	person := elements.PersonAuthor("lea")
	if _, err := f.records.SetStatus(t.Context(), "issue", "7", elements.Closed, person, "merged", began.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	openForRun(t, f, "learn", "7", began.Add(2*time.Hour), false)
	if record, _ = f.records.Get(t.Context(), "issue", "7"); record.Status != elements.Closed || record.StatusNote != "merged" {
		t.Fatalf("a run declaring reopens false changed the status: %+v", record)
	}
	openForRun(t, f, "fix", "7", began.Add(3*time.Hour), true)
	if record, _ = f.records.Get(t.Context(), "issue", "7"); record.Status != elements.Open || record.StatusBy.Run != "fix" || record.StatusNote != "" {
		t.Fatalf("a run did not reopen the element: %+v", record)
	}
	history, err := f.records.Statuses(t.Context(), "issue", "7")
	if err != nil || len(history) != 3 {
		t.Fatalf("history = %+v, %v; want open, closed, reopened", history, err)
	}
	if history[1].Author != person || history[1].Note != "merged" || history[0].Author.Run != "fix" {
		t.Fatalf("history = %+v", history)
	}
	// Closing a closed element, or opening an open one, records nothing.
	if _, err := f.records.SetStatus(t.Context(), "issue", "7", elements.Open, person, "again", began.Add(4*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if again, _ := f.records.Statuses(t.Context(), "issue", "7"); len(again) != 3 {
		t.Fatalf("a repeated status was recorded: %+v", again)
	}
}

func text(value string) *string { return &value }

// A job creates an entry, a later job of another workflow changes only its
// state, and the history shows both changes with their runs.
func TestPutEntry_PartialUpdatesKeepHistory(t *testing.T) {
	f := open(t, nil)
	openForRun(t, f, "dev", "8", began, true)
	developer := elements.RunAuthor("dev", "development", "publish")
	created, err := f.records.PutEntry(t.Context(), "issue", "8", "mr-client", elements.EntryWrite{Title: text("client !12"), Section: text("merge-requests"), State: text("open"), Who: text("ordos"), Link: text("https://gitlab.example/mr/12")}, developer, began)
	if err != nil {
		t.Fatal(err)
	}
	if created.Title != "client !12" || created.UpdatedBy != developer {
		t.Fatalf("created = %+v", created)
	}
	if _, err := f.records.PutEntry(t.Context(), "issue", "8", "untitled", elements.EntryWrite{State: text("open")}, developer, began); err == nil {
		t.Fatal("an entry without a title was created")
	}
	tracker := elements.RunAuthor("track", "delivery-tracking", "inspect")
	updated, err := f.records.PutEntry(t.Context(), "issue", "8", "mr-client", elements.EntryWrite{State: text("done")}, tracker, began.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if updated.State != elements.EntryDone || updated.Title != "client !12" || updated.Link != "https://gitlab.example/mr/12" || updated.UpdatedBy != tracker {
		t.Fatalf("updated = %+v", updated)
	}
	// Writing the current values again changes and records nothing.
	if _, err := f.records.PutEntry(t.Context(), "issue", "8", "mr-client", elements.EntryWrite{State: text("done")}, tracker, began.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	cleared, err := f.records.PutEntry(t.Context(), "issue", "8", "mr-client", elements.EntryWrite{Link: text("")}, tracker, began.Add(3*time.Hour))
	if err != nil || cleared.Link != "" {
		t.Fatalf("clearing the link: %+v, %v", cleared, err)
	}
	history, err := f.records.EntryHistory(t.Context(), "issue", "8", "mr-client")
	if err != nil || len(history) != 3 {
		t.Fatalf("history = %+v, %v", history, err)
	}
	if history[2].Action != elements.EntryCreated || history[2].Author.Run != "dev" || *history[2].Changes["title"][1] != "client !12" {
		t.Errorf("creation = %+v", history[2])
	}
	if history[1].Action != elements.EntryUpdated || history[1].Author.Run != "track" || len(history[1].Changes) != 1 || *history[1].Changes["state"][0] != "open" {
		t.Errorf("state change = %+v", history[1])
	}
	if err := f.records.DeleteEntry(t.Context(), "issue", "8", "mr-client", tracker, began.Add(4*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := f.records.DeleteEntry(t.Context(), "issue", "8", "mr-client", tracker, began.Add(4*time.Hour)); !errors.Is(err, elements.ErrEntryNotFound) {
		t.Fatalf("deleting a deleted entry: %v", err)
	}
	if history, _ = f.records.EntryHistory(t.Context(), "issue", "8", "mr-client"); len(history) != 4 || history[0].Action != elements.EntryDeleted {
		t.Fatalf("history after deletion = %+v", history)
	}
	if _, err := f.records.PutEntry(t.Context(), "issue", "missing", "a", elements.EntryWrite{Title: text("a")}, tracker, began); !errors.Is(err, elements.ErrNotFound) {
		t.Fatalf("an entry of an unknown element: %v", err)
	}
}

// Approving sets an entry awaiting a person to done and refusing to failed;
// the comment replaces the detail, cleared without one. Other entries are
// refused.
func TestDecideEntry_OnlyOpenEntriesAwaitingAPerson(t *testing.T) {
	f := open(t, nil)
	openForRun(t, f, "dev", "9", began, true)
	job := elements.RunAuthor("dev", "development", "publish")
	for key, who := range map[string]string{"acceptance": "person", "pipeline": "ordos"} {
		if _, err := f.records.PutEntry(t.Context(), "issue", "9", key, elements.EntryWrite{Title: text(key), State: text("open"), Who: text(who), Detail: text("to do")}, job, began); err != nil {
			t.Fatal(err)
		}
	}
	lea := elements.PersonAuthor("lea")
	if _, err := f.records.DecideEntry(t.Context(), "issue", "9", "pipeline", true, "", "", lea, began); !errors.Is(err, elements.ErrNotAwaitingPerson) {
		t.Fatalf("approving an entry awaiting ordos: %v", err)
	}
	refused, err := f.records.DecideEntry(t.Context(), "issue", "9", "acceptance", false, "dates in US format", "", lea, began.Add(time.Hour))
	if err != nil || refused.State != elements.EntryFailed || refused.Detail != "dates in US format" || refused.UpdatedBy != lea {
		t.Fatalf("refused = %+v, %v", refused, err)
	}
	if _, err := f.records.DecideEntry(t.Context(), "issue", "9", "acceptance", true, "", "", lea, began); !errors.Is(err, elements.ErrNotAwaitingPerson) {
		t.Fatalf("approving a failed entry: %v", err)
	}
	if _, err := f.records.PutEntry(t.Context(), "issue", "9", "acceptance", elements.EntryWrite{State: text("open")}, job, began.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	approved, err := f.records.DecideEntry(t.Context(), "issue", "9", "acceptance", true, "", "", lea, began.Add(3*time.Hour))
	if err != nil || approved.State != elements.EntryDone || approved.Detail != "" {
		t.Fatalf("approved = %+v, %v", approved, err)
	}
	history, err := f.records.EntryHistory(t.Context(), "issue", "9", "acceptance")
	if err != nil || history[0].Action != elements.EntryApproved || history[0].Author != lea || history[2].Comment != "dates in US format" {
		t.Fatalf("history = %+v, %v", history, err)
	}
}

// Each change of a watched entry records one call for its trigger
// definition, with the input of the triggers whose condition it meets.
func TestEntryChange_RecordsACallForEachWatchedChange(t *testing.T) {
	f := open(t, nil)
	openForRun(t, f, "dev", "10", began, true)
	f.records.SetTriggers(func(_ context.Context, _ *sql.Tx, typ string) ([]elements.Trigger, error) {
		if typ != "issue" {
			return nil, nil
		}
		return []elements.Trigger{{Endpoint: "entries", Name: "merge-ready", ElementType: "issue", Section: "merge-requests", On: elements.AllDone}}, nil
	})
	job := elements.RunAuthor("dev", "development", "publish")
	writes := []struct {
		key   string
		write elements.EntryWrite
	}{
		{"mr-a", elements.EntryWrite{Title: text("mr-a"), Section: text("merge-requests"), State: text("open")}},
		{"mr-b", elements.EntryWrite{Title: text("mr-b"), Section: text("merge-requests"), State: text("open")}},
		{"notes", elements.EntryWrite{Title: text("notes")}},
		{"mr-a", elements.EntryWrite{State: text("done")}},
		{"mr-b", elements.EntryWrite{State: text("failed")}},
	}
	for _, write := range writes {
		if _, err := f.records.PutEntry(t.Context(), "issue", "10", write.key, write.write, job, began); err != nil {
			t.Fatal(err)
		}
	}
	calls, err := f.records.DueCalls(t.Context(), began, 10)
	if err != nil || len(calls) != 4 {
		t.Fatalf("calls = %+v, %v; want one per change of a watched entry", calls, err)
	}
	for _, call := range calls[:3] {
		if len(call.Fired) != 0 {
			t.Fatalf("a change leaving an entry open fired: %s", call.Fired)
		}
	}
	last := calls[3]
	var input elements.TriggerEvent
	if err := json.Unmarshal(last.Fired["merge-ready"], &input); err != nil {
		t.Fatal(err)
	}
	if last.Endpoint != "entries" || last.ElementID != "10" || input.Action != elements.EntryUpdated || input.Entry.Key != "mr-b" ||
		input.Trigger != "merge-ready" || len(input.Entries) != 2 || input.Author != job {
		t.Fatalf("last call = %+v, input %+v", last, input)
	}
	var body map[string]any
	if err := json.Unmarshal(last.Body, &body); err != nil || body["trigger"] != nil || body["action"] != "updated" {
		t.Fatalf("body = %s, %v; want the change without trigger fields", last.Body, err)
	}
	if err := f.records.RetryCall(t.Context(), last.ID, began.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if due, _ := f.records.DueCalls(t.Context(), began, 10); len(due) != 3 {
		t.Fatalf("a call waiting for its next attempt is due: %+v", due)
	}
	due, _ := f.records.DueCalls(t.Context(), began.Add(time.Minute), 10)
	if len(due) != 4 || due[3].Attempts != 1 {
		t.Fatalf("calls due after the retry delay = %+v", due)
	}
	if err := f.records.CallReceived(t.Context(), last.ID); err != nil {
		t.Fatal(err)
	}
	if left, _ := f.records.DueCalls(t.Context(), began.Add(time.Hour), 10); len(left) != 3 {
		t.Fatalf("after one call received: %+v", left)
	}
}

// Each run gives its element the declared entries it never had, from the
// project: an entry deleted or changed since keeps its fate, and a new
// declaration reaches existing elements at their next run.
func TestOpenForRun_GivesTheDeclaredEntriesOnce(t *testing.T) {
	f := open(t, nil)
	title, state, who, detail := "Recette client", "open", "person", "Validate with the client"
	declared := []elementstore.DeclaredEntry{{Key: "recette-client", Write: elements.EntryWrite{Title: &title, State: &state, Who: &who}}}
	f.records.SetDeclaredEntries(func(_ context.Context, _ *sql.Tx, typ string) ([]elementstore.DeclaredEntry, error) {
		if typ != "issue" {
			return nil, nil
		}
		return declared, nil
	})
	openForRun(t, f, "first", "30", began, true)
	entries, err := f.records.Entries(t.Context(), "issue", "30")
	if err != nil || len(entries) != 1 || entries[0].Title != title || !entries[0].AwaitsPerson() || entries[0].UpdatedBy != elements.OrdosAuthor() {
		t.Fatalf("entries after the first run = %+v, %v", entries, err)
	}
	person := elements.PersonAuthor("lea")
	if _, err := f.records.PutEntry(t.Context(), "issue", "30", "recette-client", elements.EntryWrite{Detail: &detail}, person, began.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	changed := "Client acceptance"
	declared[0].Write.Title = &changed
	guide := "Delivery guide"
	declared = append(declared, elementstore.DeclaredEntry{Key: "guide", Write: elements.EntryWrite{Title: &guide}})
	openForRun(t, f, "second", "30", began.Add(time.Hour), true)
	entries, _ = f.records.Entries(t.Context(), "issue", "30")
	if len(entries) != 2 || entries[0].Title != title || entries[0].Detail != detail || entries[1].Key != "guide" {
		t.Fatalf("entries after a changed declaration = %+v", entries)
	}
	if err := f.records.DeleteEntry(t.Context(), "issue", "30", "guide", person, began.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	openForRun(t, f, "third", "30", began.Add(3*time.Hour), true)
	if entries, _ = f.records.Entries(t.Context(), "issue", "30"); len(entries) != 1 {
		t.Fatalf("a deleted declared entry came back: %+v", entries)
	}
	history, err := f.records.EntryHistory(t.Context(), "issue", "30", "recette-client")
	if err != nil || len(history) != 2 || history[1].Action != elements.EntryCreated || history[1].Author != elements.OrdosAuthor() {
		t.Fatalf("history = %+v, %v", history, err)
	}
}

func TestEntryChange_EmptySelectionRemainsAnArray(t *testing.T) {
	f := open(t, nil)
	openForRun(t, f, "dev", "31", began, true)
	f.records.SetTriggers(func(context.Context, *sql.Tx, string) ([]elements.Trigger, error) {
		return []elements.Trigger{{Endpoint: "entries", Name: "changed", Entry: "notes", On: elements.Changed}}, nil
	})
	if _, err := f.records.PutEntry(t.Context(), "issue", "31", "notes", elements.EntryWrite{Title: text("Notes")}, elements.OrdosAuthor(), began); err != nil {
		t.Fatal(err)
	}
	calls, err := f.records.DueCalls(t.Context(), began, 10)
	if err != nil || len(calls) != 1 {
		t.Fatalf("calls = %+v, error = %v", calls, err)
	}
	var input map[string]json.RawMessage
	if err := json.Unmarshal(calls[0].Fired["changed"], &input); err != nil {
		t.Fatal(err)
	}
	if string(input["entries"]) != "[]" {
		t.Fatalf("entries = %s, want []", input["entries"])
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(calls[0].Body, &body); err != nil {
		t.Fatal(err)
	}
	if _, exists := body["entries"]; exists {
		t.Fatal("call body includes trigger-specific entries")
	}
}
