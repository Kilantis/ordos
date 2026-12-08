//go:build integration

package store_test

import (
	"path/filepath"
	"testing"

	"code.kilantis.com/ordos/internal/workflow"
)

func TestStore_RunKeepsItsDefinitionsVersion(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	if err := store.CreateWorkflow(t.Context(), "build", workflowSpec("ci")); err != nil {
		t.Fatal(err)
	}
	versioned := queuedRun("versioned", "build", "one", 0)
	versioned.Spec.DefinitionsVersion = 4
	unknown := queuedRun("unknown", "build", "two", 0)
	for _, run := range []workflow.Run{versioned, unknown} {
		if err := store.CreateRun(t.Context(), run, workflowSpec("ci")); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[string]int64{"versioned": 4, "unknown": 0} {
		run, err := store.GetRun(t.Context(), id)
		if err != nil || run.Spec.DefinitionsVersion != want {
			t.Fatalf("run %s = %+v, %v; want definitions version %d", id, run.Spec, err, want)
		}
	}
	page, err := store.ListRuns(t.Context(), workflow.RunQuery{WorkflowID: "build", Limit: 10})
	if err != nil || len(page.Items) != 2 || page.Items[0].Spec.DefinitionsVersion != 4 || page.Items[1].Spec.DefinitionsVersion != 0 {
		t.Fatalf("listed runs = %+v, %v", page.Items, err)
	}
}
