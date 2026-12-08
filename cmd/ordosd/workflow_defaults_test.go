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

func inheritedWorkflow() api.WorkflowSpec {
	return api.WorkflowSpec{
		WorkflowDefaults: api.WorkflowDefaults{
			Image: "base", Env: map[string]api.WorkflowValue{"BASE": {Literal: "yes"}, "LEVEL": {Literal: "workflow"}, "TOKEN": {Secret: new("base-token")}},
			Files:  map[string]api.WorkflowFile{"~/token": {WorkflowValue: api.WorkflowValue{Secret: new("base-token")}}, "~/.gitconfig": {WorkflowValue: api.WorkflowValue{Literal: "[user]\n  name = Demo\n"}}},
			Access: objects.Access{Read: objects.ReadAccess{Memory: []objects.Scope{objects.Project}}, Write: objects.WriteAccess{Objects: []objects.Scope{objects.Run}}},
		},
		Prompts: map[string]string{"review": "Read the change carefully."},
		Steps: []api.WorkflowStep{
			{Name: "first", Before: "shared", Jobs: []string{"shared"}, After: "shared", WorkflowDefaults: api.WorkflowDefaults{Image: "first", Env: map[string]api.WorkflowValue{"LEVEL": {Literal: "step"}}, Access: objects.Access{Read: objects.ReadAccess{Memory: []objects.Scope{}}}}},
			{Name: "second", Jobs: []string{"shared"}, WorkflowDefaults: api.WorkflowDefaults{Image: "second"}},
		},
		Jobs: map[string]api.WorkflowJob{"shared": {
			Env: map[string]api.WorkflowValue{"LEVEL": {Literal: "job"}}, Files: map[string]api.WorkflowFile{"~/token": {WorkflowValue: api.WorkflowValue{Secret: new("job-token")}}},
			Commands: []definitions.Command{{Agent: new("cat"), Input: "stdin", Prompt: definitions.Prompt{{Name: "review"}}}},
		}},
	}
}

func TestWorkflowDefaults_ResolveEachUseAndPreserveDeclaration(t *testing.T) {
	source := inheritedWorkflow()
	before, _ := json.Marshal(source)
	resolved := workflowSpec(source, api.Definitions{})
	for _, job := range []definitions.Job{resolved.Steps[0].Prepare.Spec, resolved.Steps[0].Jobs[0].Spec, resolved.Steps[0].WrapUpJob.Spec} {
		if job.Image != "first" || job.Env["LEVEL"] != "job" || job.Env["BASE"] != "yes" || job.Secrets["TOKEN"] != "base-token" || job.SecretFiles[0].Secret != "job-token" {
			t.Fatalf("incorrect inheritance: %+v", job)
		}
		if job.Access.Read.Memory == nil || len(job.Access.Read.Memory) != 0 {
			t.Fatalf("empty list did not deny: %+v", job.Access)
		}
		if body, _ := job.Commands[0].Prompt.Body(); body != source.Prompts["review"] {
			t.Fatalf("prompt not resolved: %+v", job.Commands)
		}
	}
	second := resolved.Steps[1].Jobs[0].Spec
	if second.Image != "second" || !reflect.DeepEqual(second.Access.Read.Memory, []objects.Scope{objects.Project}) {
		t.Fatalf("step leaked into another: %+v", second)
	}
	representation, err := workflowRepresentation(workflow.Workflow[definitions.Job]{Spec: resolved})
	if err != nil {
		t.Fatal(err)
	}
	restored := representation.Definition
	after, _ := json.Marshal(restored)
	// Transitions and empty job lists are normalized by the existing transport.
	var copy workflow.Spec[definitions.Job]
	encoded, _ := json.Marshal(resolved)
	if err := json.Unmarshal(encoded, &copy); err != nil {
		t.Fatal(err)
	}
	if copy.Steps[0].Jobs[0].Spec.Access.Read.Memory == nil || copy.Jobs["shared"].Spec.Commands[0].Prompt.Names()[0] != "review" || restored.WorkflowDefaults.Image != "base" || restored.Steps[0].WorkflowDefaults.Image != "first" || restored.Jobs["shared"].Image != "" || restored.Prompts["review"] != source.Prompts["review"] {
		t.Fatalf("declarations or denial lost: %s", after)
	}
	resolved.Steps[0].Jobs[0].Spec.Env["BASE"] = "changed"
	resolved.Steps[0].Jobs[0].Spec.Access.Write.Objects[0] = objects.Project
	current, _ := json.Marshal(source)
	if !reflect.DeepEqual(before, current) || second.Env["BASE"] != "yes" || second.Access.Write.Objects[0] != objects.Run {
		t.Fatal("resolution aliases source or another job")
	}
}

func TestWorkflowDefaults_ValidateEffectiveJobs(t *testing.T) {
	source := inheritedWorkflow()
	source.Steps[0].Before, source.Steps[0].After = "", ""
	for _, tc := range []struct {
		name   string
		change func(*api.WorkflowSpec)
		want   string
	}{
		{"valid", func(*api.WorkflowSpec) {}, ""},
		{"missing image", func(s *api.WorkflowSpec) { s.Image = ""; s.Steps[1].Image = "" }, ".image"},
		{"unknown prompt", func(s *api.WorkflowSpec) { delete(s.Prompts, "review") }, `jobs.shared.commands[0].prompt: want a prompt of the workflow or of the project, got "review"`},
		{"prompt on shell", func(s *api.WorkflowSpec) {
			c := &s.Jobs["shared"].Commands[0]
			c.Agent = nil
			c.Run = new("true")
			c.Input = ""
		}, "only agent"},
		{"invalid prompt name", func(s *api.WorkflowSpec) { s.Prompts["bad name"] = "text" }, "prompts.bad name"},
		{"empty prompt", func(s *api.WorkflowSpec) { s.Prompts["review"] = "" }, "prompt"},
		{"literal replaces secret", func(s *api.WorkflowSpec) { s.Env["TOKEN"] = api.WorkflowValue{Literal: "public"} }, ""},
		{"unknown variable", func(s *api.WorkflowSpec) {
			s.Env["REGION"] = api.WorkflowValue{Variable: new("absent")}
		}, "an available variable name"},
		{"job secret replaces inherited variable", func(s *api.WorkflowSpec) {
			s.Env["TOKEN"] = api.WorkflowValue{Variable: new("base-region")}
			s.Jobs["shared"].Env["TOKEN"] = api.WorkflowValue{Secret: new("job-token")}
		}, ""},
		{"empty literal replaces inherited secret file", func(s *api.WorkflowSpec) {
			s.Jobs["shared"].Files["~/token"] = api.WorkflowFile{WorkflowValue: api.WorkflowValue{}}
		}, ""},
		{"invalid literal file path", func(s *api.WorkflowSpec) {
			s.Files["~other/config"] = api.WorkflowFile{WorkflowValue: api.WorkflowValue{Literal: "text"}}
		}, "a file path"},
		{"inherited reserved variable", func(s *api.WorkflowSpec) {
			s.Env["ORDOS_PROMPT"] = api.WorkflowValue{Literal: "override"}
			s.Jobs["shared"].Commands[0].Input = "env"
		}, "reserved"},
		{"output on before", func(s *api.WorkflowSpec) {
			s.Steps[0].Before = "setup"
			s.Jobs["setup"] = api.WorkflowJob{Commands: []definitions.Command{{Run: new("true")}}}
			s.Access.Write.Objects = []objects.Scope{objects.Output}
		}, "not allowed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, _ := json.Marshal(source)
			var one api.WorkflowSpec
			_ = json.Unmarshal(raw, &one)
			tc.change(&one)
			err := definitions.ValidateWorkflow(workflowSpec(one, api.Definitions{}), workflow.Limits{}, compute.Policy{},
				definitions.Available{Secrets: []string{"base-token", "job-token"}, Variables: []string{"base-region"}})
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestWorkflowDefaults_SecretReferencesAndSizeLimit(t *testing.T) {
	source := api.WorkflowSpec{WorkflowDefaults: api.WorkflowDefaults{Env: map[string]api.WorkflowValue{"T": {Secret: new("workflow-token")}}}, Steps: []api.WorkflowStep{{Name: "empty", WorkflowDefaults: api.WorkflowDefaults{Files: map[string]api.WorkflowFile{"token": {WorkflowValue: api.WorkflowValue{Secret: new("step-token")}}}}}}}
	names := workflowSecretNames(workflowSpec(source, api.Definitions{}))
	if !names["workflow-token"] || !names["step-token"] {
		t.Fatalf("unused default secrets omitted: %v", names)
	}
	variables := workflowVariableNames(workflowSpec(api.WorkflowSpec{
		WorkflowDefaults: api.WorkflowDefaults{Env: map[string]api.WorkflowValue{"R": {Variable: new("workflow-region")}}},
		Steps:            []api.WorkflowStep{{Name: "empty", WorkflowDefaults: api.WorkflowDefaults{Files: map[string]api.WorkflowFile{"region": {WorkflowValue: api.WorkflowValue{Variable: new("step-region")}}}}}},
	}, api.Definitions{}))
	if !variables["workflow-region"] || !variables["step-region"] {
		t.Fatalf("unused default variables omitted: %v", variables)
	}
	source = inheritedWorkflow()
	source.Prompts["review"] = strings.Repeat("x", 65536)
	source.Steps = make([]api.WorkflowStep, 300)
	for i := range source.Steps {
		source.Steps[i] = api.WorkflowStep{Jobs: []string{"shared"}}
	}
	if err := checkExpandedDefinitionsSize(api.Definitions{Workflows: map[string]api.WorkflowSpec{"review": source}}); err == nil {
		t.Fatal("prompt amplification was accepted")
	}
	source.Prompts = nil
	source.Env = map[string]api.WorkflowValue{"LARGE": {Literal: strings.Repeat("x", 65536)}}
	if err := checkExpandedDefinitionsSize(api.Definitions{Workflows: map[string]api.WorkflowSpec{"review": source}}); err == nil {
		t.Fatal("default amplification was accepted")
	}
	source.Env = nil
	source.Files = map[string]api.WorkflowFile{"config": {WorkflowValue: api.WorkflowValue{Literal: strings.Repeat("x", 65536)}}}
	if err := checkExpandedDefinitionsSize(api.Definitions{Workflows: map[string]api.WorkflowSpec{"review": source}}); err == nil {
		t.Fatal("literal file amplification was accepted")
	}
}

func TestWorkflowSpec_ProjectPromptsAndContext(t *testing.T) {
	project := api.Definitions{
		Prompts: map[string]string{"vocabulary": "Say knowledge base.", "tone": "Be brief."},
		Context: definitions.Prompt{{Name: "vocabulary"}},
	}
	source := api.WorkflowSpec{
		WorkflowDefaults: api.WorkflowDefaults{Image: "agent", Files: map[string]api.WorkflowFile{"AGENTS.md": {Prompt: definitions.Prompt{{Name: "tone"}}}}},
		Prompts:          map[string]string{"tone": "Be thorough."},
		Steps: []api.WorkflowStep{
			{Name: "plan", Jobs: []string{"write"}, WorkflowDefaults: api.WorkflowDefaults{Context: definitions.Prompt{{Text: "Plan only."}}}},
			{Name: "publish", Jobs: []string{"write"}, WorkflowDefaults: api.WorkflowDefaults{InheritContext: new(false)}},
		},
		Jobs: map[string]api.WorkflowJob{"write": {Commands: []definitions.Command{{Agent: new("agent"), Input: "stdin", Prompt: definitions.Text("Write it.")}}}},
	}
	resolved := workflowSpec(source, project)
	for at, want := range []string{"Say knowledge base.\n\nPlan only.\n\nWrite it.", "Write it."} {
		job := resolved.Steps[at].Jobs[0].Spec
		if body, _ := job.Commands[0].Prompt.Body(); body != want {
			t.Errorf("step %s prompt = %q, want %q", resolved.Steps[at].Name, body, want)
		}
		if job.Files["AGENTS.md"] != "Be thorough." {
			t.Errorf("the workflow's prompt does not replace the project's: %q", job.Files["AGENTS.md"])
		}
	}
	source.InheritContext = new(false)
	if body, _ := workflowSpec(source, project).Steps[0].Jobs[0].Spec.Commands[0].Prompt.Body(); body != "Plan only.\n\nWrite it." {
		t.Errorf("a workflow ignoring the project context received it: %q", body)
	}
	representation, err := workflowRepresentation(workflow.Workflow[definitions.Job]{Spec: resolved})
	if err != nil {
		t.Fatal(err)
	}
	if got := representation.Definition.Files["AGENTS.md"].Prompt; !reflect.DeepEqual(got, definitions.Prompt{{Name: "tone"}}) {
		t.Errorf("declared prompt file read back as %#v", got)
	}
	if got := representation.Definition.Steps[1].InheritContext; got == nil || *got {
		t.Errorf("inheritContext read back as %v", got)
	}
}
