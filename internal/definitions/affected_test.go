package definitions_test

import (
	"encoding/json"
	"slices"
	"testing"

	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/hooks"
	"code.kilantis.com/ordos/internal/workflow"
)

// sharedDefinitions has two workflows with agents, build and nightly/clean,
// and one without, deploy. They share a variable, a prompt, a trigger and
// resources; other parts have no user.
func sharedDefinitions() definitions.Definitions {
	defs := definitions.Definitions{
		Variables: map[string]definitions.Variable{
			"model": {Experiment: "models", Arms: map[string]string{"a": "large", "b": "small"}}, "region": definitions.Plain("eu"), "unused": definitions.Plain("x"),
			"prompt": {Experiment: "prompts", Arms: map[string]string{"a": "review", "b": "review-short"}},
		},
		Experiments: map[string]definitions.Experiment{"models": {"a": 1, "b": 1}, "prompts": {"a": 1, "b": 0}, "unused": {"a": 1}},
		Prompts:     map[string]string{"review": "Review the change.", "review-short": "Review.", "house-rules": "Be brief.", "unused": "Nobody reads this."},
		Context:     definitions.Prompt{{Name: "house-rules"}},
		Endpoints:   map[string]definitions.EndpointDeclaration{"forge": {Triggers: map[string]hooks.Trigger{"push": {When: "true"}}}, "unused": {}},
		Elements:    map[string]definitions.ElementDeclaration{"issue": {}},
	}
	agent := definitions.Job{
		Variables:     map[string]string{"MODEL": "model"},
		ResourceFiles: map[string]string{"~/skills/": "skills/"},
		Commands:      []definitions.Command{{Agent: new("agent"), Input: "stdin", Prompt: definitions.Prompt{{Name: "review"}, {Variable: "prompt"}}}},
	}
	shell := definitions.Job{Variables: map[string]string{"REGION": "region"}, ResourceFiles: map[string]string{"~/deploy.sh": "bin/deploy.sh"}, Commands: []definitions.Command{{Run: new("deploy")}}}
	defs.Workflows = map[string]workflow.Spec[definitions.Job]{
		"build":         {Jobs: map[string]workflow.Job[definitions.Job]{"run": {Spec: agent}}, Triggers: []workflow.TriggerSubscription{{Endpoint: "forge", Trigger: "push"}}},
		"nightly/clean": {Jobs: map[string]workflow.Job[definitions.Job]{"run": {Spec: agent}}},
		"deploy":        {Jobs: map[string]workflow.Job[definitions.Job]{"run": {Spec: shell}}},
	}
	return resolved(defs)
}

// resolved gives each workflow one step running its job, as saving a draft does.
func resolved(defs definitions.Definitions) definitions.Definitions {
	data, err := json.Marshal(defs)
	if err != nil {
		panic(err)
	}
	var copied definitions.Definitions
	if err := json.Unmarshal(data, &copied); err != nil {
		panic(err)
	}
	for id, spec := range copied.Workflows {
		prompts := definitions.WorkflowPrompts(copied.Prompts, spec.Prompts)
		job := definitions.Inherit(definitions.Inherit(definitions.Job{Context: copied.Context}, spec.Defaults), spec.Jobs["run"].Spec)
		spec.Steps = []workflow.Step[definitions.Job]{{Name: "run", Jobs: []workflow.Job[definitions.Job]{{Name: "run", Spec: definitions.ResolvePrompts(job, prompts, copied.Variables)}}}}
		copied.Workflows[id] = spec
	}
	return copied
}

func TestChange_Paths(t *testing.T) {
	noEdit := func(*definitions.Definitions) {}
	both := []string{"workflows/build/", "workflows/nightly/clean/"}
	for name, tc := range map[string]struct {
		edit      func(*definitions.Definitions)
		resources []string
		want      []string
	}{
		"nothing": {edit: noEdit},
		"a workflow": {edit: func(d *definitions.Definitions) {
			spec := d.Workflows["deploy"]
			spec.Name = "Deploy"
			d.Workflows["deploy"] = spec
		}, want: []string{"workflows/deploy/"}},
		"a new workflow":          {edit: func(d *definitions.Definitions) { d.Workflows["new"] = workflow.Spec[definitions.Job]{} }, want: []string{"workflows/new/"}},
		"a removed workflow":      {edit: func(d *definitions.Definitions) { delete(d.Workflows, "deploy") }, want: []string{"workflows/deploy/"}},
		"a used variable":         {edit: func(d *definitions.Definitions) { d.Variables["model"] = definitions.Plain("small") }, want: both},
		"a removed variable":      {edit: func(d *definitions.Definitions) { delete(d.Variables, "region") }, want: []string{"workflows/deploy/"}},
		"an unused variable":      {edit: func(d *definitions.Definitions) { d.Variables["unused"] = definitions.Plain("y") }, want: []string{"variables/unused"}},
		"a used prompt":           {edit: func(d *definitions.Definitions) { d.Prompts["review"] = "Look." }, want: both},
		"an unused prompt":        {edit: func(d *definitions.Definitions) { d.Prompts["unused"] = "y" }, want: []string{"prompts/unused"}},
		"a prompt of the context": {edit: func(d *definitions.Definitions) { d.Prompts["house-rules"] = "Be long." }, want: both},
		"the context":             {edit: func(d *definitions.Definitions) { d.Context = definitions.Text("Hello.") }, want: both},
		"a prompt an arm chooses": {edit: func(d *definitions.Definitions) { d.Prompts["review-short"] = "Look." }, want: both},
		"weights": {edit: func(d *definitions.Definitions) {
			d.Experiments["prompts"] = definitions.Experiment{"a": 1, "b": 1}
		}, want: both},
		"an unused experiment": {edit: func(d *definitions.Definitions) { delete(d.Experiments, "unused") }, want: []string{"experiments/unused"}},
		"a trigger": {edit: func(d *definitions.Definitions) {
			d.Endpoints["forge"] = definitions.EndpointDeclaration{Name: "Forge"}
		}, want: []string{"workflows/build/"}},
		"an unused trigger": {edit: func(d *definitions.Definitions) { delete(d.Endpoints, "unused") }, want: []string{"triggers/unused"}},
		"an element type":   {edit: func(d *definitions.Definitions) { delete(d.Elements, "issue") }, want: []string{"elements/issue"}},
		"a used and an unused part": {edit: func(d *definitions.Definitions) {
			d.Variables["region"], d.Variables["unused"] = definitions.Plain("us"), definitions.Plain("y")
		}, want: []string{"variables/unused", "workflows/deploy/"}},
		"a prompt hidden by the workflow's own": {edit: func(d *definitions.Definitions) {
			for _, id := range []string{"build", "nightly/clean"} {
				spec := d.Workflows[id]
				spec.Prompts = map[string]string{"review": "Review the change."}
				d.Workflows[id] = spec
			}
			d.Prompts["review"] = "Look."
		}, want: both},
		"resources under a prefix": {edit: noEdit, resources: []string{"skills/review/SKILL.md"}, want: both},
		"other resources":          {edit: noEdit, resources: []string{"bin/deploy.sh", "skillset"}, want: []string{"resources/skillset", "workflows/deploy/"}},
	} {
		t.Run(name, func(t *testing.T) {
			after := sharedDefinitions()
			tc.edit(&after)
			paths, err := definitions.Change{Before: sharedDefinitions(), After: resolved(after), Resources: tc.resources}.Paths()
			if err != nil || !slices.Equal(paths, tc.want) {
				t.Errorf("paths = %q, %v; want %q", paths, err, tc.want)
			}
		})
	}
}

func TestChange_PathsBeyondAPublication(t *testing.T) {
	base, draft, published, merged := sharedDefinitions(), sharedDefinitions(), sharedDefinitions(), sharedDefinitions()
	// The draft adopts both published values. Only region overwrites a draft
	// edit, so only deploy should require permission.
	draft.Variables["region"] = definitions.Plain("us")
	published.Variables["model"], published.Variables["region"] = definitions.Plain("small"), definitions.Plain("asia")
	merged.Variables["model"], merged.Variables["region"] = definitions.Plain("small"), definitions.Plain("asia")
	change := definitions.Change{Before: resolved(draft), After: resolved(merged)}
	paths, err := change.PathsBeyond(base, resolved(published))
	if want := []string{"workflows/deploy/"}; err != nil || !slices.Equal(paths, want) {
		t.Errorf("paths = %q, %v; want %q", paths, err, want)
	}
	if paths, err := change.Paths(); err != nil || len(paths) != 3 {
		t.Errorf("paths of the whole change = %q, %v; want the three workflows", paths, err)
	}
}

func TestChange_DeclaredPromptWithoutResolvedJob(t *testing.T) {
	before, after := sharedDefinitions(), sharedDefinitions()
	for _, defs := range []definitions.Definitions{before, after} {
		spec := defs.Workflows["nightly/clean"]
		spec.Steps = nil
		defs.Workflows["nightly/clean"] = spec
	}
	after.Prompts["review"] = "Changed."
	paths, err := definitions.Change{Before: before, After: after}.Paths()
	if err != nil || !slices.Equal(paths, []string{"workflows/build/", "workflows/nightly/clean/"}) {
		t.Fatalf("affected = %q, %v", paths, err)
	}
}
