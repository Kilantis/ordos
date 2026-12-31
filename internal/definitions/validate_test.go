package definitions_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/compute"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

func TestValidateWorkflow_JobConfiguration(t *testing.T) {
	spec := exampleWorkflow()
	job := &spec.Steps[0].Jobs[0].Spec
	job.Secrets = map[string]string{"TOKEN": "registry"}
	if err := definitions.ValidateWorkflow(spec, workflow.Limits{}, compute.Policy{}, definitions.Available{Secrets: []string{"registry"}}); err != nil {
		t.Fatalf("valid job rejected: %v", err)
	}
	job.Image, job.Commands = "", nil
	job.Env = map[string]string{"TOKEN": "public"}
	refusal := refusalOf(t, definitions.ValidateWorkflow(spec, workflow.Limits{}, compute.Policy{}, definitions.Available{Secrets: []string{}}))
	for _, field := range []string{
		"steps.build.jobs[0].image", "steps.build.jobs[0].commands",
	} {
		if !hasFault(refusal, field, "") {
			t.Errorf("missing fault at %s: %v", field, refusal)
		}
	}
	for _, want := range []string{"one source", "an available secret"} {
		if !hasFault(refusal, "steps.build.jobs[0].env.TOKEN", want) {
			t.Errorf("missing %s: %v", want, refusal)
		}
	}
}

func exampleWorkflow() workflow.Spec[definitions.Job] {
	return workflow.Spec[definitions.Job]{Description: "Builds the project.", Steps: []workflow.Step[definitions.Job]{{Name: "build", Description: "Compiles.", Jobs: []workflow.Job[definitions.Job]{{
		Name: "compile", Spec: definitions.Job{Image: "golang", Commands: []definitions.Command{{Run: new("make")}}},
	}}}}}
}

func refusalOf(t *testing.T, err error) *definitions.Refusal {
	t.Helper()
	var refusal *definitions.Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("want validation refusal, got %v", err)
	}
	return refusal
}

func hasFault(refusal *definitions.Refusal, field, message string) bool {
	for _, fault := range refusal.Faults {
		if fault.Field == field && strings.Contains(fault.Error(), message) {
			return true
		}
	}
	return false
}

func TestValidateWorkflow_DurationLimits(t *testing.T) {
	spec := exampleWorkflow()
	spec.Steps[0].Jobs[0].Timeout = workflow.Duration(2 * time.Hour)
	refusal := refusalOf(t, definitions.ValidateWorkflow(spec, workflow.Limits{MaxJobDuration: workflow.Duration(time.Hour)}, compute.Policy{}, definitions.Available{}))
	if !hasFault(refusal, "steps.build.jobs[0].timeout", "ceiling") {
		t.Fatalf("job ceiling not enforced: %v", refusal)
	}
}

func TestValidateWorkflow_ResourcePermissions(t *testing.T) {
	spec := exampleWorkflow()
	spec.Steps[0].Jobs[0].Spec.Access = objects.Access{Read: objects.ReadAccess{Knowledge: []string{"Guides"}}, Write: objects.WriteAccess{Output: true}}
	refusal := refusalOf(t, definitions.ValidateWorkflow(spec, workflow.Limits{}, compute.Policy{}, definitions.Available{}))
	if len(refusal.Faults) != 1 || !hasFault(refusal, "steps.build.jobs[0].access", "Guides") {
		t.Fatalf("the prefix is not refused alone: %v", refusal)
	}
}

func TestValidateWorkflow_ReadableSecrets(t *testing.T) {
	spec := exampleWorkflow()
	spec.Steps[0].Jobs[0].Spec.Access.Read.Secrets = []string{"token"}
	if err := definitions.ValidateWorkflow(spec, workflow.Limits{}, compute.Policy{}, definitions.Available{Secrets: []string{"token"}}); err != nil {
		t.Fatal(err)
	}
	refusal := refusalOf(t, definitions.ValidateWorkflow(spec, workflow.Limits{}, compute.Policy{}, definitions.Available{Secrets: []string{}}))
	if !hasFault(refusal, "steps.build.jobs[0].access.read.secrets", "available") {
		t.Fatalf("unknown readable secret accepted: %v", refusal)
	}
}

func TestValidateWorkflow_ComputeAmounts(t *testing.T) {
	spec := exampleWorkflow()
	spec.Defaults.Compute.Limits.Memory = "lots"
	spec.Steps[0].Jobs[0].Spec.Compute = compute.Resources{Requests: compute.Amounts{CPU: "3"}, Limits: compute.Amounts{CPU: "2"}}
	refusal := refusalOf(t, definitions.ValidateWorkflow(spec, workflow.Limits{}, compute.Policy{}, definitions.Available{}))
	if !hasFault(refusal, "workflow.compute.limits.memory", "memory quantity") {
		t.Errorf("invalid workflow amount accepted: %v", refusal)
	}
	if !hasFault(refusal, "steps.build.jobs[0].compute.requests.cpu", "at most the limit of 2") {
		t.Errorf("request above its limit accepted: %v", refusal)
	}
}

// Project defaults apply before the maximum is checked, so a job that declares
// nothing still has to fit.
func TestValidateWorkflow_ComputeFitsTheProjectPolicy(t *testing.T) {
	spec := exampleWorkflow()
	spec.Steps[0].Jobs[0].Spec.Compute.Limits.Memory = "8Gi"
	policy := compute.Policy{
		Defaults: compute.Resources{Requests: compute.Amounts{CPU: "500m"}},
		Maximum:  compute.Amounts{Memory: "4Gi", CPU: "2"},
	}
	refusal := refusalOf(t, definitions.ValidateWorkflow(spec, workflow.Limits{}, policy, definitions.Available{}))
	if !hasFault(refusal, "steps.build.jobs[0].compute.limits.memory", "project maximum of 4Gi") || len(refusal.Faults) != 1 {
		t.Errorf("memory limit above the project maximum: %v", refusal)
	}
	spec.Steps[0].Jobs[0].Spec.Compute.Limits = compute.Amounts{Memory: "4Gi", CPU: "250m"}
	refusal = refusalOf(t, definitions.ValidateWorkflow(spec, workflow.Limits{}, policy, definitions.Available{}))
	if !hasFault(refusal, "steps.build.jobs[0].compute.requests.cpu", "at most the limit of 250m") {
		t.Errorf("default request above the declared limit accepted: %v", refusal)
	}
	spec.Steps[0].Jobs[0].Spec.Compute.Limits.CPU = "1"
	if err := definitions.ValidateWorkflow(spec, workflow.Limits{}, policy, definitions.Available{}); err != nil {
		t.Errorf("job within the policy rejected: %v", err)
	}
}

func TestValidateWorkflow_WorkdirIsAbsolute(t *testing.T) {
	spec := exampleWorkflow()
	spec.Defaults.Workdir = "work"
	refusal := refusalOf(t, definitions.ValidateWorkflow(spec, workflow.Limits{}, compute.Policy{}, definitions.Available{}))
	if !hasFault(refusal, "workflow.workdir", "absolute directory") {
		t.Errorf("relative workdir accepted: %v", refusal)
	}
	spec.Defaults.Workdir = "/work"
	if err := definitions.ValidateWorkflow(spec, workflow.Limits{}, compute.Policy{}, definitions.Available{}); err != nil {
		t.Errorf("absolute workdir rejected: %v", err)
	}
}

func TestValidateWorkflow_RunnerTagsAreSlugs(t *testing.T) {
	spec := exampleWorkflow()
	spec.Defaults.RunnerTags = []string{"client-scratch", "GPU"}
	refusal := refusalOf(t, definitions.ValidateWorkflow(spec, workflow.Limits{}, compute.Policy{}, definitions.Available{}))
	if !hasFault(refusal, "workflow.runnerTags", "lowercase letters") {
		t.Errorf("runner tag with capitals accepted: %v", refusal)
	}
	spec.Defaults.RunnerTags = []string{"client-scratch", "gpu-2"}
	if err := definitions.ValidateWorkflow(spec, workflow.Limits{}, compute.Policy{}, definitions.Available{}); err != nil {
		t.Errorf("slug runner tags rejected: %v", err)
	}
}

func TestValidateWorkflow_VersionVariables(t *testing.T) {
	spec := exampleWorkflow()
	spec.Steps[0].Jobs[0].Spec.Variables = map[string]string{"CHANNEL": "channel"}
	spec.Steps[0].Jobs[0].Spec.Parameters = map[string]string{"REGION": "channel"}
	spec.Steps[0].Jobs[0].Spec.Access.Read.Variables = []string{"Région du dépôt"}
	spec = definitions.WithVersionVariables(spec, definitions.Definitions{Variables: map[string]definitions.Variable{"channel": definitions.Plain("#builds"), "Région du dépôt": definitions.Plain("eu-west\nsecond line"), "unused": definitions.Plain("other")}})
	if len(spec.Defaults.VersionVariables) != 2 || len(spec.Steps[0].Jobs[0].Spec.VersionVariables) != 2 {
		t.Fatal("the snapshot must capture only referenced variables")
	}
	variables := []string{"channel", "Région du dépôt"}
	if err := definitions.ValidateWorkflow(spec, workflow.Limits{}, compute.Policy{}, definitions.Available{Variables: variables, Parameters: []string{"channel"}}); err != nil {
		t.Fatalf("a variable and a parameter of the same name refused: %v", err)
	}
	refusal := refusalOf(t, definitions.ValidateWorkflow(spec, workflow.Limits{}, compute.Policy{}, definitions.Available{Variables: variables, Parameters: []string{}}))
	if len(refusal.Faults) != 1 || !hasFault(refusal, "steps.build.jobs[0].env.REGION", "available parameter") {
		t.Fatalf("a variable stood in for a parameter: faults = %v", refusal.Faults)
	}
	refusal = refusalOf(t, definitions.ValidateWorkflow(spec, workflow.Limits{}, compute.Policy{}, definitions.Available{Variables: []string{"Région du dépôt"}, Parameters: []string{"channel"}}))
	if len(refusal.Faults) != 1 || !hasFault(refusal, "steps.build.jobs[0].env.CHANNEL", "variable of the definitions") {
		t.Fatalf("a parameter stood in for a variable: faults = %v", refusal.Faults)
	}
	if got := spec.Steps[0].Jobs[0].Spec.VersionVariables["channel"].Value; got != "#builds" {
		t.Fatalf("resolved job carries channel = %q", got)
	}
}

func TestCheckVersionVariables(t *testing.T) {
	if err := definitions.CheckVersionVariables(definitions.Definitions{Variables: map[string]definitions.Variable{"channel": definitions.Plain("#builds"), "Région du dépôt": definitions.Plain("eu-west\nsecond line")}}); err != nil {
		t.Fatalf("valid variables refused: %v", err)
	}
	for name, value := range map[string]string{"": "x", " padded": "x", "nul\x00": "x", "\xff": "x", strings.Repeat("n", 201): "x", "large": strings.Repeat("v", 64<<10+1), "binary": "\x00"} {
		refusal := refusalOf(t, definitions.CheckVersionVariables(definitions.Definitions{Variables: map[string]definitions.Variable{name: definitions.Plain(value)}}))
		if len(refusal.Faults) != 1 || !strings.HasPrefix(refusal.Faults[0].Field, "variables.") {
			t.Errorf("variable %q: faults = %v, want one variables fault", name, refusal.Faults)
		}
	}
}

func TestValidateWorkflow_VersionVariablesInDefaults(t *testing.T) {
	spec := exampleWorkflow()
	spec.Defaults.Variables = map[string]string{"CHANNEL": "channel"}
	spec.Defaults.VariableFiles = []definitions.VariableFile{{Path: "/tmp/channel", Variable: "channel"}}
	spec.Defaults.Access.Read.Variables = []string{"channel"}
	spec = definitions.WithVersionVariables(spec, definitions.Definitions{Variables: map[string]definitions.Variable{"channel": definitions.Plain("#builds")}})
	if err := definitions.ValidateWorkflow(spec, workflow.Limits{}, compute.Policy{}, definitions.Available{Variables: []string{"channel"}}); err != nil {
		t.Fatalf("version variables in workflow defaults refused: %v", err)
	}
}

func TestValidateWorkflow_EnvironmentDestinations(t *testing.T) {
	for _, name := range []string{"", "A=B", "A\x00B"} {
		spec := exampleWorkflow()
		spec.Steps[0].Jobs[0].Spec.Env = map[string]string{name: "1"}
		if err := definitions.ValidateWorkflow(spec, workflow.Limits{}, compute.Policy{}, definitions.Available{}); err == nil {
			t.Errorf("accepted environment name %q", name)
		}
	}
}
