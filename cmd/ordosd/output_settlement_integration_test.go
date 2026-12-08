//go:build integration

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

func outputLauncher(t *testing.T) (*launcher, *db.Database) {
	t.Helper()
	l, database := recoveryLauncher(t)
	definition, err := l.engine.GetRunWorkflow(t.Context(), "run")
	if err != nil {
		t.Fatal(err)
	}
	definition.Spec.Steps[0].Jobs[0].SetsOutput = true
	definition.Spec.Steps[0].Jobs[0].Spec.Access.Write.Objects = []objects.Scope{objects.Output}
	encoded, err := json.Marshal(definition.Spec)
	if err != nil {
		t.Fatal(err)
	}
	jobSpec, err := json.Marshal(definition.Spec.Steps[0].Jobs[0].Spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Write(t.Context(), func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(t.Context(), "UPDATE ordos_job_runs SET spec=? WHERE id='attempt'", string(jobSpec)); err != nil {
			return err
		}
		_, err := tx.ExecContext(t.Context(), "UPDATE ordos_workflow_runs SET workflow_spec=? WHERE id='run'", string(encoded))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.objects.Put(t.Context(), objects.Address{Namespace: "output/attempt", Key: "proof.txt"}, objects.Object{Kind: objects.File, Mode: 0o644}, strings.NewReader("output"), 6, objects.Condition{}); err != nil {
		t.Fatal(err)
	}
	return l, database
}

type cancelBeforeCompletion struct {
	workflow.Store[definitions.Job]
}

func (s cancelBeforeCompletion) UpdateJobRun(ctx context.Context, id string, expected workflow.JobRunState, update workflow.JobRunUpdate) error {
	if update.State != nil && *update.State == workflow.JobRunSucceeded {
		state, at := workflow.JobRunCancelled, time.Now()
		if err := s.Store.UpdateJobRun(ctx, id, expected, workflow.JobRunUpdate{State: &state, StateSince: &at, EndedAt: &at}); err != nil {
			return err
		}
	}
	return s.Store.UpdateJobRun(ctx, id, expected, update)
}

func TestOutput_LosingCompletionDoesNotPublishItsReference(t *testing.T) {
	l, database := outputLauncher(t)
	runs, err := workflowstore.New[definitions.Job](database, workflowTablePrefix, workflow.QueuePolicy{})
	if err != nil {
		t.Fatal(err)
	}
	l.engine = workflow.New[definitions.Job](nil, cancelBeforeCompletion{Store: runs}, workflow.Config{})
	if !l.settle("attempt", workflow.JobRunSucceeded, workflow.Failure{}, "") {
		t.Fatal("concurrent terminal result was not recognized")
	}
	attempt, err := l.engine.GetJobRun(t.Context(), "attempt")
	if err != nil || attempt.Status.State != workflow.JobRunCancelled || attempt.Status.Result.OutputKey != "" {
		t.Fatalf("losing completion published output: %+v %v", attempt.Status, err)
	}
}

func TestOutput_SavedResultKeepsImmutableBytes(t *testing.T) {
	l, database := outputLauncher(t)
	recoverySQL(t, database, `CREATE TRIGGER break_progression AFTER UPDATE OF state ON ordos_job_runs
WHEN NEW.state='succeeded' BEGIN UPDATE ordos_workflow_runs SET step='missing' WHERE id='run'; END`)
	if l.settle("attempt", workflow.JobRunSucceeded, workflow.Failure{}, "") {
		t.Fatal("expected progression failure after saving result")
	}
	attempt, err := l.engine.GetJobRun(t.Context(), "attempt")
	if err != nil || attempt.Status.Result.OutputKey == "" {
		t.Fatalf("saved result missing: %+v %v", attempt.Status, err)
	}
	// Even a previously authorized upload cannot change output after settlement starts.
	if _, err := l.objects.Put(t.Context(), objects.Address{Namespace: "output/attempt", Key: "proof.txt"}, objects.Object{Kind: objects.File, Mode: 0o644}, strings.NewReader("later"), 5, objects.Condition{Force: true}); !errors.Is(err, objects.ErrReadOnly) {
		t.Fatal(err)
	}
	content, _, err := l.objects.Open(t.Context(), objects.Address{Namespace: attempt.Status.Result.OutputKey, Key: "proof.txt"}, "", objects.Range{Length: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer content.Close()
	got, err := io.ReadAll(content)
	if err != nil || string(got) != "output" {
		t.Fatalf("snapshot changed: %q %v", got, err)
	}
	if err := l.objects.Snapshot(t.Context(), "output/retry", "input/retry"); err != nil {
		t.Fatal(err)
	}
	retry, err := l.objects.List(t.Context(), "input/retry", objects.ListOptions{Limit: 10})
	if err != nil || len(retry.Items) != 0 {
		t.Fatalf("retry inherited old output: %+v %v", retry, err)
	}
}
