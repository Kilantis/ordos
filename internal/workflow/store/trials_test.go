//go:build integration

package store_test

import (
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"code.kilantis.com/ordos/internal/workflow"
)

// queuedTrial builds a queued trial told to work on issue/told.
func queuedTrial(id, workflowID, draft, told string) workflow.Run {
	run := queuedRun(id, workflowID, "", 0)
	run.Spec.Element = workflow.Element{Type: workflow.TrialElementType, ID: id}
	run.Spec.Trial = &workflow.Trial{Draft: draft, DraftRevision: 3, LaunchedBy: "lea", Element: workflow.Element{Type: "issue", ID: told}}
	return run
}

func TestStore_TrialsAreListedApart(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	spec := workflowSpec("")
	if err := store.CreateWorkflow(t.Context(), "build", spec); err != nil {
		t.Fatal(err)
	}
	trial := queuedTrial("trial-one", "build", "draft-a", "one")
	for _, run := range []workflow.Run{queuedRun("run-one", "build", "one", 0), trial, queuedTrial("trial-two", "build", "draft-b", "two")} {
		if err := store.CreateRun(t.Context(), run, spec); err != nil {
			t.Fatal(err)
		}
	}
	read, err := store.GetRun(t.Context(), "trial-one")
	if err != nil || read.Spec.Trial == nil || !reflect.DeepEqual(read.Spec.Trial, trial.Spec.Trial) || read.Spec.Subject() != trial.Spec.Trial.Element {
		t.Fatalf("trial = %+v, %v", read.Spec, err)
	}
	one := &workflow.Element{Type: "issue", ID: "one"}
	for name, tc := range map[string]struct {
		query workflow.RunQuery
		want  []string
	}{
		"runs":         {workflow.RunQuery{}, []string{"run-one"}},
		"element":      {workflow.RunQuery{Element: one}, []string{"run-one"}},
		"trials":       {workflow.RunQuery{Kind: workflow.TrialRuns}, []string{"trial-one", "trial-two"}},
		"told element": {workflow.RunQuery{Kind: workflow.TrialRuns, Element: one}, []string{"trial-one"}},
		"draft":        {workflow.RunQuery{Kind: workflow.TrialRuns, Draft: "draft-b"}, []string{"trial-two"}},
		"text":         {workflow.RunQuery{Kind: workflow.TrialRuns, Text: "issue/one"}, []string{"trial-one"}},
		"sorted":       {workflow.RunQuery{Kind: workflow.TrialRuns, Sort: "element", Order: "desc"}, []string{"trial-two", "trial-one"}},
		"everything":   {workflow.RunQuery{Kind: workflow.AllRuns}, []string{"run-one", "trial-one", "trial-two"}},
	} {
		tc.query.Limit = 10
		page, err := store.ListRuns(t.Context(), tc.query)
		if err != nil {
			t.Fatal(err)
		}
		got := []string{}
		for _, run := range page.Items {
			got = append(got, run.ID)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

func TestStore_TrialsIgnoreThePublishedWorkflow(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	spec := workflowSpec("")
	spec.MaxConcurrentRuns = 1
	if err := store.CreateWorkflow(t.Context(), "build", spec); err != nil {
		t.Fatal(err)
	}
	tried := workflowSpec("")
	for _, run := range []workflow.Run{queuedTrial("first", "build", "draft", "one"), queuedTrial("second", "build", "draft", "one"), queuedTrial("unpublished", "later", "draft", "one")} {
		if err := store.CreateRun(t.Context(), run, tried); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.StartRun(t.Context(), "first", began); err != nil {
		t.Fatal(err)
	}
	// A trial takes none of the runs the workflow may have.
	if err := store.CreateRun(t.Context(), queuedRun("run", "build", "one", 0), spec); err != nil {
		t.Fatal(err)
	}
	if err := store.StartRun(t.Context(), "run", began); err != nil {
		t.Fatalf("a trial counts as a run of the workflow: %v", err)
	}
	if err := store.SetWorkflowPaused(t.Context(), "build", true, began); err != nil {
		t.Fatal(err)
	}
	startable, err := store.ListStartableRuns(t.Context(), began, 10)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, run := range startable {
		ids = append(ids, run.ID)
	}
	if !slices.Equal(ids, []string{"second", "unpublished"}) {
		t.Errorf("startable %v", ids)
	}
	for _, id := range ids {
		if err := store.StartRun(t.Context(), id, began); err != nil {
			t.Errorf("starting %s: %v", id, err)
		}
	}
	if err := store.EndRun(t.Context(), "run", workflow.RunSucceeded, workflow.Result{}, began); err != nil {
		t.Fatal(err)
	}
	definition, err := store.GetWorkflow(t.Context(), "build")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteWorkflow(t.Context(), "build", definition.Revision); err != nil {
		t.Errorf("an unfinished trial keeps the published workflow: %v", err)
	}
	if captured, err := store.GetRunWorkflow(t.Context(), "first"); err != nil || captured.Status.Paused || len(captured.Spec.Steps) != 1 {
		t.Errorf("the trial's workflow = %+v, %v", captured, err)
	}
}

func TestTrialElementCursorUsesTheDisplayedElement(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	for _, run := range []workflow.Run{queuedTrial("first", "build", "draft", "b"), queuedTrial("second", "build", "draft", "a")} {
		if err := store.CreateRun(t.Context(), run, workflowSpec("")); err != nil {
			t.Fatal(err)
		}
	}
	for _, kind := range []workflow.RunKind{workflow.AllRuns, workflow.TrialRuns} {
		q := workflow.RunQuery{Kind: kind, Limit: 1, Sort: "element", Text: "issue"}
		for _, want := range []string{"second", "first"} {
			page, err := store.ListRuns(t.Context(), q)
			if err != nil || len(page.Items) != 1 || page.Items[0].ID != want {
				t.Fatalf("%s: want %s, got %+v, %v", kind, want, page, err)
			}
			q.Cursor = page.Next
		}
		if q.Cursor != "" {
			t.Errorf("unexpected next page for %s", kind)
		}
	}
}
