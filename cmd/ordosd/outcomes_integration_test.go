//go:build integration

package main

import (
	"testing"

	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/workflow"
)

func TestOutcome_DistinguishesWorkerFailureFromScriptExit(t *testing.T) {
	failedStatus := 7
	for _, test := range []struct {
		name    string
		outcome *protocol.Outcome
		kind    workflow.FailureKind
		code    int
	}{
		{name: "script", outcome: &protocol.Outcome{Status: &failedStatus}, kind: workflow.FailureExited, code: 7},
		{name: "worker", outcome: &protocol.Outcome{Failed: "artifact extraction failed"}, kind: workflow.FailureWorker, code: 99},
		{name: "missing-outcome", kind: workflow.FailureWorkerLost, code: 99},
	} {
		t.Run(test.name, func(t *testing.T) {
			l, _ := recoveryLauncher(t)
			if test.outcome != nil {
				if err := l.executions.Log("attempt").RecordOutcome(t.Context(), *test.outcome); err != nil {
					t.Fatal(err)
				}
			}
			if !l.endOnOutcome("attempt", 99) {
				t.Fatal("outcome was not persisted")
			}
			attempt, err := l.engine.GetJobRun(t.Context(), "attempt")
			if err != nil {
				t.Fatal(err)
			}
			failure := attempt.Status.Result.Failure
			if attempt.Status.State != workflow.JobRunFailed || failure.Kind != test.kind || failure.ExitCode != test.code {
				t.Fatalf("attempt result = %+v, want %s and exit %d", attempt.Status, test.kind, test.code)
			}
		})
	}
}

func TestOutcome_RecordedResultWinsOverContainerLoss(t *testing.T) {
	for _, code := range []int{0, 7} {
		l, _ := recoveryLauncher(t)
		if err := l.executions.Log("attempt").RecordOutcome(t.Context(), protocol.Outcome{Status: &code}); err != nil {
			t.Fatal(err)
		}
		if !l.endOnRuntimeLoss("attempt", "container disappeared") {
			t.Fatal("outcome not settled")
		}
		attempt, err := l.engine.GetJobRun(t.Context(), "attempt")
		if err != nil {
			t.Fatal(err)
		}
		want := workflow.JobRunSucceeded
		if code != 0 {
			want = workflow.JobRunFailed
		}
		if attempt.Status.State != want || attempt.Status.Result.Failure.Kind.Retryable() {
			t.Fatalf("recorded outcome lost: %+v", attempt.Status)
		}
	}
}

func TestOutcome_ZeroExitWithoutResultIsTechnical(t *testing.T) {
	l, _ := recoveryLauncher(t)
	if !l.endOnOutcome("attempt", 0) {
		t.Fatal("outcome not settled")
	}
	attempt, err := l.engine.GetJobRun(t.Context(), "attempt")
	if err != nil {
		t.Fatal(err)
	}
	if attempt.Status.State != workflow.JobRunFailed || !attempt.Status.Result.Failure.Kind.Retryable() {
		t.Fatalf("missing outcome accepted: %+v", attempt.Status)
	}
}
