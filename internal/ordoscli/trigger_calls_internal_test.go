package ordoscli

import (
	"testing"

	"code.kilantis.com/ordos/internal/api"
)

func TestTriggerCallSummary_ReportsRunAndFailure(t *testing.T) {
	call := api.TriggerCall{Triggered: []api.TriggerOutcome{
		{Workflow: "build", Matched: true, Element: &api.Element{Type: "branch", ID: "main"}, Run: "r-1", Fault: "input write failed"},
		{Trigger: "release", Matched: false},
		{Trigger: "push", Matched: true, Element: &api.Element{Type: "branch", ID: "main"}},
	}}
	want := "build branch/main: r-1, input write failed; release: not matched; push branch/main: matched"
	if got := triggerCallSummary(call); got != want {
		t.Errorf("summary = %q, want %q", got, want)
	}
}

func TestTriggerCallSummary_PayloadFault(t *testing.T) {
	if got := triggerCallSummary(api.TriggerCall{Fault: "invalid JSON"}); got != "invalid JSON" {
		t.Errorf("summary = %q, want payload fault", got)
	}
}
