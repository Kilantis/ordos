//go:build integration

package store_test

import (
	"path/filepath"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/workflow"
)

func TestStore_RuntimeConfigurationSurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordos.db")
	store := openStore(t, path)
	definition := workflowSpec("ci")
	if err := store.CreateWorkflow(t.Context(), "build", definition); err != nil {
		t.Fatal(err)
	}
	first := queuedRun("first", "build", "one", 0)
	second := queuedRun("second", "build", "two", 1)
	second.Status.CreationTime = first.Status.CreationTime.Add(2 * time.Minute)
	for _, run := range []workflow.Run{first, second} {
		if err := store.CreateRun(t.Context(), run, definition); err != nil {
			t.Fatal(err)
		}
	}
	before, err := store.ListStartableRuns(t.Context(), began, 2)
	if err != nil || len(before) != 2 || before[0].ID != "first" {
		t.Fatalf("initial order=%+v %v", before, err)
	}
	if err := store.SetQueuePolicy(t.Context(), workflow.QueuePolicy{PriorityInterval: 3 * time.Minute}); err != nil {
		t.Fatal(err)
	}
	store = openStore(t, path)
	after, err := store.ListStartableRuns(t.Context(), began, 2)
	if err != nil || len(after) != 2 || after[0].ID != "second" {
		t.Fatalf("changed order=%+v %v", after, err)
	}
	cfg := workflow.Config{MaxConcurrentJobs: 4, StopGracePeriod: workflow.Duration(time.Minute), Limits: workflow.Limits{Creating: workflow.Duration(2 * time.Minute)}}
	if err := store.StartRun(t.Context(), "second", began, cfg); err != nil {
		t.Fatal(err)
	}
	jobRun := attempt("job", "second")
	if err := store.EnterStep(t.Context(), workflow.StepStart[job]{RunID: "second", Step: "compile", At: began, JobRuns: []workflow.JobRun[job]{jobRun}}); err != nil {
		t.Fatal(err)
	}
	if err := store.TakeSlot(t.Context(), "job", 1, began, cfg); err != nil {
		t.Fatal(err)
	}
	store = openStore(t, path)
	runConfig, found, err := store.GetRunConfig(t.Context(), "second")
	if err != nil || !found || runConfig != cfg {
		t.Fatalf("run config=%+v %v %v", runConfig, found, err)
	}
	jobConfig, found, err := store.GetJobRunConfig(t.Context(), "job")
	if err != nil || !found || jobConfig != cfg {
		t.Fatalf("job config=%+v %v %v", jobConfig, found, err)
	}
}
