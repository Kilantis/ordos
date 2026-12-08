//go:build integration

package store_test

import (
	"errors"
	"path/filepath"
	"testing"

	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

func TestStore_RunLimitsCountStartedRunsAndFilterBeforePagination(t *testing.T) {
	for _, scope := range []string{"workflow", "group"} {
		t.Run(scope, func(t *testing.T) {
			store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
			spec := workflowSpec("shared")
			if scope == "workflow" {
				spec.MaxConcurrentRuns = 1
			} else {
				spec.MaxConcurrentGroupRuns = 1
			}
			for _, id := range []string{"build", "audit"} {
				if err := store.CreateWorkflow(t.Context(), id, spec); err != nil {
					t.Fatal(err)
				}
			}
			free := workflowSpec("independent")
			if err := store.CreateWorkflow(t.Context(), "free", free); err != nil {
				t.Fatal(err)
			}
			blockedWorkflow := "build"
			if scope == "group" {
				blockedWorkflow = "audit"
			}
			for _, item := range []struct{ id, workflow string }{{"paused-before-start", "build"}, {"active", "build"}, {"blocked", blockedWorkflow}, {"eligible", "free"}} {
				definition := spec
				if item.workflow == "free" {
					definition = free
				}
				if err := store.CreateRun(t.Context(), queuedRun(item.id, item.workflow, item.id, 0), definition); err != nil {
					t.Fatal(err)
				}
			}
			if err := store.ChangeRunState(t.Context(), "paused-before-start", workflow.RunQueued, workflow.RunPaused, began); err != nil {
				t.Fatal(err)
			}
			if err := store.StartRun(t.Context(), "active", began); err != nil {
				t.Fatalf("queued paused run consumed capacity: %v", err)
			}
			for _, state := range []workflow.RunState{workflow.RunRunning, workflow.RunPaused} {
				if state == workflow.RunPaused {
					if err := store.ChangeRunState(t.Context(), "active", workflow.RunRunning, state, began); err != nil {
						t.Fatal(err)
					}
				}
				if err := store.StartRun(t.Context(), "blocked", began); !errors.Is(err, workflow.ErrRunLimitReached) {
					t.Fatalf("start while holder %s: %v", state, err)
				}
				page, err := store.ListStartableRuns(t.Context(), began, 1)
				if err != nil || len(page) != 1 || page[0].ID != "eligible" {
					t.Fatalf("limit applied after pagination: %+v, %v", page, err)
				}
			}
			if err := store.EndRun(t.Context(), "active", workflow.RunSucceeded, workflow.Result{}, began); err != nil {
				t.Fatal(err)
			}
			page, err := store.ListStartableRuns(t.Context(), began, 1)
			if err != nil || len(page) != 1 || page[0].ID != "blocked" {
				t.Fatalf("finished run retained capacity: %+v, %v", page, err)
			}
			if err := store.StartRun(t.Context(), "blocked", began); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestStore_RunLimitSerializesStartsAcrossDatabaseHandles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordos.db")
	first, second := openStore(t, path), openStore(t, path)
	spec := workflowSpec("shared")
	spec.MaxConcurrentRuns = 1
	if err := first.CreateWorkflow(t.Context(), "build", spec); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"first", "second"} {
		if err := first.CreateRun(t.Context(), queuedRun(id, "build", id, 0), spec); err != nil {
			t.Fatal(err)
		}
	}
	start, results := make(chan struct{}), make(chan error, 2)
	for index, store := range []*workflowstore.Store[job]{first, second} {
		go func() { <-start; results <- store.StartRun(t.Context(), []string{"first", "second"}[index], began) }()
	}
	close(start)
	successes, refused := 0, 0
	for range 2 {
		err := <-results
		if err == nil {
			successes++
		} else if errors.Is(err, workflow.ErrRunLimitReached) {
			refused++
		} else {
			t.Fatalf("start: %v", err)
		}
	}
	if successes != 1 || refused != 1 {
		t.Fatalf("successes=%d refused=%d", successes, refused)
	}
	page, err := first.ListRuns(t.Context(), workflow.RunQuery{States: []workflow.RunState{workflow.RunRunning}, Limit: 10})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("running after concurrent starts: %+v, %v", page, err)
	}
}

func TestStore_RunLimitUsesCurrentDefinitionWithoutStoppingExistingRuns(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	spec := workflowSpec("shared")
	spec.MaxConcurrentRuns = 3
	if err := store.CreateWorkflow(t.Context(), "build", spec); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"first", "second", "queued"} {
		if err := store.CreateRun(t.Context(), queuedRun(id, "build", id, 0), spec); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"first", "second"} {
		if err := store.StartRun(t.Context(), id, began); err != nil {
			t.Fatal(err)
		}
	}
	spec.MaxConcurrentRuns = 1
	if err := store.UpdateWorkflow(t.Context(), "build", 1, spec); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"first", "second"} {
		run, err := store.GetRun(t.Context(), id)
		if err != nil || run.Status.State != workflow.RunRunning {
			t.Fatalf("lowering limit stopped %s: %+v, %v", id, run, err)
		}
		if err := store.StartRun(t.Context(), "queued", began); !errors.Is(err, workflow.ErrRunLimitReached) {
			t.Fatalf("lower current cap ignored: %v", err)
		}
		page, err := store.ListStartableRuns(t.Context(), began, 10)
		if err != nil || len(page) != 0 {
			t.Fatalf("lower current cap ignored in queue: %+v, %v", page, err)
		}
		if err := store.EndRun(t.Context(), id, workflow.RunSucceeded, workflow.Result{}, began); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.StartRun(t.Context(), "queued", began); err != nil {
		t.Fatal(err)
	}
}

func TestStore_GroupRunLimitCountsCapturedGroups(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	spec := workflowSpec("shared")
	spec.MaxConcurrentGroupRuns = 1
	for _, id := range []string{"build", "audit"} {
		if err := store.CreateWorkflow(t.Context(), id, spec); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.CreateRun(t.Context(), queuedRun("active", "build", "one", 0), spec); err != nil {
		t.Fatal(err)
	}
	if err := store.StartRun(t.Context(), "active", began); err != nil {
		t.Fatal(err)
	}
	// Changing the published group does not move the already running instance.
	changed := spec
	changed.ConcurrencyGroup = "elsewhere"
	if err := store.UpdateWorkflow(t.Context(), "build", 1, changed); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateRun(t.Context(), queuedRun("blocked", "audit", "two", 0), spec); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateRun(t.Context(), queuedRun("independent", "build", "three", 0), changed); err != nil {
		t.Fatal(err)
	}
	if err := store.StartRun(t.Context(), "blocked", began); !errors.Is(err, workflow.ErrRunLimitReached) {
		t.Fatalf("old captured group lost its running instance: %v", err)
	}
	page, err := store.ListStartableRuns(t.Context(), began, 1)
	if err != nil || len(page) != 1 || page[0].ID != "independent" {
		t.Fatalf("captured group count differs in queue: %+v, %v", page, err)
	}
	if err := store.StartRun(t.Context(), "independent", began); err != nil {
		t.Fatalf("running instance incorrectly moved into new group: %v", err)
	}
}

func TestStore_GroupRunLimitRejectsInconsistentPublication(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	spec := workflowSpec("shared")
	spec.MaxConcurrentGroupRuns = 2
	for _, id := range []string{"build", "audit"} {
		if err := store.CreateWorkflow(t.Context(), id, spec); err != nil {
			t.Fatal(err)
		}
	}
	spec.MaxConcurrentGroupRuns = 3
	var refusal *workflow.Refusal
	if err := store.UpdateWorkflow(t.Context(), "build", 1, spec); !errors.As(err, &refusal) {
		t.Fatalf("inconsistent group limit accepted: %v", err)
	}
	stored, err := store.GetWorkflow(t.Context(), "build")
	if err != nil || stored.Revision != 1 || stored.Spec.MaxConcurrentGroupRuns != 2 {
		t.Fatalf("rejected publication changed the workflow: %+v, %v", stored, err)
	}
}
