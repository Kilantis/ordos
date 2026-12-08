//go:build integration

package store_test

import (
	"path/filepath"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/workflow"
)

func TestStore_PaginationEndsOnFullPage(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	spec := workflowSpec("")
	for _, id := range []string{"one", "two"} {
		if err := store.CreateWorkflow(t.Context(), id, spec); err != nil {
			t.Fatal(err)
		}
		if err := store.CreateRun(t.Context(), queuedRun(id, id, id, 0), spec); err != nil {
			t.Fatal(err)
		}
		if err := store.AppendHistory(t.Context(), "one", workflow.HistoryEntry{At: began, Kind: workflow.HistoryRunCreated, Detail: id}); err != nil {
			t.Fatal(err)
		}
	}
	// Each query has exactly two matches. The first page continues; the second
	// must not offer an empty third page. Larger pages finish in one request.
	for _, limit := range []int{1, 2, 3} {
		for _, kind := range []string{"workflows", "runs", "history"} {
			cursor, count := "", 0
			for pageNumber := 0; ; pageNumber++ {
				if pageNumber > 2 {
					t.Fatalf("%s: pagination did not end", kind)
				}
				var size int
				var next string
				var err error
				switch kind {
				case "workflows":
					page, e := store.ListWorkflows(t.Context(), workflow.WorkflowQuery{Limit: limit, Cursor: cursor})
					size, next, err = len(page.Items), page.Next, e
				case "runs":
					page, e := store.ListRuns(t.Context(), workflow.RunQuery{Limit: limit, Cursor: cursor})
					size, next, err = len(page.Items), page.Next, e
				case "history":
					page, e := store.ListHistory(t.Context(), "one", workflow.HistoryQuery{Limit: limit, Cursor: cursor})
					size, next, err = len(page.Items), page.Next, e
				}
				if err != nil {
					t.Fatal(err)
				}
				count += size
				if size == 0 || size > limit || (next != "") != (count < 2) {
					t.Fatalf("%s limit %d: size=%d total=%d next=%q", kind, limit, size, count, next)
				}
				if next == "" {
					break
				}
				cursor = next
			}
			if count != 2 {
				t.Fatalf("%s: got %d results", kind, count)
			}
		}
	}
}

func TestStore_NewestRunsCursorSurvivesInsertion(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	spec := workflowSpec("")
	if err := store.CreateWorkflow(t.Context(), "build", spec); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"oldest", "middle", "newest"} {
		if err := store.CreateRun(t.Context(), queuedRun(id, "build", id, 0), spec); err != nil {
			t.Fatal(err)
		}
	}
	q := workflow.RunQuery{WorkflowID: "build", States: []workflow.RunState{workflow.RunQueued}, NewestFirst: true, Limit: 1}
	first, err := store.ListRuns(t.Context(), q)
	if err != nil || len(first.Items) != 1 || first.Items[0].ID != "newest" || first.Next == "" {
		t.Fatalf("first: %+v, %v", first, err)
	}
	if err := store.CreateRun(t.Context(), queuedRun("inserted", "build", "inserted", 0), spec); err != nil {
		t.Fatal(err)
	}
	// Remove a match before the cursor; neither insertion nor filtering out that
	// row may shift the next page. All timestamps are equal in this fixture.
	if err := store.EndRun(t.Context(), "newest", workflow.RunSucceeded, workflow.Result{}, began); err != nil {
		t.Fatal(err)
	}
	q.Cursor = first.Next
	for _, want := range []string{"middle", "oldest"} {
		page, err := store.ListRuns(t.Context(), q)
		if err != nil || len(page.Items) != 1 || page.Items[0].ID != want || (page.Next != "") != (want == "middle") {
			t.Fatalf("want %s: %+v, %v", want, page, err)
		}
		q.Cursor = page.Next
	}
}

func TestStore_ListRunsSelectsEndTime(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	spec := workflowSpec("")
	if err := store.CreateWorkflow(t.Context(), "build", spec); err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{"before", "inside", "after", "unfinished"} {
		if err := store.CreateRun(t.Context(), queuedRun(id, "build", id, 0), spec); err != nil {
			t.Fatal(err)
		}
		if id == "unfinished" {
			continue
		}
		if err := store.EndRun(t.Context(), id, workflow.RunSucceeded, workflow.Result{}, began.Add(time.Duration(i)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	page, err := store.ListRuns(t.Context(), workflow.RunQuery{EndedFrom: began.Add(time.Hour), EndedTo: began.Add(2 * time.Hour), Limit: 10})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != "inside" {
		t.Fatalf("ended in the hour: %+v, %v", page.Items, err)
	}
}
