package definitions_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"code.kilantis.com/ordos/internal/compute"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/workflow"
)

func TestValidateWorkflow_CommandTypes(t *testing.T) {
	for _, c := range []struct {
		name    string
		command definitions.Command
		valid   bool
	}{
		{"run", definitions.Command{Run: new("true")}, true},
		{"stdin", definitions.Command{Agent: new("agent"), Prompt: definitions.Text("Review."), Input: "stdin"}, true},
		{"env", definitions.Command{Agent: new("agent --prompt {{prompt}}"), Prompt: definitions.Text("Review."), Input: "env"}, true},
		{"both run and agent", definitions.Command{Run: new("true"), Agent: new("agent"), Prompt: definitions.Text("Review."), Input: "stdin"}, false},
		{"variable", definitions.Command{Variable: new("get region --out ~/.region")}, true},
		{"parameter", definitions.Command{Parameter: new("get region")}, true},
		{"empty parameter", definitions.Command{Parameter: new("")}, false},
		{"parameter and variable", definitions.Command{Parameter: new("get region"), Variable: new("get region")}, false},
		{"empty command", definitions.Command{}, false},
		{"empty variable", definitions.Command{Variable: new("")}, false},
		{"both secret and variable", definitions.Command{Secret: new("file token ~/.token"), Variable: new("get region")}, false},
		{"empty run", definitions.Command{Run: new("")}, false},
		{"empty agent", definitions.Command{Agent: new(""), Prompt: definitions.Text("Review."), Input: "stdin"}, false},
		{"empty run with agent", definitions.Command{Run: new(""), Agent: new("agent"), Prompt: definitions.Text("Review."), Input: "stdin"}, false},
		{"run with prompt", definitions.Command{Run: new("true"), Prompt: definitions.Text("Review.")}, false},
		{"run with input", definitions.Command{Run: new("true"), Input: "stdin"}, false},
		{"empty prompt", definitions.Command{Agent: new("agent"), Input: "stdin"}, false},
		{"tokens over ACP", definitions.Command{Agent: new("agent"), Prompt: definitions.Text("Review."), Input: "acp", Tokens: true}, true},
		{"tokens without ACP", definitions.Command{Agent: new("agent"), Prompt: definitions.Text("Review."), Input: "stdin", Tokens: true}, false},
		{"tokens without agent", definitions.Command{Run: new("true"), Tokens: true}, false},
		{"missing input", definitions.Command{Agent: new("agent"), Prompt: definitions.Text("Review.")}, false},
		{"stdin marker", definitions.Command{Agent: new("agent {{prompt}}"), Prompt: definitions.Text("Review."), Input: "stdin"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			spec := exampleWorkflow()
			spec.Steps[0].Jobs[0].Spec.Commands = []definitions.Command{c.command}
			err := definitions.ValidateWorkflow(spec, workflow.Limits{}, compute.Policy{}, definitions.Available{})
			if (err == nil) != c.valid {
				t.Fatalf("valid=%v error=%v", c.valid, err)
			}
		})
	}
}

func TestValidateWorkflow_PromptVariableReserved(t *testing.T) {
	spec := exampleWorkflow()
	job := &spec.Steps[0].Jobs[0].Spec
	job.Commands = []definitions.Command{{Agent: new("agent {{prompt}}"), Prompt: definitions.Text("Review."), Input: "env"}}
	for _, secret := range []bool{false, true} {
		job.Env, job.Secrets = nil, nil
		if secret {
			job.Secrets = map[string]string{protocol.PromptVariable: "secret"}
		} else {
			job.Env = map[string]string{protocol.PromptVariable: "mine"}
		}
		if err := definitions.ValidateWorkflow(spec, workflow.Limits{}, compute.Policy{}, definitions.Available{}); err == nil {
			t.Fatal("accepted a reserved variable")
		}
	}
}

func TestJob_CommandReorderingKeepsInstructions(t *testing.T) {
	job := definitions.Job{Commands: []definitions.Command{
		{Agent: new("agent"), Prompt: definitions.Text("Review."), Input: "stdin"},
		{Run: new("prepare")},
		{Variable: new("get region --out ~/.region")},
		{Parameter: new("get region")},
	}}
	job.Commands[0], job.Commands[1] = job.Commands[1], job.Commands[0]
	commands, prompts, err := job.ExecutionCommands()
	if err != nil {
		t.Fatal(err)
	}
	if commands[0] != "prepare" || commands[1] != "agent" || commands[2] != "ordosw variable get region --out ~/.region" ||
		commands[3] != "ordosw parameter get region" || len(prompts) != 1 || prompts[0].Command != 1 || prompts[0].Body != "Review." {
		t.Fatalf("%v %v", commands, prompts)
	}
}

func TestJob_ExecutionRejectsMissingCommand(t *testing.T) {
	for _, data := range []string{
		`{"commands":[{}]}`,
		`{"commands":[{"type":"cmd","command":"true"}]}`,
	} {
		var job definitions.Job
		if err := json.Unmarshal([]byte(data), &job); err != nil {
			t.Fatal(err)
		}
		commands, prompts, err := job.ExecutionCommands()
		if err == nil || commands != nil || prompts != nil {
			t.Fatalf("invalid command reached worker: commands=%v prompts=%v err=%v", commands, prompts, err)
		}
	}
}

func TestJob_ShortcutsKeepShellSyntax(t *testing.T) {
	job := definitions.Job{Commands: []definitions.Command{
		{Files: new(`get source "$DIR" --recursive`)},
		{Scratch: new("put build.tar build.tar")},
		{Resources: new("get skills/ .agents/skills -r")},
		{Input: "--last > events.json"},
		{Output: new("action ready --body result.json")},
		{Knowledge: new(`search "design" --limit 5`)},
		{Memory: new("list decisions/")},
		{Secret: new("file token token --mode 0400")},
	}}
	commands, prompts, err := job.ExecutionCommands()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{`ordosw files get source "$DIR" --recursive`, "ordosw scratch put build.tar build.tar", "ordosw resources get skills/ .agents/skills -r", "ordosw input --last > events.json", "ordosw output action ready --body result.json", `ordosw knowledge search "design" --limit 5`, "ordosw memory list decisions/", "ordosw secret file token token --mode 0400"}
	if !slices.Equal(commands, want) || len(prompts) != 0 {
		t.Fatalf("commands=%v prompts=%v", commands, prompts)
	}
	for _, command := range []definitions.Command{{Files: new("get x"), Run: new("true")}, {Secret: new("")}, {Input: "  "}, {Memory: new("list"), Prompt: definitions.Text("instructions")}} {
		if command.Check() == nil {
			t.Fatalf("accepted invalid shortcut: %+v", command)
		}
	}
}

func TestValidateWorkflow_JobVariablesReserved(t *testing.T) {
	refused := func(t *testing.T, spec workflow.Spec[definitions.Job], field string) {
		t.Helper()
		err := definitions.ValidateWorkflow(spec, workflow.Limits{}, compute.Policy{}, definitions.Available{})
		if refusal := refusalOf(t, err); !hasFault(refusal, field, "job variable") {
			t.Fatalf("faults = %v", refusal.Faults)
		}
	}
	for _, name := range []string{"ORDOS_ELEMENT_TYPE", "ORDOS_ELEMENT_ID", "ORDOS_RUN_ID", "ORDOS_WORKFLOW", "ORDOS_STEP", "ORDOS_JOB", "ORDOS_ATTEMPT"} {
		spec := exampleWorkflow()
		spec.Steps[0].Jobs[0].Spec.Env = map[string]string{name: "mine"}
		refused(t, spec, "steps.build.jobs[0].env."+name)
	}
	spec := exampleWorkflow()
	spec.Steps[0].Jobs[0].Spec.Secrets = map[string]string{"ORDOS_JOB": "token"}
	refused(t, spec, "steps.build.jobs[0].env.ORDOS_JOB")
	spec = exampleWorkflow()
	spec.Steps[0].Jobs[0].Spec.Variables = map[string]string{"ORDOS_ATTEMPT": "region"}
	refused(t, spec, "steps.build.jobs[0].env.ORDOS_ATTEMPT")
	spec = exampleWorkflow()
	spec.Defaults.Env = map[string]string{"ORDOS_RUN_ID": "mine"}
	refused(t, spec, "workflow.env.ORDOS_RUN_ID")
	spec = exampleWorkflow()
	spec.Steps[0].Defaults.Variables = map[string]string{"ORDOS_STEP": "region"}
	refused(t, spec, "steps.build.env.ORDOS_STEP")

	spec = exampleWorkflow()
	spec.Defaults.Env = map[string]string{"ORDOS_ELEMENT": "mine", "RUN_ID": "mine"}
	if err := definitions.ValidateWorkflow(spec, workflow.Limits{}, compute.Policy{}, definitions.Available{}); err != nil {
		t.Fatalf("refused names outside the job variables: %v", err)
	}
}

func TestPrompt_ReadsAndWritesEachForm(t *testing.T) {
	for _, c := range []struct {
		written string
		want    definitions.Prompt
	}{
		{`"Review."`, definitions.Text("Review.")},
		{`{"prompt":"rules.md"}`, definitions.Prompt{{Name: "rules.md"}}},
		{`[{"prompt":"rules.md"},"Review."]`, definitions.Prompt{{Name: "rules.md"}, {Text: "Review."}}},
		{`[]`, definitions.Prompt{}},
	} {
		var prompt definitions.Prompt
		if err := json.Unmarshal([]byte(c.written), &prompt); err != nil {
			t.Fatalf("%s: %v", c.written, err)
		}
		if !reflect.DeepEqual(prompt, c.want) {
			t.Fatalf("%s read as %#v", c.written, prompt)
		}
		if written, _ := json.Marshal(prompt); string(written) != c.written {
			t.Fatalf("%s written as %s", c.written, written)
		}
	}
	for _, refused := range []string{`{"file":"rules.md"}`, `{"prompt":""}`, `{"prompt":"a","text":"b"}`, `[1]`} {
		var prompt definitions.Prompt
		if err := json.Unmarshal([]byte(refused), &prompt); err == nil {
			t.Fatalf("read %s as %#v", refused, prompt)
		}
	}
}

func contextWorkflow() (workflow.Spec[definitions.Job], map[string]string) {
	prompts := map[string]string{"vocabulary": "Say knowledge base.\n", "cypress.md": "Prove each scenario."}
	job := definitions.Job{Image: "agent", Context: definitions.Prompt{{Name: "cypress.md"}}, PromptFiles: map[string]definitions.Prompt{"AGENTS.md": {{Name: "vocabulary"}, {Text: "Answer in French."}}},
		Commands: []definitions.Command{{Agent: new("agent"), Input: "stdin", Prompt: definitions.Text("Plan the tests.")}, {Run: new("true")}}}
	spec := workflow.Spec[definitions.Job]{
		Description: "Tests a change.",
		Defaults:    definitions.Job{Context: definitions.Prompt{{Name: "vocabulary"}}},
		Prompts:     map[string]string{"cypress.md": "Prove each scenario in Cypress."},
		Steps:       []workflow.Step[definitions.Job]{{Name: "plan", Description: "Chooses the tests.", Jobs: []workflow.Job[definitions.Job]{{Name: "plan-test", Spec: job}}}},
		Jobs:        map[string]workflow.Job[definitions.Job]{"plan-test": {Name: "plan-test", Description: "Lists the scenarios.", Spec: job}},
	}
	return spec, prompts
}

func TestResolvePrompts_ContextComesFirstAndAddsUpByLayer(t *testing.T) {
	spec, project := contextWorkflow()
	prompts := definitions.WorkflowPrompts(project, spec.Prompts)
	declared := spec.Jobs["plan-test"].Spec
	resolved := definitions.ResolvePrompts(definitions.Inherit(spec.Defaults, declared), prompts, nil)
	body, complete := resolved.Commands[0].Prompt.Body()
	if want := "Say knowledge base.\n\nProve each scenario in Cypress.\n\nPlan the tests."; !complete || body != want {
		t.Fatalf("agent prompt = %q, want %q", body, want)
	}
	if resolved.Commands[1].Prompt != nil || resolved.Context != nil {
		t.Fatalf("context reached a shell command or stayed: %+v", resolved)
	}
	if resolved.Files["AGENTS.md"] != "Say knowledge base.\n\nAnswer in French." || resolved.PromptFiles != nil {
		t.Fatalf("prompt file = %q, %v", resolved.Files["AGENTS.md"], resolved.PromptFiles)
	}
	declared.InheritContext = new(false)
	resolved = definitions.ResolvePrompts(definitions.Inherit(spec.Defaults, declared), prompts, nil)
	if body, _ := resolved.Commands[0].Prompt.Body(); body != "Prove each scenario in Cypress.\n\nPlan the tests." {
		t.Fatalf("inheritContext false kept the inherited context: %q", body)
	}
	if !reflect.DeepEqual(spec.Jobs["plan-test"].Spec.Context, definitions.Prompt{{Name: "cypress.md"}}) {
		t.Fatal("resolution changed the declaration")
	}
}

func TestValidateWorkflow_PromptNamesAndReferences(t *testing.T) {
	spec, project := contextWorkflow()
	if err := definitions.ValidateWorkflow(spec, workflow.Limits{}, compute.Policy{}, definitions.Available{Prompts: project}); err != nil {
		t.Fatalf("refused valid prompts: %v", err)
	}
	refusal := refusalOf(t, definitions.ValidateWorkflow(spec, workflow.Limits{}, compute.Policy{}, definitions.Available{}))
	if !hasFault(refusal, "workflow.context", `"vocabulary"`) || !hasFault(refusal, "jobs.plan-test.files.AGENTS.md[0]", `"vocabulary"`) {
		t.Fatalf("faults = %v", refusal.Faults)
	}
	if len(refusal.Faults) != 2 {
		t.Fatalf("a missing prompt is reported where it is written, once: %v", refusal.Faults)
	}
	spec.Prompts = map[string]string{"plan": "a", "plan.md": "b", "notes.txt": "c", "two.dots.md": "d", "3d": "e"}
	refusal = refusalOf(t, definitions.ValidateWorkflow(spec, workflow.Limits{}, compute.Policy{}, definitions.Available{Prompts: project}))
	for _, field := range []string{"prompts.plan.md", "prompts.two.dots.md", "prompts.3d"} {
		if !hasFault(refusal, field, "") {
			t.Errorf("%s accepted: %v", field, refusal.Faults)
		}
	}
	if hasFault(refusal, "prompts.notes.txt", "") || hasFault(refusal, "prompts.plan", "") {
		t.Errorf("valid names refused: %v", refusal.Faults)
	}
}

func TestCheckProjectPrompts(t *testing.T) {
	if err := definitions.CheckProjectPrompts(definitions.Definitions{Prompts: map[string]string{"rules.md": "Be brief."}, Context: definitions.Prompt{{Name: "rules.md"}, {Text: "Answer in French."}}}); err != nil {
		t.Fatal(err)
	}
	refusal := refusalOf(t, definitions.CheckProjectPrompts(definitions.Definitions{Prompts: map[string]string{"bad name": "x"}, Context: definitions.Prompt{{Name: "absent"}, {Text: " "}}}))
	for _, field := range []string{"prompts.bad name", "context[0]", "context[1]"} {
		if !hasFault(refusal, field, "") {
			t.Errorf("%s accepted: %v", field, refusal.Faults)
		}
	}
}
