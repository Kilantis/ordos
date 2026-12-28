package main

import (
	"encoding/json"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/hooks"
	"code.kilantis.com/ordos/internal/workflow"
)

func TestExpandedDefinitionsSizeCountsEscapedPromptText(t *testing.T) {
	for _, target := range []string{"command", "context", "file", "variable"} {
		t.Run(target, func(t *testing.T) {
			prompt := definitions.Prompt{{Name: "instructions"}}
			job := api.WorkflowJob{Commands: []definitions.Command{{Agent: new("agent"), Input: "stdin", Prompt: definitions.Text("Review.")}}}
			spec := api.WorkflowSpec{Steps: make([]api.WorkflowStep, 50)}
			defs := api.Definitions{Prompts: map[string]string{"instructions": strings.Repeat("<", 64<<10)}}
			switch target {
			case "variable":
				defs.Variables = map[string]definitions.Variable{"choice": definitions.Plain("instructions")}
				job.Commands[0].Prompt = definitions.Prompt{{Variable: "choice"}}
			case "command":
				job.Commands[0].Prompt = prompt
			case "context":
				defs.Context = prompt
			case "file":
				job.Files = map[string]api.WorkflowFile{"instructions.md": {Prompt: prompt}}
			}
			spec.Jobs = map[string]api.WorkflowJob{"review": job}
			for i := range spec.Steps {
				spec.Steps[i].Jobs = []string{"review"}
			}
			defs.Workflows = map[string]api.WorkflowSpec{"review": spec}
			resolved := workflowSpec(spec, defs)
			storedBytes := 0
			for _, step := range resolved.Steps {
				encoded, err := json.Marshal(step.Jobs[0])
				if err != nil {
					t.Fatal(err)
				}
				storedBytes += len(encoded)
			}
			if storedBytes <= 16<<20 {
				t.Fatalf("fixture stores %d bytes, want more than 16 MiB", storedBytes)
			}
			if err := checkExpandedDefinitionsSize(defs); err == nil {
				t.Fatalf("accepted %d bytes of resolved jobs", storedBytes)
			}
			spec.Steps = spec.Steps[:1]
			defs.Workflows["review"] = spec
			if err := checkExpandedDefinitionsSize(defs); err != nil {
				t.Fatalf("one use below the limit was refused: %v", err)
			}
		})
	}
}

func oneHookEndpoint() map[string]definitions.HookEndpoint {
	return map[string]definitions.HookEndpoint{"gitlab": {ID: "gitlab", Definition: definitions.EndpointDeclaration{
		Path: "/api/v1/hooks/gitlab", Triggers: map[string]hooks.Trigger{"push": {When: "true", Identifier: `"repo/1"`, Event: "updated"}},
	}}}
}

func refusedField(faults []definitions.Fault, field string) bool {
	for _, fault := range faults {
		if fault.Field == field {
			return true
		}
	}
	return false
}

func TestCheckTriggerSubscriptions_UnknownEndpoint(t *testing.T) {
	var faults definitions.Refusal
	workflows := map[string]workflow.Spec[definitions.Job]{"build": {
		Steps:    []workflow.Step[definitions.Job]{{Name: "compile"}},
		Triggers: []workflow.TriggerSubscription{{Endpoint: "missing", Trigger: "push"}},
	}}
	checkTriggerSubscriptions(&faults, workflows, oneHookEndpoint())
	if !refusedField(faults.Faults, "workflows.build.triggers[0].endpoint") {
		t.Fatalf("faults = %+v, want an endpoint fault", faults.Faults)
	}
}

func TestCheckTriggerSubscriptions_UnknownTrigger(t *testing.T) {
	var faults definitions.Refusal
	workflows := map[string]workflow.Spec[definitions.Job]{"build": {
		Steps:    []workflow.Step[definitions.Job]{{Name: "compile"}},
		Triggers: []workflow.TriggerSubscription{{Endpoint: "gitlab", Trigger: "missing"}},
	}}
	checkTriggerSubscriptions(&faults, workflows, oneHookEndpoint())
	if !refusedField(faults.Faults, "workflows.build.triggers[0].trigger") {
		t.Fatalf("faults = %+v, want a trigger fault", faults.Faults)
	}
}

func TestCheckTriggerSubscriptions_UnknownStep(t *testing.T) {
	var faults definitions.Refusal
	workflows := map[string]workflow.Spec[definitions.Job]{"build": {
		Steps:    []workflow.Step[definitions.Job]{{Name: "compile"}},
		Triggers: []workflow.TriggerSubscription{{Endpoint: "gitlab", Trigger: "push", Step: "missing"}},
	}}
	checkTriggerSubscriptions(&faults, workflows, oneHookEndpoint())
	if !refusedField(faults.Faults, "workflows.build.triggers[0].step") {
		t.Fatalf("faults = %+v, want a step fault", faults.Faults)
	}
}

func TestCheckTriggerSubscriptions_StartingStepWithAggregatedEvent(t *testing.T) {
	// An aggregating workflow only gathers events at its default entry point.
	var faults definitions.Refusal
	workflows := map[string]workflow.Spec[definitions.Job]{"build": {
		Aggregate: true,
		Steps:     []workflow.Step[definitions.Job]{{Name: "compile"}},
		Triggers:  []workflow.TriggerSubscription{{Endpoint: "gitlab", Trigger: "push", Step: "compile"}},
	}}
	checkTriggerSubscriptions(&faults, workflows, oneHookEndpoint())
	if !refusedField(faults.Faults, "workflows.build.triggers[0].step") {
		t.Fatalf("faults = %+v, want a step fault", faults.Faults)
	}
}

func TestCheckTriggerSubscriptions_StartingStepWithoutAggregation(t *testing.T) {
	// A step and event can coexist when the workflow does not gather events.
	var faults definitions.Refusal
	workflows := map[string]workflow.Spec[definitions.Job]{"build": {
		Steps:    []workflow.Step[definitions.Job]{{Name: "compile"}},
		Triggers: []workflow.TriggerSubscription{{Endpoint: "gitlab", Trigger: "push", Step: "compile"}},
	}}
	checkTriggerSubscriptions(&faults, workflows, oneHookEndpoint())
	if len(faults.Faults) != 0 {
		t.Fatalf("faults = %+v, want none", faults.Faults)
	}
}

func TestCheckTriggerSubscriptions_DuplicateSubscription(t *testing.T) {
	var faults definitions.Refusal
	workflows := map[string]workflow.Spec[definitions.Job]{"build": {
		Steps: []workflow.Step[definitions.Job]{{Name: "compile"}},
		Triggers: []workflow.TriggerSubscription{
			{Endpoint: "gitlab", Trigger: "push"},
			{Endpoint: "gitlab", Trigger: "push"},
		},
	}}
	checkTriggerSubscriptions(&faults, workflows, oneHookEndpoint())
	if !refusedField(faults.Faults, "workflows.build.triggers[1]") {
		t.Fatalf("faults = %+v, want a duplicate-subscription fault", faults.Faults)
	}
}
