//go:build integration

package workflow_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/db"
	_ "code.kilantis.com/ordos/internal/db/driver"
	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

func TestCreateRun_PersistsResolvedPriority(t *testing.T) {
	database, err := db.Memory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	name, schema, err := workflowstore.Schema("test_")
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(t.Context(), name, schema); err != nil {
		t.Fatal(err)
	}
	store, err := workflowstore.New[string](database, "test_", workflow.QueuePolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateWorkflow(t.Context(), "build", workflow.Spec[string]{
		Priority: 5,
		Steps:    []workflow.Step[string]{{Name: "compile"}},
	}); err != nil {
		t.Fatal(err)
	}
	engine := workflow.New[string](nil, store, workflow.Config{})
	zero, explicit := 0, 3
	for _, test := range []struct {
		name     string
		priority *int
		want     int
	}{
		{name: "omitted", want: 5},
		{name: "zero", priority: &zero, want: 0},
		{name: "explicit", priority: &explicit, want: 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			run, err := engine.CreateRun(t.Context(), workflow.RunRequest{
				WorkflowID: "build",
				Element:    workflow.Element{Type: "branch", ID: "main"},
				Priority:   test.priority,
			})
			if err != nil {
				t.Fatal(err)
			}
			stored, err := store.GetRun(t.Context(), run.ID)
			if err != nil {
				t.Fatal(err)
			}
			if stored.Spec.Priority != test.want {
				t.Errorf("stored priority = %d, want %d", stored.Spec.Priority, test.want)
			}
		})
	}
}

// completingStore finishes the run between the engine's read and state write.
// All reads and writes use the real SQLite repository.
type completingStore struct {
	workflow.Store[string]
	at     time.Time
	result workflow.Result
}

func (s completingStore) ChangeRunState(ctx context.Context, id string, expected, next workflow.RunState, at time.Time) error {
	if err := s.Store.EndRun(ctx, id, workflow.RunSucceeded, s.result, s.at); err != nil {
		return err
	}
	return s.Store.ChangeRunState(ctx, id, expected, next, at)
}

func TestRunState_CompletionWinsOverOperatorChange(t *testing.T) {
	for _, operation := range []string{"pause", "resume"} {
		t.Run(operation, func(t *testing.T) {
			database, err := db.Memory(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = database.Close() })
			name, schema, err := workflowstore.Schema("test_")
			if err != nil {
				t.Fatal(err)
			}
			if err := database.Migrate(t.Context(), name, schema); err != nil {
				t.Fatal(err)
			}
			store, err := workflowstore.New[string](database, "test_", workflow.QueuePolicy{})
			if err != nil {
				t.Fatal(err)
			}
			if err := store.CreateWorkflow(t.Context(), "build", workflow.Spec[string]{ConcurrencyGroup: "ci"}); err != nil {
				t.Fatal(err)
			}
			at := time.Date(2026, 9, 7, 10, 0, 0, 0, time.UTC)
			run := workflow.Run{
				ID:     "run",
				Spec:   workflow.RunSpec{WorkflowID: "build", Element: workflow.Element{Type: "branch", ID: "main"}},
				Status: workflow.RunStatus{State: workflow.RunQueued, CreationTime: at},
			}
			if err := store.CreateRun(t.Context(), run, workflow.Spec[string]{ConcurrencyGroup: "ci"}); err != nil {
				t.Fatal(err)
			}
			if err := store.StartRun(t.Context(), run.ID, at); err != nil {
				t.Fatal(err)
			}
			if operation == "resume" {
				if err := store.ChangeRunState(t.Context(), run.ID, workflow.RunRunning, workflow.RunPaused, at); err != nil {
					t.Fatal(err)
				}
			}
			result := workflow.Result{Detail: "completed before the operator write"}
			endedAt := at.Add(time.Minute)
			engine := workflow.New[string](nil, completingStore{Store: store, at: endedAt, result: result}, workflow.Config{})
			if operation == "pause" {
				err = engine.PauseRun(t.Context(), run.ID)
			} else {
				err = engine.ResumeRun(t.Context(), run.ID)
			}
			if !errors.Is(err, workflow.ErrRunMoved) {
				t.Fatalf("%s after concurrent completion: got %v, want ErrRunMoved", operation, err)
			}
			stored, err := store.GetRun(t.Context(), run.ID)
			if err != nil {
				t.Fatal(err)
			}
			if stored.Status.State != workflow.RunSucceeded || stored.Status.Result != result || !stored.Status.EndTime.Equal(endedAt) {
				t.Fatalf("operator change altered the completed run: %+v", stored.Status)
			}
			history, err := store.ListHistory(t.Context(), run.ID, workflow.HistoryQuery{Limit: 10})
			if err != nil {
				t.Fatal(err)
			}
			if len(history.Items) != 0 {
				t.Fatalf("rejected operator change added history: %+v", history.Items)
			}
		})
	}
}
