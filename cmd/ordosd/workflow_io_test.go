package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/compute"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

func TestWorkflowResultOwner(t *testing.T) {
	job := func() api.WorkflowJob {
		return api.WorkflowJob{Image: "busybox", Commands: []definitions.Command{{Run: new("true")}}}
	}
	jobs := map[string]api.WorkflowJob{"setup": job(), "decide": job(), "one": job(), "two": job()}
	for _, tc := range []struct {
		name  string
		step  api.WorkflowStep
		owner string
	}{
		{"single", api.WorkflowStep{Jobs: []string{"one"}}, "one"},
		{"single with before", api.WorkflowStep{Before: "setup", Jobs: []string{"one"}}, "one"},
		{"parallel", api.WorkflowStep{Before: "setup", Jobs: []string{"one", "two"}}, ""},
		{"after", api.WorkflowStep{Before: "setup", Jobs: []string{"one", "two"}, After: "decide"}, "decide"},
		{"after without ordinary jobs", api.WorkflowStep{After: "decide"}, "decide"},
		{"before only", api.WorkflowStep{Before: "setup"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.step.Name = "work"
			spec := workflowSpec(api.WorkflowSpec{Steps: []api.WorkflowStep{tc.step}, Jobs: jobs}, api.Definitions{})
			for _, name := range []string{"setup", "decide", "one", "two"} {
				if got := jobSetsOutput(spec, "work", name); got != (name == tc.owner) {
					t.Fatalf("%s may set action: %v; owner %q", name, got, tc.owner)
				}
			}
			for _, part := range []string{"before", "after", "one", "two"} {
				candidate := workflowSpec(api.WorkflowSpec{Steps: []api.WorkflowStep{tc.step}, Jobs: jobs}, api.Definitions{})
				step := &candidate.Steps[0]
				var selected *workflow.Job[definitions.Job]
				switch part {
				case "before":
					selected = step.Prepare
				case "after":
					selected = step.WrapUpJob
				default:
					for i := range step.Jobs {
						if step.Jobs[i].Name == part {
							selected = &step.Jobs[i]
						}
					}
				}
				if selected == nil {
					continue
				}
				selected.Spec.Access.Write.Objects = []objects.Scope{objects.Output}
				err := definitions.ValidateWorkflow(candidate, workflow.Limits{}, compute.Policy{}, definitions.Available{})
				if (err == nil) != (selected.Name == tc.owner) {
					t.Fatalf("%s output validation: %v; owner %q", selected.Name, err, tc.owner)
				}
				if err != nil && !strings.Contains(err.Error(), "output") {
					t.Fatalf("diagnostic does not name output: %v", err)
				}
			}
		})
	}
}

func TestWorkflowAccessRoundTrip(t *testing.T) {
	original := api.WorkflowJob{Access: objects.Access{Read: objects.ReadAccess{Objects: []objects.Scope{}}, Write: objects.WriteAccess{Objects: []objects.Scope{objects.Run}, Memory: []objects.Scope{objects.Element}}}}
	saved, err := json.Marshal(workflowJob("code", original))
	if err != nil {
		t.Fatal(err)
	}
	var restored workflow.Job[definitions.Job]
	if err = json.Unmarshal(saved, &restored); err != nil {
		t.Fatal(err)
	}
	result, err := workflowJobRepresentation(restored)
	if err != nil {
		t.Fatal(err)
	}
	if result.Access.Read.Objects == nil || len(result.Access.Read.Objects) != 0 || len(result.Access.Write.Objects) != 1 || result.Access.Write.Objects[0] != objects.Run {
		t.Fatalf("lost explicit object restrictions: %+v", result.Access)
	}
	if result.Access.Read.Knowledge != nil || result.Access.Write.Memory[0] != objects.Element {
		t.Fatalf("lost defaults or memory permissions: %+v", result.Access)
	}
}

func TestExpandedDefinitionsSizeCountsEveryJobUse(t *testing.T) {
	job := api.WorkflowJob{Commands: []definitions.Command{{Run: new(strings.Repeat("x", 64<<10))}}}
	for _, count := range []int{2, 257} {
		steps := make([]api.WorkflowStep, count)
		for i := range steps {
			steps[i] = api.WorkflowStep{Jobs: []string{"shared"}}
		}
		definitions := api.Definitions{Workflows: map[string]api.WorkflowSpec{
			"build": {Jobs: map[string]api.WorkflowJob{"shared": job}, Steps: steps},
		}}
		err := checkExpandedDefinitionsSize(definitions)
		if (err == nil) != (count == 2) {
			t.Fatalf("%d uses: %v", count, err)
		}
	}
}

func TestStoredJobValuesUseNewPublicSyntax(t *testing.T) {
	// This is the stored shape used by definitions, drafts, runs and attempts.
	const stored = `{"Name":"build","Spec":{"Env":{"LEVEL":"debug"},"Secrets":{"TOKEN":"token"},"Variables":{"URL":"url"},"SecretFiles":[{"path":"~/key","secret":"key"}],"VariableFiles":[{"path":"~/config","variable":"config"}],"Access":{"read":{"secrets":["extra"],"variables":["region"]}}}}`
	var job workflow.Job[definitions.Job]
	if err := json.Unmarshal([]byte(stored), &job); err != nil {
		t.Fatal(err)
	}
	public, err := workflowJobRepresentation(job)
	if err != nil {
		t.Fatal(err)
	}
	if public.Env["LEVEL"].Literal != "debug" || public.Env["TOKEN"].Secret == nil || *public.Env["TOKEN"].Secret != "token" || public.Env["URL"].Variable == nil || *public.Env["URL"].Variable != "url" || public.Files["~/key"].Secret == nil || *public.Files["~/key"].Secret != "key" || public.Files["~/config"].Variable == nil || *public.Files["~/config"].Variable != "config" {
		t.Fatalf("stored values were lost: %+v", public)
	}
	if !reflect.DeepEqual(workflowJob("build", public), job) {
		t.Fatal("export and import changed the stored job")
	}
}

// Runner tags survive the public representation at every layer, and an explicit
// empty list, which clears inherited tags, stays distinct from an absent one.
func TestWorkflowRunnerTagsRoundTrip(t *testing.T) {
	original := api.WorkflowSpec{
		WorkflowDefaults: api.WorkflowDefaults{RunnerTags: []string{"claude", "cache"}},
		Steps: []api.WorkflowStep{
			{Name: "build", WorkflowDefaults: api.WorkflowDefaults{RunnerTags: []string{}}, Jobs: []string{"compile"}},
			{Name: "test", Jobs: []string{"check"}},
		},
		Jobs: map[string]api.WorkflowJob{
			"compile": {Image: "busybox", RunnerTags: []string{"gpu"}},
			"check":   {Image: "busybox"},
		},
	}

	spec := workflowSpec(original, api.Definitions{})

	// The step clears the workflow tags; its job replaces the cleared list.
	if got := spec.Steps[0].Defaults.RunnerTags; got == nil || len(got) != 0 {
		t.Fatalf("step tags = %#v, want an empty list", got)
	}
	if got := spec.Steps[0].Jobs[0].Spec.RunnerTags; !reflect.DeepEqual(got, []string{"gpu"}) {
		t.Fatalf("resolved job tags = %#v, want the job's own list", got)
	}
	if got := spec.Steps[1].Jobs[0].Spec.RunnerTags; !reflect.DeepEqual(got, []string{"claude", "cache"}) {
		t.Fatalf("inherited job tags = %#v, want the workflow tags", got)
	}

	restored, err := workflowRepresentation(workflow.Workflow[definitions.Job]{ID: "release", Spec: spec})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(restored.Definition.RunnerTags, original.RunnerTags) {
		t.Fatalf("workflow tags = %#v, want %#v", restored.Definition.RunnerTags, original.RunnerTags)
	}
	if got := restored.Definition.Steps[0].RunnerTags; got == nil || len(got) != 0 {
		t.Fatalf("step tags = %#v, want an empty list", got)
	}
	if got := restored.Definition.Steps[1].RunnerTags; got != nil {
		t.Fatalf("step tags = %#v, want none", got)
	}
	if !reflect.DeepEqual(restored.Definition.Jobs["compile"].RunnerTags, []string{"gpu"}) || restored.Definition.Jobs["check"].RunnerTags != nil {
		t.Fatalf("job tags = %+v", restored.Definition.Jobs)
	}

	published, err := json.Marshal(restored.Definition)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(published), `"runnerTags":[]`) {
		t.Fatalf("cleared tags lost in %s", published)
	}
	if strings.Count(string(published), `"runnerTags"`) != 3 {
		t.Fatalf("absent tags published in %s", published)
	}
}

// Compute amounts survive the public representation at every layer, and each
// job resolves them amount by amount.
func TestWorkflowComputeRoundTrip(t *testing.T) {
	original := api.WorkflowSpec{
		WorkflowDefaults: api.WorkflowDefaults{Compute: compute.Resources{Limits: compute.Amounts{CPU: "2", Memory: "4Gi"}}},
		Steps: []api.WorkflowStep{
			{Name: "build", WorkflowDefaults: api.WorkflowDefaults{Compute: compute.Resources{Requests: compute.Amounts{Memory: "1Gi"}}}, Jobs: []string{"compile"}},
		},
		Jobs: map[string]api.WorkflowJob{
			"compile": {Image: "busybox", Compute: compute.Resources{Limits: compute.Amounts{Memory: "8Gi", Disk: "20Gi"}}},
		},
	}

	spec := workflowSpec(original, api.Definitions{})

	want := compute.Resources{
		Requests: compute.Amounts{Memory: "1Gi"},
		Limits:   compute.Amounts{CPU: "2", Memory: "8Gi", Disk: "20Gi"},
	}
	if got := spec.Steps[0].Jobs[0].Spec.Compute; got != want {
		t.Fatalf("resolved job compute = %+v, want %+v", got, want)
	}

	restored, err := workflowRepresentation(workflow.Workflow[definitions.Job]{ID: "release", Spec: spec})
	if err != nil {
		t.Fatalf("representing workflow: %v", err)
	}
	if got := restored.Definition.Compute; got != original.Compute {
		t.Errorf("workflow compute = %+v, want %+v", got, original.Compute)
	}
	if got := restored.Definition.Steps[0].Compute; got != original.Steps[0].Compute {
		t.Errorf("step compute = %+v, want %+v", got, original.Steps[0].Compute)
	}
	if got := restored.Definition.Jobs["compile"].Compute; got != original.Jobs["compile"].Compute {
		t.Errorf("job compute = %+v, want the declared amounts %+v", got, original.Jobs["compile"].Compute)
	}
}
