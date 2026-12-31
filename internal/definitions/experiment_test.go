package definitions_test

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/compute"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/workflow"
)

func TestVariable_JSON(t *testing.T) {
	for _, text := range []string{`"large"`, `""`, `{"experiment":"models","arms":{"a":"large","b":""}}`, `{"experiment":"","arms":{}}`} {
		var variable definitions.Variable
		if err := json.Unmarshal([]byte(text), &variable); err != nil {
			t.Errorf("%s: %v", text, err)
			continue
		}
		if written, err := json.Marshal(variable); err != nil || string(written) != text {
			t.Errorf("%s written %s, %v", text, written, err)
		}
	}
	for _, text := range []string{`3`, `null`, `["a"]`, `{"experiment":"x","arms":{"a":1}}`, `{"experiment":"x","arms":{},"weight":1}`, `{"experiment":"x","Experiment":"y","arms":{}}`, `{"experiment":"x","arms":{"a":"first","a":"second"}}`} {
		var variable definitions.Variable
		if err := json.Unmarshal([]byte(text), &variable); err == nil {
			t.Errorf("%s read as %+v", text, variable)
		}
	}
}

func TestCheckVersionVariables_Experiments(t *testing.T) {
	valid := func() definitions.Definitions {
		return definitions.Definitions{
			Experiments: map[string]definitions.Experiment{"models": {"a": 80, "b": 0}},
			Variables:   map[string]definitions.Variable{"model": {Experiment: "models", Arms: map[string]string{"a": "large", "b": "small"}}},
		}
	}
	if err := definitions.CheckVersionVariables(valid()); err != nil {
		t.Fatalf("a valid experiment: %v", err)
	}
	for name, tc := range map[string]struct {
		edit  func(*definitions.Definitions)
		field string
	}{
		"no weight":          {func(d *definitions.Definitions) { d.Experiments["models"]["a"] = 0 }, "experiments.models"},
		"a negative weight":  {func(d *definitions.Definitions) { d.Experiments["models"]["b"] = -1 }, "experiments.models.b"},
		"a name with a dot":  {func(d *definitions.Definitions) { d.Experiments["m.x"] = definitions.Experiment{"a": 1} }, "experiments.m.x"},
		"an unknown name":    {func(d *definitions.Definitions) { delete(d.Experiments, "models") }, "variables.model.experiment"},
		"a missing arm":      {func(d *definitions.Definitions) { delete(d.Variables["model"].Arms, "b") }, "variables.model.arms.b"},
		"an unknown arm":     {func(d *definitions.Definitions) { d.Variables["model"].Arms["c"] = "x" }, "variables.model.arms.c"},
		"a value with a NUL": {func(d *definitions.Definitions) { d.Variables["model"].Arms["a"] = "\x00" }, "variables.model.arms.a"},
	} {
		defs := valid()
		tc.edit(&defs)
		refusal := refusalOf(t, definitions.CheckVersionVariables(defs))
		if len(refusal.Faults) != 1 || refusal.Faults[0].Field != tc.field {
			t.Errorf("%s: faults = %v, want one on %s", name, refusal.Faults, tc.field)
		}
	}
}

func TestDrawArms(t *testing.T) {
	experiments := map[string]definitions.Experiment{"models": {"a": 0, "b": 5}, "prompts": {"a": 1, "b": 0}, "new": {"c": 1}}
	arms := definitions.DrawArms(experiments, map[string]string{"prompts": "b", "new": "removed", "other": "x"})
	if want := map[string]string{"models": "b", "prompts": "b", "new": "c"}; !maps.Equal(arms, want) {
		t.Errorf("arms = %v, want %v: a weight of zero draws nothing, a kept arm stays, a removed arm is drawn again", arms, want)
	}
	drawn := make(map[string]int)
	for range 4000 {
		drawn[definitions.DrawArms(map[string]definitions.Experiment{"x": {"a": 3, "b": 1}}, nil)["x"]]++
	}
	if share := float64(drawn["a"]) / 4000; share < 0.70 || share > 0.80 {
		t.Errorf("an arm weighing 3 of 4 is drawn %.0f%% of the time", 100*share)
	}
}

// armedDefinitions has a workflow whose variable and prompt depend on an arm.
func armedDefinitions() definitions.Definitions {
	defs := definitions.Definitions{
		Experiments: map[string]definitions.Experiment{"review": {"a": 1, "b": 1}, "unused": {"a": 1}},
		Variables: map[string]definitions.Variable{
			"model":  {Experiment: "review", Arms: map[string]string{"a": "large", "b": "small"}},
			"prompt": {Experiment: "review", Arms: map[string]string{"a": "review", "b": "review-short"}},
			"style":  definitions.Plain("rules"),
			"other":  {Experiment: "unused", Arms: map[string]string{"a": "x"}},
		},
		Prompts: map[string]string{"review": "Review it all.", "review-short": "Review.", "rules": "Be brief."},
	}
	spec := exampleWorkflow()
	spec.Prompts = map[string]string{"review-short": "Review quickly."}
	job := spec.Steps[0].Jobs[0].Spec
	job.Variables = map[string]string{"MODEL": "model"}
	job.Commands = []definitions.Command{{Agent: new("agent"), Input: "stdin", Prompt: definitions.Prompt{{Text: "Hello."}, {Variable: "prompt"}, {Variable: "style"}}}}
	job.PromptFiles = map[string]definitions.Prompt{"~/prompt.md": {{Name: "rules"}, {Variable: "prompt"}}}
	spec.Jobs = map[string]workflow.Job[definitions.Job]{"compile": {Name: "compile", Description: "Compiles.", Spec: job}}
	spec.Steps[0].Jobs[0].Spec = definitions.ResolvePrompts(job, definitions.WorkflowPrompts(defs.Prompts, spec.Prompts), defs.Variables)
	defs.Workflows = map[string]workflow.Spec[definitions.Job]{"review": spec}
	return defs
}

func TestInArms_GivesVariablesAndPromptsOfTheArm(t *testing.T) {
	defs := armedDefinitions()
	captured := definitions.WithVersionVariables(defs.Workflows["review"], defs)
	if err := definitions.ValidateWorkflow(captured, workflow.Limits{}, compute.Policy{}, definitions.Available{Variables: slices.Collect(maps.Keys(defs.Variables)), Prompts: defs.Prompts}); err != nil {
		t.Fatalf("a workflow with an experiment: %v", err)
	}
	if experiments := definitions.Experiments(captured); len(experiments) != 1 || experiments["review"] == nil {
		t.Fatalf("captured experiments = %v, want the one the workflow uses", experiments)
	}
	for arm, want := range map[string]struct{ model, review string }{"a": {"large", "Review it all."}, "b": {"small", "Review quickly."}} {
		job := definitions.InArms(captured, map[string]string{"review": arm}).Steps[0].Jobs[0].Spec
		if !slices.Equal(job.VariableNames(), []string{"model", "prompt", "style"}) {
			t.Errorf("references lost after expansion: %v", job.VariableNames())
		}
		if got := job.VersionVariables["model"]; got.Arms != nil || got.Value != want.model {
			t.Errorf("arm %s: model = %+v, want %s", arm, got, want.model)
		}
		if prompt, complete := job.Commands[0].Prompt.Body(); !complete || prompt != "Hello.\n\n"+want.review+"\n\nBe brief." {
			t.Errorf("arm %s: prompt = %q", arm, prompt)
		}
		if job.Files["~/prompt.md"] != "Be brief.\n\n"+want.review || len(job.PromptFiles) != 0 {
			t.Errorf("arm %s: files = %v, %v", arm, job.Files, job.PromptFiles)
		}
	}
	if captured.Steps[0].Jobs[0].Spec.VersionVariables["model"].Arms == nil {
		t.Error("applying an arm changed the captured workflow")
	}
}

func TestValidateWorkflow_RefusesAnUnknownPromptOfAnArm(t *testing.T) {
	defs := armedDefinitions()
	defs.Variables["prompt"].Arms["b"] = "absent"
	captured := definitions.WithVersionVariables(defs.Workflows["review"], defs)
	available := definitions.Available{Variables: []string{"model", "prompt", "style"}, Prompts: defs.Prompts}
	refusal := refusalOf(t, definitions.ValidateWorkflow(captured, workflow.Limits{}, compute.Policy{}, available))
	if len(refusal.Faults) != 2 || !hasFault(refusal, "jobs.compile.commands[0].prompt[1].variable", "a prompt of the workflow or of the project") {
		t.Errorf("faults = %v, want the command and the file", refusal.Faults)
	}
	delete(defs.Variables, "prompt")
	captured = definitions.WithVersionVariables(defs.Workflows["review"], defs)
	refusal = refusalOf(t, definitions.ValidateWorkflow(captured, workflow.Limits{}, compute.Policy{}, available))
	if len(refusal.Faults) != 2 || !hasFault(refusal, "jobs.compile.commands[0].prompt[1]", "a variable of the definitions") {
		t.Errorf("an unknown variable: faults = %v", refusal.Faults)
	}
}

func TestValidateWorkflow_JoinedPromptOfEachArm(t *testing.T) {
	defs := armedDefinitions()
	spec := defs.Workflows["review"]
	spec.Prompts["review-short"] = strings.Repeat("x", 65536)
	defs.Experiments["review"]["b"] = 0
	captured := definitions.WithVersionVariables(spec, defs)
	if err := definitions.ValidateWorkflow(captured, workflow.Limits{}, compute.Policy{}, definitions.Available{Prompts: defs.Prompts}); err == nil {
		t.Fatal("accepted a prompt exceeding 64 KiB with its context in a zero-weight arm")
	}
}

func TestExecutionCommands_UnresolvedVariable(t *testing.T) {
	job := definitions.Job{Commands: []definitions.Command{{Agent: new("agent"), Input: "stdin", Prompt: definitions.Prompt{{Variable: "missing"}}}}}
	if _, _, err := job.ExecutionCommands(); err == nil {
		t.Fatal("unresolved prompt accepted")
	}
}
