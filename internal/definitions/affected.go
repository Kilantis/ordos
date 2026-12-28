package definitions

import (
	"encoding/json"
	"fmt"
	"iter"
	"maps"
	"slices"

	"code.kilantis.com/ordos/internal/workflow"
)

// Change is an edit of the definitions, whose parts have paths:
//
//	workflows/<id>/     workflow, with its steps, jobs and prompts
//	variables/<name>    variable
//	experiments/<name>  experiment, with the weights of its arms
//	prompts/<name>      project prompt
//	context             project context
//	triggers/<id>       trigger definition
//	elements/<type>     element declaration
//	resources/<key>     resource
type Change struct {
	Before, After Definitions
	// Resources are the keys of the resources the edit creates, replaces or
	// removes.
	Resources []string
}

// Paths lists, sorted, what the change affects: each workflow that would run
// differently, and each changed part that none of them uses.
func (c Change) Paths() ([]string, error) {
	return c.paths(nil, nil)
}

// PathsBeyond excludes changes the draft takes unchanged from a publication.
func (c Change) PathsBeyond(base, published Definitions) ([]string, error) {
	original, err := partStates(base)
	if err != nil {
		return nil, err
	}
	latest, err := partStates(published)
	if err != nil {
		return nil, err
	}
	return c.paths(original, latest)
}

func (c Change) paths(base, published map[string]string) ([]string, error) {
	before, err := partStates(c.Before)
	if err != nil {
		return nil, err
	}
	after, err := partStates(c.After)
	if err != nil {
		return nil, err
	}
	changed := make(map[string]bool)
	for path := range union(before, after) {
		if before[path] == after[path] || base != nil && base[path] == before[path] && published[path] == after[path] {
			continue
		}
		changed[path] = true
	}
	affected := resourcePaths(c.Resources, c.Before, c.After)
	// Check both sides. A workflow may add or drop a reference in the same edit.
	for _, defs := range []Definitions{c.Before, c.After} {
		for id, spec := range defs.Workflows {
			for path := range usedParts(defs, spec) {
				if _, edited := changed[path]; edited {
					affected[workflowPath(id)] = true
					changed[path] = false
				}
			}
		}
	}
	for path, unused := range changed {
		if unused {
			affected[path] = true
		}
	}
	return slices.Sorted(maps.Keys(affected)), nil
}

// ResourcePaths checks a file edit against the declarations of one revision.
func ResourcePaths(defs Definitions, keys []string) []string {
	return slices.Sorted(maps.Keys(resourcePaths(keys, defs)))
}

func resourcePaths(keys []string, revisions ...Definitions) map[string]bool {
	affected := make(map[string]bool)
	if len(keys) == 0 {
		return affected
	}
	users := make(map[string][]string)
	for _, defs := range revisions {
		for id, spec := range defs.Workflows {
			for layer := range layers(spec) {
				for _, resource := range layer.ResourceFiles {
					users[resource] = append(users[resource], workflowPath(id))
				}
			}
		}
	}
	for _, key := range keys {
		used := false
		mark := func(resource string) {
			for _, path := range users[resource] {
				affected[path] = true
				used = true
			}
		}
		mark("/")
		mark(key)
		for i, char := range key {
			if char == '/' {
				mark(key[:i+1])
			}
		}
		if !used {
			affected["resources/"+key] = true
		}
	}
	return affected
}

func workflowPath(id string) string { return "workflows/" + id + "/" }

func union[V any](left, right map[string]V) iter.Seq[string] {
	return func(yield func(string) bool) {
		for key := range left {
			if !yield(key) {
				return
			}
		}
		for key := range right {
			if _, seen := left[key]; !seen && !yield(key) {
				return
			}
		}
	}
}

// Compare variables separately from the copies in published workflows.
func partStates(defs Definitions) (map[string]string, error) {
	states := make(map[string]string)
	put := func(path string, value any) error {
		encoded, err := json.Marshal(value)
		if err != nil {
			return fmt.Errorf("encoding %s: %w", path, err)
		}
		states[path] = string(encoded)
		return nil
	}
	for id, spec := range defs.Workflows {
		if err := put(workflowPath(id), WithVersionVariables(spec, Definitions{})); err != nil {
			return nil, err
		}
	}
	for id, endpoint := range defs.Endpoints {
		if err := put("triggers/"+id, endpoint); err != nil {
			return nil, err
		}
	}
	for name, value := range defs.Variables {
		if err := put("variables/"+name, value); err != nil {
			return nil, err
		}
	}
	for name, experiment := range defs.Experiments {
		if err := put("experiments/"+name, experiment); err != nil {
			return nil, err
		}
	}
	for name, text := range defs.Prompts {
		if err := put("prompts/"+name, text); err != nil {
			return nil, err
		}
	}
	for typ, declaration := range defs.Elements {
		if err := put("elements/"+typ, declaration); err != nil {
			return nil, err
		}
	}
	if len(defs.Context) > 0 {
		if err := put("context", defs.Context); err != nil {
			return nil, err
		}
	}
	return states, nil
}

// usedParts lists the paths of the parts a workflow uses. Its own prompts hide
// those of the project.
func usedParts(defs Definitions, spec workflow.Spec[Job]) map[string]bool {
	used := make(map[string]bool)
	variables, choosing := WorkflowNames(spec, Job.VariableNames), WorkflowNames(spec, Job.promptVariables)
	for _, subscription := range spec.Triggers {
		used["triggers/"+subscription.Endpoint] = true
	}
	named := WorkflowNames(spec, Job.promptNames)
	if receivesContext(spec) {
		used["context"] = true
		for _, name := range defs.Context.Names() {
			named[name] = true
		}
		for _, name := range defs.Context.Variables() {
			variables[name], choosing[name] = true, true
		}
	}
	for name := range variables {
		used["variables/"+name] = true
		if experiment := defs.Variables[name].Experiment; experiment != "" {
			used["experiments/"+experiment] = true
		}
	}
	for name := range choosing {
		if variable, declared := defs.Variables[name]; declared {
			for _, chosen := range variable.values() {
				named[chosen] = true
			}
		}
	}
	for name := range named {
		if _, own := spec.Prompts[name]; !own {
			used["prompts/"+name] = true
		}
	}
	return used
}

func receivesContext(spec workflow.Spec[Job]) bool {
	inherits := func(job Job) bool { return job.InheritContext == nil || *job.InheritContext }
	if !inherits(spec.Defaults) {
		return false
	}
	for _, step := range spec.Steps {
		if !inherits(step.Defaults) {
			continue
		}
		for job := range stepJobs(step) {
			if inherits(spec.Jobs[job.Name].Spec) && slices.ContainsFunc(job.Spec.Commands, func(c Command) bool { return c.Agent != nil }) {
				return true
			}
		}
	}
	return false
}

// prompts yields the context, the prompt files and the commands' prompts.
func (j Job) prompts() iter.Seq[Prompt] {
	return func(yield func(Prompt) bool) {
		if !yield(j.Context) {
			return
		}
		for _, prompt := range j.PromptFiles {
			if !yield(prompt) {
				return
			}
		}
		for _, command := range j.Commands {
			if !yield(command.Prompt) {
				return
			}
		}
	}
}

func (j Job) promptNames() []string {
	var names []string
	for prompt := range j.prompts() {
		names = append(names, prompt.Names()...)
	}
	return names
}

func (j Job) promptVariables() []string {
	var names []string
	for prompt := range j.prompts() {
		names = append(names, prompt.Variables()...)
	}
	return names
}

// WorkflowNames collects the names one kind of reference uses in a workflow,
// including those of jobs no step runs.
func WorkflowNames(spec workflow.Spec[Job], names func(Job) []string) map[string]bool {
	used := make(map[string]bool)
	for layer := range layers(spec) {
		for _, name := range names(layer) {
			if name != "" {
				used[name] = true
			}
		}
	}
	return used
}

// layers yields the defaults of a workflow and of its steps, and its jobs, as
// declared and as resolved for a step.
func layers(spec workflow.Spec[Job]) iter.Seq[Job] {
	return func(yield func(Job) bool) {
		if !yield(spec.Defaults) {
			return
		}
		for _, job := range spec.Jobs {
			if !yield(job.Spec) {
				return
			}
		}
		for _, step := range spec.Steps {
			if !yield(step.Defaults) {
				return
			}
			for job := range stepJobs(step) {
				if !yield(job.Spec) {
					return
				}
			}
		}
	}
}

func stepJobs(step workflow.Step[Job]) iter.Seq[workflow.Job[Job]] {
	return func(yield func(workflow.Job[Job]) bool) {
		for _, job := range step.Jobs {
			if !yield(job) {
				return
			}
		}
		if step.Prepare != nil && !yield(*step.Prepare) {
			return
		}
		if step.WrapUpJob != nil {
			yield(*step.WrapUpJob)
		}
	}
}
