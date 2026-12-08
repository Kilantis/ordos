package definitions_test

import (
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

func TestIsNewID(t *testing.T) {
	for _, id := range []string{"build", "b", "intent-code-2", "a--b", "x-"} {
		if !definitions.IsNewID(id) {
			t.Errorf("%q refused", id)
		}
	}
	for _, id := range []string{"", "Build", "build_2", "2build", "-build", "build.yaml", "révision", "build 2"} {
		if definitions.IsNewID(id) {
			t.Errorf("%q accepted", id)
		}
	}
}

func TestNewIDFault_RepeatsOnlyShortPrintableIdentifiers(t *testing.T) {
	if fault := definitions.NewIDFault("workflows", 3, "Build"); fault.Field != "workflows.Build.id" || fault.Got != `"Build"` {
		t.Errorf("printable identifier: %+v", fault)
	}
	for _, id := range []string{"bad\x1b[2J", strings.Repeat("a", 65), "é"} {
		fault := definitions.NewIDFault("triggers", 3, id)
		if fault.Field != "triggers[3].id" || strings.Contains(fault.Error(), id) {
			t.Errorf("identifier %q repeated: %+v", id, fault)
		}
	}
}
