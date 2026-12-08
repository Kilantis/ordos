package workflow_test

import (
	"errors"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/workflow"
)

func TestCheckDefinitions_ResolvesUnpublishedCycle(t *testing.T) {
	definitions := map[string]workflow.Spec[string]{
		"first":  {Steps: []workflow.Step[string]{{Name: "build", Transitions: []workflow.Transition{{On: "ship", Workflow: "second", Step: "ship"}}}}},
		"second": {Steps: []workflow.Step[string]{{Name: "ship", Transitions: []workflow.Transition{{On: "again", Workflow: "first", Step: "build"}}}}},
	}
	if err := workflow.CheckDefinitions(definitions, workflow.Limits{}); err != nil {
		t.Fatalf("unpublished cycle rejected: %v", err)
	}
	delete(definitions, "second")
	var refusal *workflow.Refusal
	if err := workflow.CheckDefinitions(definitions, workflow.Limits{}); !errors.As(err, &refusal) {
		t.Fatalf("missing destination accepted: %v", err)
	}
	if len(refusal.Faults) != 1 || refusal.Faults[0].Field != "workflows.first.steps.build.transitions[0].workflow" {
		t.Fatalf("missing destination fault: %+v", refusal.Faults)
	}
}

func TestCheckDefinitions_ConcurrencyLimits(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		firstGroup, secondGroup string
		firstLimit, secondLimit int
		wantConflict            bool
	}{
		{"same group same limit", "shared", "shared", 2, 2, false},
		{"same group unlimited", "shared", "shared", 0, 0, false},
		{"same group different limits", "shared", "shared", 2, 3, true},
		{"same group limited and unlimited", "shared", "shared", 0, 2, true},
		{"implicit group collision", "", "first", 2, 3, true},
		{"independent groups", "", "", 2, 3, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			definitions := map[string]workflow.Spec[string]{
				"first":  {ConcurrencyGroup: tc.firstGroup, MaxConcurrentRuns: 1, MaxConcurrentGroupRuns: tc.firstLimit, Steps: []workflow.Step[string]{{Name: "build"}}},
				"second": {ConcurrencyGroup: tc.secondGroup, MaxConcurrentRuns: 4, MaxConcurrentGroupRuns: tc.secondLimit, Steps: []workflow.Step[string]{{Name: "build"}}},
			}
			err := workflow.CheckDefinitions(definitions, workflow.Limits{})
			if !tc.wantConflict {
				if err != nil {
					t.Fatalf("valid limits rejected: %v", err)
				}
				return
			}
			var refusal *workflow.Refusal
			if !errors.As(err, &refusal) || len(refusal.Faults) != 1 || refusal.Faults[0].Field != "workflows.second.max-concurrent-group-runs" {
				t.Fatalf("group conflict = %v, want one field fault on second workflow", err)
			}
			if !strings.Contains(refusal.Faults[0].Want, "first") {
				t.Fatalf("conflict does not identify peer: %v", err)
			}
		})
	}
}

func TestCheckConcurrencyLimits_OnlyChecksLimits(t *testing.T) {
	definitions := map[string]workflow.Spec[string]{"build": {MaxConcurrentRuns: -1, MaxConcurrentGroupRuns: -2}}
	var refusal *workflow.Refusal
	if err := workflow.CheckConcurrencyLimits(definitions); !errors.As(err, &refusal) || len(refusal.Faults) != 2 {
		t.Fatalf("negative limits = %v, want two limit faults", err)
	}
	definitions["build"] = workflow.Spec[string]{}
	if err := workflow.CheckConcurrencyLimits(definitions); err != nil {
		t.Fatalf("unset limits rejected: %v", err)
	}
}
