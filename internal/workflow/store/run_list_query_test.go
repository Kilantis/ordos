//go:build integration

package store_test

import (
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/workflow"
)

func TestStore_RunSearchAndOrderedPages(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	spec := workflowSpec("")
	for _, id := range []string{"alpha", "beta"} {
		if err := store.CreateWorkflow(t.Context(), id, spec); err != nil {
			t.Fatal(err)
		}
	}
	var runs []workflow.Run
	for i, id := range []string{"r_a", "r%b", "r-c", "r-d"} {
		run := queuedRun(id, []string{"alpha", "beta"}[i%2], []string{"ticket-one", "ticket-two", "ABC_23", "ABC%24"}[i], 0)
		if i == 2 {
			run.Spec.Element.Type = "board"
		}
		run.Status.CreationTime = began.Add([]time.Duration{0, 0, 1, time.Millisecond * 100}[i])
		if err := store.CreateRun(t.Context(), run, spec); err != nil {
			t.Fatal(err)
		}
		if i < 3 {
			state := workflow.RunSucceeded
			if i == 1 {
				state = workflow.RunFailed
			}
			if err := store.EndRun(t.Context(), id, state, workflow.Result{}, began.Add(time.Second)); err != nil {
				t.Fatal(err)
			}
			run.Status.State = state
		}
		runs = append(runs, run)
	}
	for _, tc := range []struct {
		text string
		want []string
	}{
		{"_", []string{"r_a", "r-c"}}, {"%", []string{"r%b", "r-d"}}, {"ALPHA", []string{"r_a", "r-c"}},
		{"BOARD", []string{"r-c"}}, {"r%b", []string{"r%b"}}, {"ticket-TWO", []string{"r%b"}}, {"' OR 1=1", nil},
	} {
		page, err := store.ListRuns(t.Context(), workflow.RunQuery{Text: tc.text, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, run := range page.Items {
			got = append(got, run.ID)
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("search %q=%v, want %v", tc.text, got, tc.want)
		}
	}
	filtered, err := store.ListRuns(t.Context(), workflow.RunQuery{Text: "ABC", Sort: "created", WorkflowID: "alpha", States: []workflow.RunState{workflow.RunSucceeded}, Limit: 10})
	if err != nil || len(filtered.Items) != 1 || filtered.Items[0].ID != "r-c" {
		t.Fatalf("combined filters: %+v %v", filtered, err)
	}
	for _, field := range []string{"created", "workflow", "state", "element"} {
		for _, direction := range []string{"asc", "desc"} {
			t.Run(field+"/"+direction, func(t *testing.T) {
				want := slices.Clone(runs)
				key := func(run workflow.Run) string {
					switch field {
					case "created":
						return run.Status.CreationTime.UTC().Format("2006-01-02T15:04:05.000000000Z")
					case "element":
						return run.Spec.Element.String()
					case "state":
						return string(run.Status.State)
					default:
						return run.Spec.WorkflowID
					}
				}
				sort.Slice(want, func(i, j int) bool {
					a, b := key(want[i]), key(want[j])
					less := a < b
					if a == b {
						less = want[i].ID < want[j].ID
					}
					if direction == "desc" {
						return !less
					}
					return less
				})
				q := workflow.RunQuery{Sort: field, Order: direction, Limit: 1, NewestFirst: true}
				var ids, wanted []string
				for _, run := range want {
					wanted = append(wanted, run.ID)
				}
				for i := 0; i < 6; i++ {
					page, err := store.ListRuns(t.Context(), q)
					if err != nil {
						t.Fatal(err)
					}
					if len(page.Items) != 1 {
						t.Fatalf("page %d: %+v", i, page)
					}
					ids = append(ids, page.Items[0].ID)
					if page.Next == "" {
						break
					}
					if i == 0 {
						changed := q
						changed.Cursor = page.Next
						if direction == "asc" {
							changed.Order = "desc"
						} else {
							changed.Order = "asc"
						}
						if _, err := store.ListRuns(t.Context(), changed); err == nil {
							t.Fatal("accepted cursor from another order")
						}
					}
					q.Cursor = page.Next
				}
				if !reflect.DeepEqual(ids, wanted) {
					t.Fatalf("pages=%v, want %v", ids, wanted)
				}
			})
		}
	}
	for _, q := range []workflow.RunQuery{{Sort: "state; DROP TABLE workflow_runs"}, {Sort: "state", Order: "sideways"}, {Order: "asc"}} {
		q.Limit = 10
		if _, err := store.ListRuns(t.Context(), q); err == nil {
			t.Fatalf("accepted invalid sort %+v", q)
		}
	}
}

func TestStore_SearchRanksElementAndRunBeforeWorkflowAcrossPages(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	spec := workflowSpec("")
	if err := store.CreateWorkflow(t.Context(), "needle", spec); err != nil {
		t.Fatal(err)
	}
	for i, identity := range []struct{ id, element string }{{"older", "needle"}, {"needle-id", "other"}, {"newer", "other"}} {
		run := queuedRun(identity.id, "needle", identity.element, 0)
		run.Status.CreationTime = began.Add(time.Duration(i) * time.Second)
		if err := store.CreateRun(t.Context(), run, spec); err != nil {
			t.Fatal(err)
		}
	}
	q := workflow.RunQuery{Text: "needle", Sort: "created", Order: "desc", Limit: 1}
	var ids []string
	for i := 0; i < 4; i++ {
		page, err := store.ListRuns(t.Context(), q)
		if err != nil {
			t.Fatal(err)
		}
		for _, run := range page.Items {
			ids = append(ids, run.ID)
		}
		if page.Next == "" {
			break
		}
		q.Cursor = page.Next
	}
	if !reflect.DeepEqual(ids, []string{"needle-id", "older", "newer"}) {
		t.Fatalf("ranked pages = %v", ids)
	}
}

func TestStore_PipelineUsesCapturedStepsAndAllVisitEntries(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	spec := workflowSpec("")
	spec.Steps = append(spec.Steps, workflow.Step[job]{Name: "publish"})
	if err := store.CreateWorkflow(t.Context(), "pipeline", spec); err != nil {
		t.Fatal(err)
	}
	first := queuedRun("pipeline-first", "pipeline", "one", 0)
	first.Status.StepEntry = 2
	if err := store.CreateRun(t.Context(), first, spec); err != nil {
		t.Fatal(err)
	}
	spec.Steps = slices.Clone(spec.Steps)
	slices.Reverse(spec.Steps)
	second := queuedRun("pipeline-second", "pipeline", "two", 0)
	if err := store.CreateRun(t.Context(), second, spec); err != nil {
		t.Fatal(err)
	}
	for _, event := range []struct {
		run   string
		kind  workflow.HistoryKind
		step  string
		entry int
	}{
		{first.ID, workflow.HistoryStepEntered, "compile", 3},
		{first.ID, workflow.HistoryStepEntered, "compile", 1},
		{first.ID, workflow.HistoryStepEntered, "compile", 3},
		{first.ID, workflow.HistoryJobRunStarted, "publish", 4},
		{second.ID, workflow.HistoryStepEntered, "compile", 7},
		{second.ID, workflow.HistoryStepEntered, "publish", 5},
	} {
		if err := store.AppendHistory(t.Context(), event.run, workflow.HistoryEntry{
			At: began, Kind: event.kind, Step: event.step, StepEntry: event.entry,
		}); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string][]workflow.RunStep{
		first.ID: {
			{Name: "compile", Visits: 3, Entries: []int{1, 2, 3}},
			{Name: "publish", Entries: []int{}},
		},
		second.ID: {
			{Name: "publish", Visits: 1, Entries: []int{5}},
			{Name: "compile", Visits: 1, Entries: []int{7}},
		},
	}
	page, err := store.ListRuns(t.Context(), workflow.RunQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != len(want) {
		t.Fatalf("page has %d runs, want %d", len(page.Items), len(want))
	}
	for _, run := range page.Items {
		if !reflect.DeepEqual(run.Pipeline, want[run.ID]) {
			t.Errorf("run %s pipeline = %+v, want %+v", run.ID, run.Pipeline, want[run.ID])
		}
		detail, err := store.GetRun(t.Context(), run.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(detail.Pipeline, run.Pipeline) {
			t.Errorf("run %s detail pipeline = %+v; list = %+v", run.ID, detail.Pipeline, run.Pipeline)
		}
	}
}
