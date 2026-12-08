package main

import (
	"reflect"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/hooks"
)

func TestShowTriggerCall_PreservesTriggerResults(t *testing.T) {
	at := time.Date(2026, 9, 8, 10, 0, 0, 0, time.UTC)
	call := hooks.Received{
		ID: "hook-call", At: at, Endpoint: "/api/v1/hooks/gitlab", Path: "/api/v1/hooks/gitlab/push",
		Headers: map[string]string{"content-type": "application/json"}, Body: []byte(`{}`),
		Triggered: []hooks.Triggered{
			{Trigger: "push", Workflow: "build"},
			{Workflow: "release", Matched: true, Element: hooks.Element{Type: "branch", ID: "main"},
				Step: "deploy", Event: "push", Run: "run", Fault: "input write failed"},
		},
	}
	want := api.TriggerCall{
		ID: "hook-call", At: at, Endpoint: "/api/v1/hooks/gitlab", Path: "/api/v1/hooks/gitlab/push",
		Headers: map[string][]string{"content-type": {"application/json"}}, Body: []byte(`{}`),
		Triggered: []api.TriggerOutcome{
			{Trigger: "push", Workflow: "build"},
			{Workflow: "release", Matched: true, Element: &api.Element{Type: "branch", ID: "main"},
				Step: "deploy", Event: "push", Run: "run", Fault: "input write failed"},
		},
	}
	if got := showTriggerCall(call); !reflect.DeepEqual(got, want) {
		t.Errorf("shown trigger call = %+v, want %+v", got, want)
	}
}

func TestShowTriggerCall_PreservesPayloadFault(t *testing.T) {
	got := showTriggerCall(hooks.Received{Fault: "invalid JSON", Body: []byte(`{`)})
	if got.Fault != "invalid JSON" || string(got.Body) != "{" || got.Triggered == nil || len(got.Triggered) != 0 {
		t.Errorf("shown parsing failure = %+v, want fault, original body and empty trigger array", got)
	}
}
