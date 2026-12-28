package api_test

import (
	"testing"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
)

func definitionsWith(workflows map[string]api.WorkflowSpec) api.Definitions {
	return api.Definitions{Workflows: workflows, Triggers: map[string]definitions.EndpointDeclaration{}}
}

func steps(names ...string) []api.WorkflowStep {
	list := make([]api.WorkflowStep, len(names))
	for at, name := range names {
		list[at] = api.WorkflowStep{Name: name}
	}
	return list
}

func stepNames(spec api.WorkflowSpec) []string {
	names := make([]string, len(spec.Steps))
	for at, step := range spec.Steps {
		names[at] = step.Name
	}
	return names
}

func TestMergeDefinitions_KeepsChangesOfBothSides(t *testing.T) {
	base := definitionsWith(map[string]api.WorkflowSpec{"build": {Steps: steps("compile")}})
	mine := definitionsWith(map[string]api.WorkflowSpec{"build": {Priority: 5, Steps: steps("compile", "test")}})
	theirs := definitionsWith(map[string]api.WorkflowSpec{"build": {Description: "Builds.", Steps: steps("lint", "compile")}, "deploy": {Steps: steps("ship")}})
	merged, conflicts, err := api.MergeDefinitions(base, mine, theirs)
	if err != nil || len(conflicts) != 0 {
		t.Fatalf("merge: %v, conflicts %+v", err, conflicts)
	}
	build := merged.Workflows["build"]
	if build.Priority != 5 || build.Description != "Builds." || len(merged.Workflows) != 2 {
		t.Fatalf("merged = %+v", merged.Workflows)
	}
	if got := stepNames(build); len(got) != 3 || got[0] != "lint" || got[1] != "compile" || got[2] != "test" {
		t.Fatalf("steps = %q, want lint, compile, test", got)
	}
}

func TestMergeDefinitions_ReportsAValueBothChangedAndTakesTheirs(t *testing.T) {
	base := definitionsWith(map[string]api.WorkflowSpec{"build": {Priority: 1, Steps: steps("compile")}})
	mine := definitionsWith(map[string]api.WorkflowSpec{"build": {Priority: 2, Steps: steps("compile")}})
	theirs := definitionsWith(map[string]api.WorkflowSpec{"build": {Priority: 3, Steps: steps("compile")}})
	merged, conflicts, err := api.MergeDefinitions(base, mine, theirs)
	if err != nil || len(conflicts) != 1 || api.PathKey(conflicts[0].Path) != `["workflows","build","priority"]` {
		t.Fatalf("conflicts = %+v, %v", conflicts, err)
	}
	if merged.Workflows["build"].Priority != 2 {
		t.Fatalf("a conflict keeps the draft's value: %+v", merged.Workflows["build"])
	}
	taken, err := api.TakeTheirs(merged, theirs, conflicts[0])
	if err != nil || taken.Workflows["build"].Priority != 3 {
		t.Fatalf("taken = %+v, %v", taken.Workflows["build"], err)
	}
}

func TestMergeDefinitions_ReportsStepsReorderedDifferently(t *testing.T) {
	base := definitionsWith(map[string]api.WorkflowSpec{"build": {Steps: steps("a", "b", "c")}})
	mine := definitionsWith(map[string]api.WorkflowSpec{"build": {Steps: steps("b", "a", "c")}})
	theirs := definitionsWith(map[string]api.WorkflowSpec{"build": {Steps: steps("a", "c", "b")}})
	merged, conflicts, err := api.MergeDefinitions(base, mine, theirs)
	if err != nil || len(conflicts) != 1 || !conflicts[0].Order {
		t.Fatalf("conflicts = %+v, %v", conflicts, err)
	}
	taken, err := api.TakeTheirs(merged, theirs, conflicts[0])
	if got := stepNames(taken.Workflows["build"]); err != nil || len(got) != 3 || got[0] != "a" || got[1] != "c" || got[2] != "b" {
		t.Fatalf("theirs order = %q, %v", got, err)
	}
}

func TestMergeDefinitions_MergesVariablesByName(t *testing.T) {
	with := func(variables map[string]definitions.Variable) api.Definitions {
		defs := definitionsWith(map[string]api.WorkflowSpec{})
		defs.Variables = variables
		return defs
	}
	base := with(map[string]definitions.Variable{"channel": definitions.Plain("#builds"), "region": definitions.Plain("eu"), "old": definitions.Plain("x")})
	mine := with(map[string]definitions.Variable{"channel": definitions.Plain("#mine"), "region": definitions.Plain("eu"), "old": definitions.Plain("x"), "added": definitions.Plain("1")})
	theirs := with(map[string]definitions.Variable{"channel": definitions.Plain("#theirs"), "region": definitions.Plain("us")})
	merged, conflicts, err := api.MergeDefinitions(base, mine, theirs)
	if err != nil || len(conflicts) != 1 || api.PathKey(conflicts[0].Path) != `["variables","channel"]` {
		t.Fatalf("conflicts = %+v, %v", conflicts, err)
	}
	want := map[string]string{"channel": "#mine", "region": "us", "added": "1"}
	if len(merged.Variables) != len(want) {
		t.Fatalf("merged variables = %v, want %v", merged.Variables, want)
	}
	for name, value := range want {
		if merged.Variables[name].Value != value {
			t.Fatalf("merged variables = %v, want %v", merged.Variables, want)
		}
	}
	taken, err := api.TakeTheirs(merged, theirs, conflicts[0])
	if err != nil || taken.Variables["channel"].Value != "#theirs" {
		t.Fatalf("taken = %v, %v", taken.Variables, err)
	}
}
