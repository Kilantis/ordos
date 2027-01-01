package definitions

import (
	"fmt"
	"iter"
	"maps"
	"slices"
	"strings"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/compute"
	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

// Job is the container configuration stored with a workflow definition.
// The workflow engine schedules it without interpreting its contents.
type Job struct {
	Image string
	// Workdir is the absolute directory the job runs in. Empty keeps the
	// image's working directory. Either way, it is also the job's HOME.
	Workdir  string
	Commands []Command
	Env      map[string]string
	Files    map[string]string
	// PromptFiles are files holding prompts, by destination. Resolving a job
	// writes their text into Files.
	PromptFiles map[string]Prompt `json:",omitempty"`
	// Context is the prompt every agent command of the job receives before
	// its own. A resolved job carries it in its commands.
	Context Prompt `json:",omitempty"`
	// InheritContext false starts the context from this layer's own.
	InheritContext *bool `json:",omitempty"`
	// Secrets maps environment variables to configured secret names.
	Secrets     map[string]string
	SecretFiles []SecretFile
	// Variables maps environment variables to variables of the definitions, and
	// Parameters to parameters of the project.
	Variables      map[string]string
	VariableFiles  []VariableFile
	Parameters     map[string]string `json:",omitempty"`
	ParameterFiles []ParameterFile   `json:",omitempty"`
	// ResourceFiles maps destinations to resources of the definitions, which
	// protocol.ResourcePrefix reads.
	ResourceFiles map[string]string `json:",omitempty"`
	Access        objects.Access
	// Roles are what the job holds on the standard API. A workflow's defaults
	// carry the roles of all its jobs; a job's own do not include them.
	Roles []access.Assignment `json:",omitempty"`
	// RunnerTags select runtime capabilities the adapter provides, such as a
	// Docker tag's mounts. ordos does not interpret them.
	RunnerTags []string
	// Compute declares the container's CPU, memory and disk requests and limits.
	// Project defaults fill unset amounts when the job starts.
	Compute compute.Resources
	// PromptVariables keeps the names a job reads after prompt expansion.
	PromptVariables []string `json:",omitempty"`
	// VersionVariables holds values from the run's published definitions.
	VersionVariables map[string]Variable `json:",omitempty"`
	// Experiments are those the variables of a workflow belong to, and
	// PromptChoices the prompts these variables may choose, by name. A workflow's
	// defaults carry them until a run draws its arms.
	Experiments   map[string]Experiment `json:",omitempty"`
	PromptChoices map[string]string     `json:",omitempty"`
}

type SecretFile struct {
	Secret string `json:"secret" minLength:"1"`
	Path   string `json:"path" minLength:"1"`
}

type VariableFile struct {
	Variable string `json:"variable" minLength:"1"`
	Path     string `json:"path" minLength:"1"`
}

type ParameterFile struct {
	Parameter string `json:"parameter" minLength:"1"`
	Path      string `json:"path" minLength:"1"`
}

// ContextAccess includes implicit reads from injections, prompt selection
// and permission to edit the element's entries.
func (j Job) ContextAccess() objects.Access {
	granted := j.Access
	granted.Read.Secrets = j.SecretNames()
	granted.Read.Parameters = j.ParameterNames()
	granted.Read.Variables = j.VariableNames()
	granted.Read.Entries = granted.ReadsEntries()
	return granted
}

// SecretNames includes injected secrets and secrets readable on demand.
func (j Job) SecretNames() []string {
	names := make([]string, 0, len(j.Secrets)+len(j.SecretFiles))
	names = append(names, j.Access.Read.Secrets...)
	for _, name := range j.Secrets {
		names = append(names, name)
	}
	for _, file := range j.SecretFiles {
		names = append(names, file.Secret)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// VariableNames includes injected variables, those that choose a prompt and
// those readable on demand.
func (j Job) VariableNames() []string {
	names := make([]string, 0, len(j.Variables)+len(j.VariableFiles))
	names = append(names, j.Access.Read.Variables...)
	names = append(names, j.PromptVariables...)
	for _, name := range j.Variables {
		names = append(names, name)
	}
	for _, file := range j.VariableFiles {
		names = append(names, file.Variable)
	}
	for prompt := range j.prompts() {
		names = append(names, prompt.Variables()...)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// ParameterNames includes injected parameters and those readable on demand.
func (j Job) ParameterNames() []string {
	names := make([]string, 0, len(j.Parameters)+len(j.ParameterFiles))
	names = append(names, j.Access.Read.Parameters...)
	for _, name := range j.Parameters {
		names = append(names, name)
	}
	for _, file := range j.ParameterFiles {
		names = append(names, file.Parameter)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// WithVersionVariables captures only the variables the workflow uses, with what
// a run needs to choose between their arms. An unrelated variable must not
// change its revision or enter a run snapshot.
func WithVersionVariables(spec workflow.Spec[Job], defs Definitions) workflow.Spec[Job] {
	selectValues := func(names iter.Seq[string]) map[string]Variable {
		var selected map[string]Variable
		for name := range names {
			if value, ok := defs.Variables[name]; ok {
				if selected == nil {
					selected = make(map[string]Variable)
				}
				selected[name] = value
			}
		}
		return selected
	}
	spec.Defaults.VersionVariables, spec.Defaults.Experiments, spec.Defaults.PromptChoices = nil, nil, nil
	if len(defs.Variables) > 0 {
		spec.Defaults.VersionVariables = selectValues(maps.Keys(WorkflowNames(spec, Job.VariableNames)))
	}
	for _, variable := range spec.Defaults.VersionVariables {
		if experiment, declared := defs.Experiments[variable.Experiment]; declared && variable.Arms != nil {
			if spec.Defaults.Experiments == nil {
				spec.Defaults.Experiments = make(map[string]Experiment)
			}
			spec.Defaults.Experiments[variable.Experiment] = experiment
		}
	}
	if len(spec.Defaults.Experiments) > 0 {
		spec.Defaults.PromptChoices = promptChoices(spec, defs)
	}
	return mapStepJobs(spec, func(job Job) Job {
		job.VersionVariables = nil
		if len(spec.Defaults.VersionVariables) > 0 {
			job.VersionVariables = selectValues(slices.Values(job.VariableNames()))
		}
		return job
	})
}

// mapStepJobs copies the executable jobs, leaving their declarations untouched.
func mapStepJobs(spec workflow.Spec[Job], apply func(Job) Job) workflow.Spec[Job] {
	steps := make([]workflow.Step[Job], len(spec.Steps))
	for at, step := range spec.Steps {
		step.Jobs = slices.Clone(step.Jobs)
		for index := range step.Jobs {
			step.Jobs[index].Spec = apply(step.Jobs[index].Spec)
		}
		if step.Prepare != nil {
			prepare := *step.Prepare
			prepare.Spec = apply(prepare.Spec)
			step.Prepare = &prepare
		}
		if step.WrapUpJob != nil {
			wrapUp := *step.WrapUpJob
			wrapUp.Spec = apply(wrapUp.Spec)
			step.WrapUpJob = &wrapUp
		}
		steps[at] = step
	}
	spec.Steps = steps
	return spec
}

// promptChoices returns the prompts the experiments may choose for a workflow.
func promptChoices(spec workflow.Spec[Job], defs Definitions) map[string]string {
	prompts := WorkflowPrompts(defs.Prompts, spec.Prompts)
	var choices map[string]string
	for name := range WorkflowNames(spec, Job.promptVariables) {
		variable := defs.Variables[name]
		if variable.Arms == nil {
			continue
		}
		for _, chosen := range variable.values() {
			if text, found := prompts[chosen]; found {
				if choices == nil {
					choices = make(map[string]string)
				}
				choices[chosen] = text
			}
		}
	}
	return choices
}

// CommandCount is the number of command blocks the worker will report.
func (j Job) CommandCount() int { return len(j.Commands) }

// Command keeps an agent's instructions attached when commands are reordered.
type Command struct {
	Run       *string `json:"run,omitempty"`
	Agent     *string `json:"agent,omitempty"`
	Files     *string `json:"files,omitempty"`
	Scratch   *string `json:"scratch,omitempty"`
	Resources *string `json:"resources,omitempty"`
	Output    *string `json:"output,omitempty"`
	Knowledge *string `json:"knowledge,omitempty"`
	Memory    *string `json:"memory,omitempty"`
	Secret    *string `json:"secret,omitempty"`
	Variable  *string `json:"variable,omitempty"`
	Parameter *string `json:"parameter,omitempty"`
	Prompt    Prompt  `json:"prompt,omitempty" doc:"Agent instructions: text, {prompt: name}, {prompt: {variable: name}} or a list of these, joined in order by a blank line. Not allowed for other commands."`
	Input     string  `json:"input,omitempty" doc:"How the agent receives its prompt: stdin, env, or acp for the Agent Client Protocol, which also collects the conversation. Without an agent, the arguments of ordosw input."`
	Tokens    bool    `json:"tokens,omitempty" doc:"Reports the token consumption that the agent sends over ACP. Requires the input acp."`
}

func (c Command) shell() (string, error) {
	count := 0
	var command string
	for _, entry := range []struct {
		name  string
		value *string
	}{
		{"run", c.Run}, {"agent", c.Agent},
		{"files", c.Files}, {"scratch", c.Scratch}, {"resources", c.Resources},
		{"output", c.Output}, {"knowledge", c.Knowledge}, {"memory", c.Memory},
		{"secret", c.Secret}, {"variable", c.Variable}, {"parameter", c.Parameter},
	} {
		if entry.value == nil {
			continue
		}
		count++
		if strings.TrimSpace(*entry.value) == "" {
			return "", fmt.Errorf("%s must not be empty", entry.name)
		}
		command = *entry.value
		if entry.name != "run" && entry.name != "agent" {
			command = "ordosw " + entry.name + " " + command
		}
	}
	if c.Agent == nil && c.Input != "" {
		count++
		if strings.TrimSpace(c.Input) == "" {
			return "", fmt.Errorf("input must not be empty")
		}
		command = "ordosw input " + c.Input
	}
	if count != 1 {
		return "", fmt.Errorf("declare exactly one command: run, agent, files, scratch, resources, input, output, knowledge, memory, secret, variable or parameter")
	}
	return command, nil
}

func (c Command) Check() error {
	_, err := c.resolve()
	return err
}

// resolve checks the command and its prompt. A prompt that still names other
// prompts is checked once its text is known.
func (c Command) resolve() (string, error) {
	command, err := c.shell()
	if err != nil {
		return "", err
	}
	if c.Agent == nil {
		if len(c.Prompt) > 0 {
			return "", fmt.Errorf("only agent can declare a prompt")
		}
		if c.Tokens {
			return "", fmt.Errorf("only agent can declare tokens")
		}
		return command, nil
	}
	if c.Tokens && c.Input != protocol.PromptOverACP {
		return "", fmt.Errorf("tokens requires the prompt input acp")
	}
	if body, complete := c.Prompt.Body(); complete {
		if err := (protocol.Prompt{Input: c.Input, Body: body}).Check(); err != nil {
			return "", err
		}
	}
	return command, protocol.CheckPromptInput(c.Input, *c.Agent)
}

// ExecutionCommands translates validated declarations into the worker protocol.
func (j Job) ExecutionCommands() ([]string, []protocol.Prompt, error) {
	commands := make([]string, len(j.Commands))
	var prompts []protocol.Prompt
	for i, c := range j.Commands {
		command, err := c.resolve()
		if err != nil {
			return nil, nil, fmt.Errorf("command %d: %w", i+1, err)
		}
		commands[i] = command
		if c.Agent != nil {
			body, complete := c.Prompt.Body()
			if !complete {
				return nil, nil, fmt.Errorf("command %d: prompt is not resolved", i+1)
			}
			prompts = append(prompts, protocol.Prompt{Command: i, Input: c.Input, Body: body, Tokens: c.Tokens})
		}
	}
	return commands, prompts, nil
}
