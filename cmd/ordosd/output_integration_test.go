//go:build integration

package main

import (
	"database/sql"
	"encoding/json"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

func TestOutput_SettlementFeedsDestinationInputWithoutChangingSource(t *testing.T) {
	for _, produced := range []bool{false, true} {
		t.Run(map[bool]string{false: "missing files", true: "produced files"}[produced], func(t *testing.T) {
			l, database := recoveryLauncher(t)
			runs, err := workflowstore.New[definitions.Job](database, workflowTablePrefix, workflow.QueuePolicy{})
			if err != nil {
				t.Fatal(err)
			}
			if err := runs.CreateWorkflow(t.Context(), "target", workflow.Spec[definitions.Job]{Steps: []workflow.Step[definitions.Job]{{Name: "receive"}}}); err != nil {
				t.Fatal(err)
			}
			definition, err := l.engine.GetRunWorkflow(t.Context(), "run")
			if err != nil {
				t.Fatal(err)
			}
			representation, err := workflowRepresentation(definition)
			if err != nil {
				t.Fatal(err)
			}
			declared := representation.Definition
			definition.Spec = workflowSpec(declared, api.Definitions{})
			job := &definition.Spec.Steps[0].Jobs[0]
			job.Spec.Access.Write.Objects = []objects.Scope{objects.Output}
			definition.Spec.Steps[0].Transitions = []workflow.Transition{{On: "ship", Workflow: "target", Step: "receive", Emits: "built"}}
			encoded, err := json.Marshal(definition.Spec)
			if err != nil {
				t.Fatal(err)
			}
			encodedJob, err := json.Marshal(job.Spec)
			if err != nil {
				t.Fatal(err)
			}
			if err := database.Write(t.Context(), func(tx *sql.Tx) error {
				if _, err := tx.ExecContext(t.Context(), `UPDATE ordos_workflow_runs SET workflow_spec=?, events='[{"Name":"initial","Content":"source input"}]' WHERE id='run'`, string(encoded)); err != nil {
					return err
				}
				_, err := tx.ExecContext(t.Context(), `UPDATE ordos_job_runs SET spec=? WHERE id='attempt'`, string(encodedJob))
				return err
			}); err != nil {
				t.Fatal(err)
			}

			if produced {
				if _, err := l.objects.Put(t.Context(), objects.Address{Namespace: "output/attempt", Key: "file"}, objects.Object{Kind: objects.File, Mode: 0o644}, strings.NewReader("payload"), 7, objects.Condition{}); err != nil {
					t.Fatal(err)
				}
			}

			if err := l.executions.Log("attempt").RecordAction(t.Context(), protocol.Action{Name: "ship", ElementType: "intent", ElementID: "42", Body: "inline value"}); err != nil {
				t.Fatal(err)
			}
			if !l.settle("attempt", workflow.JobRunSucceeded, workflow.Failure{}, "") {
				t.Fatal("settlement deferred")
			}
			attempt, err := l.engine.GetJobRun(t.Context(), "attempt")
			if err != nil {
				t.Fatal(err)
			}
			if (attempt.Status.Result.OutputKey != "") != produced {
				t.Fatalf("result: %+v", attempt.Status.Result)
			}
			page, err := runs.ListRuns(t.Context(), workflow.RunQuery{WorkflowID: "target", Limit: 10})
			if err != nil || len(page.Items) != 1 {
				t.Fatalf("destination: %+v, %v", page, err)
			}
			if got := page.Items[0].Spec.Element; got != (workflow.Element{Type: "intent", ID: "42"}) {
				t.Fatalf("successor element: %+v", got)
			}
			events := page.Items[0].Spec.Events
			if len(events) != 1 || events[0].Name != "built" || events[0].Content != "inline value" || events[0].Key != attempt.Status.Result.OutputKey {
				t.Fatalf("destination input: %+v", events)
			}

			namespace, err := inputNamespace(events, "1", page.Items[0].ID)
			if err != nil {
				t.Fatal(err)
			}
			entries, err := l.objects.List(t.Context(), namespace, objects.ListOptions{Limit: 10})
			if err != nil || (len(entries.Items) == 1) != produced {
				t.Fatalf("destination files: %+v %v", entries, err)
			}
			source, err := l.engine.GetRun(t.Context(), "run")
			if err != nil || len(source.Spec.Events) != 1 || source.Spec.Events[0].Content != "source input" {
				t.Fatalf("source input changed: %+v, %v", source.Spec.Events, err)
			}
		})
	}
}
