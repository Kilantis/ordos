package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/workflow"
)

func TestWorkflowTransitionsFlatRoundTrip(t *testing.T) {
	transitions := []api.WorkflowTransition{
		{On: "skip", End: true},
		{On: "again", Step: "compile", LoopLimit: 2},
		{On: "ship", Workflow: "release", Continue: true, Emits: "built"},
		{On: "resume", Workflow: "release", Step: "publish"},
	}
	source := api.WorkflowSpec{Steps: []api.WorkflowStep{{Name: "compile", Transitions: transitions}}}
	resolved := workflowSpec(source, api.Definitions{})
	encoded, err := json.Marshal(resolved)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), `"To":`) {
		t.Fatalf("stored transitions still nest the destination: %s", encoded)
	}
	var stored workflow.Spec[definitions.Job]
	if err := json.Unmarshal(encoded, &stored); err != nil {
		t.Fatal(err)
	}
	representation, err := workflowRepresentation(workflow.Workflow[definitions.Job]{Spec: stored})
	if err != nil {
		t.Fatal(err)
	}
	got := representation.Definition.Steps[0].Transitions
	if !reflect.DeepEqual(got, transitions) {
		t.Fatalf("transitions changed: got %+v, want %+v", got, transitions)
	}
}
