package definitions_test

import (
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/compute"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/hooks"
	"code.kilantis.com/ordos/internal/workflow"
)

func TestValidateWorkflow_Name(t *testing.T) {
	for _, name := range []string{"", "Revue des changements", strings.Repeat("é", definitions.MaxNameLength), "Build (copie)"} {
		spec := exampleWorkflow()
		spec.Name = name
		if err := definitions.ValidateWorkflow(spec, workflow.Limits{}, compute.Policy{}, definitions.Available{}); err != nil {
			t.Errorf("name %q refused: %v", name, err)
		}
	}
	for _, name := range []string{strings.Repeat("a", definitions.MaxNameLength+1), "two\nlines", "tab\there", " leading", "trailing ", " ", "\xff"} {
		spec := exampleWorkflow()
		spec.Name = name
		refusal := refusalOf(t, definitions.ValidateWorkflow(spec, workflow.Limits{}, compute.Policy{}, definitions.Available{}))
		if len(refusal.Faults) != 1 || refusal.Faults[0].Field != "name" {
			t.Errorf("name %q: want one fault on name, got %v", name, refusal)
		}
	}
}

func TestCheckEndpointName(t *testing.T) {
	if err := definitions.CheckEndpointName("forge", definitions.EndpointDeclaration{}); err != nil {
		t.Errorf("definition without a name refused: %v", err)
	}
	if err := definitions.CheckEndpointName("forge", definitions.EndpointDeclaration{Name: "Forge GitLab"}); err != nil {
		t.Errorf("name refused: %v", err)
	}
	refusal := refusalOf(t, definitions.CheckEndpointName("forge", definitions.EndpointDeclaration{Name: "bell\a"}))
	if len(refusal.Faults) != 1 || refusal.Faults[0].Field != "triggers.forge.name" {
		t.Errorf("want one fault on triggers.forge.name, got %v", refusal)
	}
	described := definitions.EndpointDeclaration{Triggers: map[string]hooks.Trigger{
		"opened": {Description: strings.Repeat("é", definitions.MaxDescriptionChars)},
		"merged": {Description: strings.Repeat("é", definitions.MaxDescriptionChars+1)},
	}}
	refusal = refusalOf(t, definitions.CheckEndpointName("forge", described))
	if len(refusal.Faults) != 1 || refusal.Faults[0].Field != "triggers.forge.triggers.merged.description" {
		t.Errorf("want one fault on the merged trigger description, got %v", refusal)
	}
}

func TestCheckIDs(t *testing.T) {
	check := func(workflows []string, triggers []string) error {
		defs := definitions.Definitions{Workflows: map[string]workflow.Spec[definitions.Job]{}, Endpoints: map[string]definitions.EndpointDeclaration{}}
		for _, id := range workflows {
			defs.Workflows[id] = workflow.Spec[definitions.Job]{}
		}
		for _, id := range triggers {
			defs.Endpoints[id] = definitions.EndpointDeclaration{}
		}
		return definitions.CheckIDs(defs)
	}
	if err := check([]string{"build", "b", "2build", "privileged/dreaming", "a/b/c", "jobs", "prompts/review"}, []string{"forge", "forge-2"}); err != nil {
		t.Errorf("valid identifiers refused: %v", err)
	}
	for _, id := range []string{"", "Build", "build_2", "-build", "build-", "a--b", "build.yaml", "révision", "build 2", "/build", "build/", "a//b", "../b", "build/jobs", "build/prompts/x", strings.Repeat("a", 201)} {
		refusal := refusalOf(t, check([]string{id}, nil))
		if len(refusal.Faults) != 1 {
			t.Errorf("workflow %q: want one fault, got %v", id, refusal)
		}
	}
	for _, id := range []string{"", "Forge", "team/forge", strings.Repeat("a", 201)} {
		refusal := refusalOf(t, check(nil, []string{id}))
		if len(refusal.Faults) != 1 {
			t.Errorf("trigger %q: want one fault, got %v", id, refusal)
		}
	}
	if fault := refusalOf(t, check([]string{"Build"}, nil)).Faults[0]; fault.Field != "workflows.Build.id" || fault.Got != `"Build"` {
		t.Errorf("printable identifier: %+v", fault)
	}
	for _, id := range []string{"bad\x1b[2J", strings.Repeat("A", 65), "é"} {
		fault := refusalOf(t, check(nil, []string{id})).Faults[0]
		if fault.Field != "triggers[0].id" || strings.Contains(fault.Error(), id) {
			t.Errorf("identifier %q repeated: %+v", id, fault)
		}
	}
}

func TestValidateWorkflow_RequiresDescriptions(t *testing.T) {
	spec := exampleWorkflow()
	spec.Description = " "
	spec.Steps[0].Description = ""
	spec.Jobs = map[string]workflow.Job[definitions.Job]{
		"compile": {Description: "Compiles the binaries."},
		"test":    {},
		"lint":    {Description: strings.Repeat("é", definitions.MaxDescriptionChars+1)},
	}
	refusal := refusalOf(t, definitions.ValidateWorkflow(spec, workflow.Limits{}, compute.Policy{}, definitions.Available{}))
	var fields []string
	for _, fault := range refusal.Faults {
		if strings.HasSuffix(fault.Field, "description") {
			fields = append(fields, fault.Field)
		}
	}
	if want := []string{"description", "jobs.lint.description", "jobs.test.description", "steps.build.description"}; !slices.Equal(fields, want) {
		t.Errorf("faults on %v, want %v", fields, want)
	}
}
