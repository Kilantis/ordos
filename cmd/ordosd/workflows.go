package main

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	definitionsstore "code.kilantis.com/ordos/internal/definitions/store"
	"code.kilantis.com/ordos/internal/workflow"
)

type workflowDefinitionsPort struct{ server *server }

func (p *workflowDefinitionsPort) ListWorkflows(ctx context.Context, query workflow.WorkflowQuery) (workflow.Page[api.WorkflowDefinition], error) {
	page, err := p.server.engine.ListWorkflows(ctx, query)
	if err != nil {
		return workflow.Page[api.WorkflowDefinition]{}, err
	}
	result := workflow.Page[api.WorkflowDefinition]{Items: make([]api.WorkflowDefinition, 0, len(page.Items)), Next: page.Next}
	for _, definition := range page.Items {
		item, err := workflowRepresentation(definition)
		if err != nil {
			return workflow.Page[api.WorkflowDefinition]{}, err
		}
		result.Items = append(result.Items, item)
	}
	return result, nil
}

func (p *workflowDefinitionsPort) GetWorkflow(ctx context.Context, id string) (api.WorkflowDefinition, error) {
	definition, err := p.server.engine.GetWorkflow(ctx, id)
	if err != nil {
		return api.WorkflowDefinition{}, err
	}
	return workflowRepresentation(definition)
}

func (p *workflowDefinitionsPort) WorkflowChanges(ctx context.Context, revisions map[string]int64) (map[string]definitions.Version, error) {
	return p.server.definitionsStore.WorkflowChanges(ctx, revisions)
}

func (p *workflowDefinitionsPort) validate(spec workflow.Spec[definitions.Job], secrets map[string]string, parameters []string, published definitionsstore.Snapshot) error {
	available := definitions.Available{Secrets: configuredNames(secrets), Parameters: parameters, Variables: configuredNames(published.Variables), Resources: published.Resources, Prompts: published.Prompts}
	operational := p.server.operational()
	return definitions.ValidateWorkflow(spec, operational.Limits, operational.Compute, available)
}

// configuredNames keeps an empty selection distinct from "not resolved".
func configuredNames[V any](values map[string]V) []string {
	names := slices.Sorted(maps.Keys(values))
	if names == nil {
		names = []string{}
	}
	return names
}

// workflowSpec applies project, workflow and step defaults to each job.
// Workflow prompts override project prompts with the same name.
func workflowSpec(source api.WorkflowSpec, project api.Definitions) workflow.Spec[definitions.Job] {
	spec := workflow.Spec[definitions.Job]{Name: source.Name, Description: source.Description, Defaults: workflowDefaults(source.WorkflowDefaults), Prompts: source.Prompts, ConcurrencyGroup: source.ConcurrencyGroup, MaxConcurrentRuns: source.MaxConcurrentRuns, MaxConcurrentGroupRuns: source.MaxConcurrentGroupRuns, Aggregate: source.Aggregate, Priority: source.Priority, Timeout: source.Timeout, Reopens: source.Reopens, Steps: make([]workflow.Step[definitions.Job], 0, len(source.Steps)), Jobs: make(map[string]workflow.Job[definitions.Job], len(source.Jobs)), Triggers: make([]workflow.TriggerSubscription, 0, len(source.Triggers))}
	spec.Defaults.Roles = source.Roles
	for _, subscription := range source.Triggers {
		spec.Triggers = append(spec.Triggers, workflow.TriggerSubscription{Endpoint: subscription.Endpoint, Trigger: subscription.Trigger, Step: subscription.Step})
	}
	for name, job := range source.Jobs {
		spec.Jobs[name] = workflowJob(name, job)
	}
	prompts := definitions.WorkflowPrompts(project.Prompts, spec.Prompts)
	for _, step := range source.Steps {
		converted := workflow.Step[definitions.Job]{Defaults: workflowDefaults(step.WorkflowDefaults), Name: step.Name, Description: step.Description, Timeout: step.Timeout, Jobs: make([]workflow.Job[definitions.Job], 0, len(step.Jobs))}
		defaults := definitions.Inherit(definitions.Inherit(definitions.Job{Context: project.Context}, spec.Defaults), converted.Defaults)
		resolve := func(name string) workflow.Job[definitions.Job] {
			job := workflowJob(name, source.Jobs[name])
			job.Spec = definitions.ResolvePrompts(definitions.Inherit(defaults, job.Spec), prompts, project.Variables)
			return job
		}
		for _, job := range step.Jobs {
			converted.Jobs = append(converted.Jobs, resolve(job))
		}
		if step.Before != "" {
			job := resolve(step.Before)
			converted.Prepare = &job
		}
		if step.After != "" {
			job := resolve(step.After)
			converted.WrapUpJob = &job
		}
		if converted.WrapUpJob != nil {
			converted.WrapUpJob.SetsOutput = true
		} else if len(converted.Jobs) == 1 {
			converted.Jobs[0].SetsOutput = true
		}
		for _, transition := range step.Transitions {
			converted.Transitions = append(converted.Transitions, workflow.Transition{On: transition.On, Workflow: transition.Workflow, Step: transition.Step, End: transition.End, Continue: transition.Continue, Emits: transition.Emits, LoopLimit: transition.LoopLimit})
		}
		spec.Steps = append(spec.Steps, converted)
	}
	return spec
}

func workflowJob(name string, job api.WorkflowJob) workflow.Job[definitions.Job] {
	config := definitions.Job{Access: job.Access, Roles: job.Roles, Image: job.Image, Workdir: job.Workdir, Commands: job.Commands, RunnerTags: job.RunnerTags, Compute: job.Compute, Context: job.Context, InheritContext: job.InheritContext}
	env := valueSources(job.Env)
	config.Env, config.Secrets, config.Variables, config.Parameters = env.literals, env.secrets, env.variables, env.parameters
	values := make(map[string]api.WorkflowValue, len(job.Files))
	for destination, file := range job.Files {
		switch {
		case file.Resource != nil:
			if config.ResourceFiles == nil {
				config.ResourceFiles = make(map[string]string)
			}
			config.ResourceFiles[destination] = *file.Resource
		case file.Prompt != nil:
			if config.PromptFiles == nil {
				config.PromptFiles = make(map[string]definitions.Prompt)
			}
			config.PromptFiles[destination] = file.Prompt
		default:
			values[destination] = file.WorkflowValue
		}
	}
	files := valueSources(values)
	config.Files = files.literals
	for _, path := range slices.Sorted(maps.Keys(files.secrets)) {
		config.SecretFiles = append(config.SecretFiles, definitions.SecretFile{Path: path, Secret: files.secrets[path]})
	}
	for _, path := range slices.Sorted(maps.Keys(files.variables)) {
		config.VariableFiles = append(config.VariableFiles, definitions.VariableFile{Path: path, Variable: files.variables[path]})
	}
	for _, path := range slices.Sorted(maps.Keys(files.parameters)) {
		config.ParameterFiles = append(config.ParameterFiles, definitions.ParameterFile{Path: path, Parameter: files.parameters[path]})
	}
	return workflow.Job[definitions.Job]{Name: name, Description: job.Description, Timeout: job.Timeout, Spec: config}
}

// sources groups the values of environment or file destinations by what gives
// them, as a job stores them.
type sources struct {
	literals, secrets, variables, parameters map[string]string
}

func valueSources(values map[string]api.WorkflowValue) sources {
	var result sources
	for destination, value := range values {
		target, text := &result.literals, value.Literal
		switch {
		case value.Secret != nil:
			target, text = &result.secrets, *value.Secret
		case value.Variable != nil:
			target, text = &result.variables, *value.Variable
		case value.Parameter != nil:
			target, text = &result.parameters, *value.Parameter
		}
		if *target == nil {
			*target = make(map[string]string)
		}
		(*target)[destination] = text
	}
	return result
}

func workflowRepresentation(source workflow.Workflow[definitions.Job]) (api.WorkflowDefinition, error) {
	spec := source.Spec
	defaults, err := defaultsRepresentation(spec.Defaults)
	if err != nil {
		return api.WorkflowDefinition{}, api.Refusef(api.Conflict, "workflow %s: %v", source.ID, err)
	}
	result := api.WorkflowDefinition{ID: source.ID, Revision: source.Revision, Paused: source.Status.Paused,
		Definition: api.WorkflowSpec{Name: spec.Name, Description: spec.Description, WorkflowDefaults: defaults, Roles: spec.Defaults.Roles, Prompts: spec.Prompts, ConcurrencyGroup: spec.ConcurrencyGroup, MaxConcurrentRuns: spec.MaxConcurrentRuns, MaxConcurrentGroupRuns: spec.MaxConcurrentGroupRuns, Aggregate: spec.Aggregate, Priority: spec.Priority, Timeout: spec.Timeout, Reopens: spec.Reopens, Steps: make([]api.WorkflowStep, 0, len(spec.Steps)), Jobs: make(map[string]api.WorkflowJob, len(spec.Jobs)), Triggers: make([]api.TriggerSubscription, 0, len(spec.Triggers))}}
	for _, subscription := range spec.Triggers {
		result.Definition.Triggers = append(result.Definition.Triggers, api.TriggerSubscription{Endpoint: subscription.Endpoint, Trigger: subscription.Trigger, Step: subscription.Step})
	}
	for name, job := range spec.Jobs {
		converted, err := workflowJobRepresentation(job)
		if err != nil {
			return api.WorkflowDefinition{}, api.Refusef(api.Conflict, "workflow %s job %s: %v", source.ID, name, err)
		}
		result.Definition.Jobs[name] = converted
	}
	for _, step := range spec.Steps {
		defaults, err := defaultsRepresentation(step.Defaults)
		if err != nil {
			return api.WorkflowDefinition{}, api.Refusef(api.Conflict, "workflow %s step %s: %v", source.ID, step.Name, err)
		}
		converted := api.WorkflowStep{WorkflowDefaults: defaults, Name: step.Name, Description: step.Description, Timeout: step.Timeout, Jobs: make([]string, 0, len(step.Jobs)), Transitions: []api.WorkflowTransition{}}
		for _, job := range step.Jobs {
			converted.Jobs = append(converted.Jobs, job.Name)
		}
		if step.Prepare != nil {
			converted.Before = step.Prepare.Name
		}
		if step.WrapUpJob != nil {
			converted.After = step.WrapUpJob.Name
		}
		for _, transition := range step.Transitions {
			converted.Transitions = append(converted.Transitions, api.WorkflowTransition{On: transition.On, Workflow: transition.Workflow, Step: transition.Step, End: transition.End, Continue: transition.Continue, Emits: transition.Emits, LoopLimit: transition.LoopLimit})
		}
		result.Definition.Steps = append(result.Definition.Steps, converted)
	}
	return result, nil
}

func workflowJobRepresentation(job workflow.Job[definitions.Job]) (api.WorkflowJob, error) {
	stored := sources{literals: job.Spec.Files, secrets: make(map[string]string), variables: make(map[string]string), parameters: make(map[string]string)}
	for _, file := range job.Spec.SecretFiles {
		if _, exists := stored.secrets[file.Path]; exists {
			return api.WorkflowJob{}, fmt.Errorf("files: stored destination %q has multiple sources", file.Path)
		}
		stored.secrets[file.Path] = file.Secret
	}
	for _, file := range job.Spec.VariableFiles {
		if _, exists := stored.variables[file.Path]; exists {
			return api.WorkflowJob{}, fmt.Errorf("files: stored destination %q has multiple sources", file.Path)
		}
		stored.variables[file.Path] = file.Variable
	}
	for _, file := range job.Spec.ParameterFiles {
		if _, exists := stored.parameters[file.Path]; exists {
			return api.WorkflowJob{}, fmt.Errorf("files: stored destination %q has multiple sources", file.Path)
		}
		stored.parameters[file.Path] = file.Parameter
	}
	env, err := valuesRepresentation(sources{literals: job.Spec.Env, secrets: job.Spec.Secrets, variables: job.Spec.Variables, parameters: job.Spec.Parameters})
	if err != nil {
		return api.WorkflowJob{}, fmt.Errorf("env: %w", err)
	}
	values, err := valuesRepresentation(stored)
	if err != nil {
		return api.WorkflowJob{}, fmt.Errorf("files: %w", err)
	}
	var files map[string]api.WorkflowFile
	if size := len(values) + len(job.Spec.PromptFiles) + len(job.Spec.ResourceFiles); size > 0 {
		files = make(map[string]api.WorkflowFile, size)
	}
	for destination, value := range values {
		files[destination] = api.WorkflowFile{WorkflowValue: value}
	}
	for destination, prompt := range job.Spec.PromptFiles {
		if _, exists := files[destination]; exists {
			return api.WorkflowJob{}, fmt.Errorf("files: stored destination %q has multiple sources", destination)
		}
		files[destination] = api.WorkflowFile{Prompt: prompt}
	}
	for destination, resource := range job.Spec.ResourceFiles {
		if _, exists := files[destination]; exists {
			return api.WorkflowJob{}, fmt.Errorf("files: stored destination %q has multiple sources", destination)
		}
		files[destination] = api.WorkflowFile{Resource: new(resource)}
	}
	return api.WorkflowJob{Description: job.Description, Timeout: job.Timeout, Image: job.Spec.Image, Workdir: job.Spec.Workdir, Commands: job.Spec.Commands,
		Env: env, Files: files, RunnerTags: job.Spec.RunnerTags, Access: job.Spec.Access, Roles: job.Spec.Roles, Compute: job.Spec.Compute,
		Context: job.Spec.Context, InheritContext: job.Spec.InheritContext}, nil
}

func valuesRepresentation(stored sources) (map[string]api.WorkflowValue, error) {
	size := len(stored.literals) + len(stored.secrets) + len(stored.variables) + len(stored.parameters)
	if size == 0 {
		return nil, nil
	}
	result := make(map[string]api.WorkflowValue, size)
	for _, source := range []struct {
		values map[string]string
		value  func(string) api.WorkflowValue
	}{
		{stored.literals, func(text string) api.WorkflowValue { return api.WorkflowValue{Literal: text} }},
		{stored.secrets, func(name string) api.WorkflowValue { return api.WorkflowValue{Secret: &name} }},
		{stored.variables, func(name string) api.WorkflowValue { return api.WorkflowValue{Variable: &name} }},
		{stored.parameters, func(name string) api.WorkflowValue { return api.WorkflowValue{Parameter: &name} }},
	} {
		for destination, text := range source.values {
			if _, exists := result[destination]; exists {
				return nil, fmt.Errorf("stored destination %q has multiple sources", destination)
			}
			result[destination] = source.value(text)
		}
	}
	return result, nil
}

func (p *workflowDefinitionsPort) GetRunWorkflow(ctx context.Context, id string) (api.WorkflowDefinition, error) {
	definition, err := p.server.engine.GetRunWorkflow(ctx, id)
	if err != nil {
		return api.WorkflowDefinition{}, err
	}
	return workflowRepresentation(definition)
}

func workflowDefaults(d api.WorkflowDefaults) definitions.Job {
	return workflowJob("", api.WorkflowJob{Image: d.Image, Workdir: d.Workdir, Env: d.Env, Files: d.Files, RunnerTags: d.RunnerTags, Access: d.Access, Compute: d.Compute, Context: d.Context, InheritContext: d.InheritContext}).Spec
}

func defaultsRepresentation(d definitions.Job) (api.WorkflowDefaults, error) {
	job, err := workflowJobRepresentation(workflow.Job[definitions.Job]{Spec: d})
	return api.WorkflowDefaults{Image: job.Image, Workdir: job.Workdir, Env: job.Env, Files: job.Files, RunnerTags: job.RunnerTags, Access: job.Access, Compute: job.Compute, Context: job.Context, InheritContext: job.InheritContext}, err
}
