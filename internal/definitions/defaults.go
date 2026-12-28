package definitions

import (
	"cmp"
	"maps"
	"slices"

	"code.kilantis.com/ordos/internal/compute"
	"code.kilantis.com/ordos/internal/objects"
)

// Inherit resolves one layer without modifying either declaration.
// Commands belong to the job; permission lists replace rather than accumulate.
func Inherit(base, job Job) Job {
	result := job
	if result.Image == "" {
		result.Image = base.Image
	}
	if result.Workdir == "" {
		result.Workdir = base.Workdir
	}
	result.Commands = slices.Clone(job.Commands)
	result.Env = mergeMap(base.Env, job.Env)
	result.Secrets = mergeMap(base.Secrets, job.Secrets)
	result.Variables = mergeMap(base.Variables, job.Variables)
	result.Parameters = mergeMap(base.Parameters, job.Parameters)
	overrideSources([]map[string]string{job.Env, job.Secrets, job.Variables, job.Parameters},
		[]map[string]string{result.Env, result.Secrets, result.Variables, result.Parameters})

	jobSecrets, jobVariables, jobParameters := secretPaths(job.SecretFiles), variablePaths(job.VariableFiles), parameterPaths(job.ParameterFiles)
	secretFiles := mergeMap(secretPaths(base.SecretFiles), jobSecrets)
	variableFiles := mergeMap(variablePaths(base.VariableFiles), jobVariables)
	parameterFiles := mergeMap(parameterPaths(base.ParameterFiles), jobParameters)
	result.Files = mergeMap(base.Files, job.Files)
	jobPrompts := promptPaths(job.PromptFiles)
	promptFiles := mergeMap(promptPaths(base.PromptFiles), jobPrompts)
	result.ResourceFiles = mergeMap(base.ResourceFiles, job.ResourceFiles)
	overrideSources([]map[string]string{jobSecrets, jobVariables, jobParameters, job.Files, jobPrompts, job.ResourceFiles},
		[]map[string]string{secretFiles, variableFiles, parameterFiles, result.Files, promptFiles, result.ResourceFiles})
	result.PromptFiles = nil
	for path := range promptFiles {
		if result.PromptFiles == nil {
			result.PromptFiles = make(map[string]Prompt, len(promptFiles))
		}
		if prompt, own := job.PromptFiles[path]; own {
			result.PromptFiles[path] = slices.Clone(prompt)
		} else {
			result.PromptFiles[path] = slices.Clone(base.PromptFiles[path])
		}
	}
	result.Context = inheritContext(base.Context, job)
	result.InheritContext = nil
	result.SecretFiles = nil
	for _, path := range slices.Sorted(maps.Keys(secretFiles)) {
		result.SecretFiles = append(result.SecretFiles, SecretFile{Path: path, Secret: secretFiles[path]})
	}
	result.VariableFiles = nil
	for _, path := range slices.Sorted(maps.Keys(variableFiles)) {
		result.VariableFiles = append(result.VariableFiles, VariableFile{Path: path, Variable: variableFiles[path]})
	}
	result.ParameterFiles = nil
	for _, path := range slices.Sorted(maps.Keys(parameterFiles)) {
		result.ParameterFiles = append(result.ParameterFiles, ParameterFile{Path: path, Parameter: parameterFiles[path]})
	}
	result.RunnerTags = inheritList(base.RunnerTags, job.RunnerTags)
	result.Compute = compute.Inherit(base.Compute, job.Compute)
	result.Access = objects.Access{
		Read: objects.ReadAccess{
			Files:      cmp.Or(job.Access.Read.Files, base.Access.Read.Files),
			Input:      cmp.Or(job.Access.Read.Input, base.Access.Read.Input),
			Scratch:    cmp.Or(job.Access.Read.Scratch, base.Access.Read.Scratch),
			Memory:     cmp.Or(job.Access.Read.Memory, base.Access.Read.Memory),
			Knowledge:  inheritList(base.Access.Read.Knowledge, job.Access.Read.Knowledge),
			Secrets:    inheritList(base.Access.Read.Secrets, job.Access.Read.Secrets),
			Variables:  inheritList(base.Access.Read.Variables, job.Access.Read.Variables),
			Parameters: inheritList(base.Access.Read.Parameters, job.Access.Read.Parameters),
			// Cache is a plain grant, not a scope list: there is no "unset" state
			// to fall back from, so a base template's grant simply adds to the
			// job's own, rather than being replaced by it.
			Cache: base.Access.Read.Cache || job.Access.Read.Cache,
			// Element grants are plain grants too, added like Cache.
			Entries: base.Access.Read.Entries || job.Access.Read.Entries,
		},
		Write: objects.WriteAccess{
			Files:     base.Access.Write.Files || job.Access.Write.Files,
			Output:    base.Access.Write.Output || job.Access.Write.Output,
			Scratch:   base.Access.Write.Scratch || job.Access.Write.Scratch,
			Memory:    base.Access.Write.Memory || job.Access.Write.Memory,
			Knowledge: inheritList(base.Access.Write.Knowledge, job.Access.Write.Knowledge),
			Cache:     base.Access.Write.Cache || job.Access.Write.Cache,
			Entries:   base.Access.Write.Entries || job.Access.Write.Entries,
			Element:   base.Access.Write.Element || job.Access.Write.Element,
		},
	}
	return result
}

// overrideSources replaces inherited sources but preserves conflicting declarations
// within the child layer for validation.
func overrideSources(declared, merged []map[string]string) {
	for source := range declared {
		for target := range declared[source] {
			for other := range merged {
				if other == source {
					continue
				}
				if _, both := declared[other][target]; !both {
					delete(merged[other], target)
				}
			}
		}
	}
}

// inheritContext adds a layer's context after the inherited one, unless the
// layer declares inheritContext false.
func inheritContext(inherited Prompt, layer Job) Prompt {
	if layer.InheritContext != nil && !*layer.InheritContext {
		return slices.Clone(layer.Context)
	}
	if len(inherited)+len(layer.Context) == 0 {
		return nil
	}
	return append(slices.Clone(inherited), layer.Context...)
}

// promptPaths keeps the destinations of prompt files for source overrides.
func promptPaths(files map[string]Prompt) map[string]string {
	paths := make(map[string]string, len(files))
	for path := range files {
		paths[path] = ""
	}
	return paths
}

func secretPaths(files []SecretFile) map[string]string {
	paths := make(map[string]string, len(files))
	for _, file := range files {
		paths[file.Path] = file.Secret
	}
	return paths
}

func variablePaths(files []VariableFile) map[string]string {
	paths := make(map[string]string, len(files))
	for _, file := range files {
		paths[file.Path] = file.Variable
	}
	return paths
}

func parameterPaths(files []ParameterFile) map[string]string {
	paths := make(map[string]string, len(files))
	for _, file := range files {
		paths[file.Path] = file.Parameter
	}
	return paths
}

func mergeMap(base, override map[string]string) map[string]string {
	if base == nil && override == nil {
		return nil
	}
	merged := make(map[string]string, len(base)+len(override))
	maps.Copy(merged, base)
	maps.Copy(merged, override)
	return merged
}

func inheritList(base, override []string) []string {
	if override != nil {
		return slices.Clone(override)
	}
	return slices.Clone(base)
}

// ResolvePrompts returns a copy of a resolved job whose agent commands carry
// its context before their own prompt, and whose prompt files are text, with
// references resolved from prompts, through variables for those they choose.
// Unknown references remain for validation, so an incomplete draft can still be
// saved and edited.
func ResolvePrompts(job Job, prompts map[string]string, variables map[string]Variable) Job {
	// Only agent commands receive context.
	context := job.Context
	job.Context = nil
	expand := func(prompt Prompt) Prompt {
		for _, name := range prompt.Variables() {
			if v, ok := variables[name]; ok && v.Arms == nil {
				job.PromptVariables = append(job.PromptVariables, name)
			}
		}
		return prompt.expand(prompts, variables)
	}
	job.PromptVariables = slices.Clone(job.PromptVariables)
	job.Commands = slices.Clone(job.Commands)
	for i, command := range job.Commands {
		if command.Agent != nil {
			job.Commands[i].Prompt = expand(append(slices.Clone(context), command.Prompt...))
		}
	}

	files := maps.Clone(job.Files)
	job.PromptFiles = maps.Clone(job.PromptFiles)
	for path, prompt := range job.PromptFiles {
		expanded := expand(prompt)
		if body, complete := expanded.Body(); complete {
			if files == nil {
				files = make(map[string]string)
			}
			files[path] = body
			delete(job.PromptFiles, path)
		} else {
			job.PromptFiles[path] = expanded
		}
	}
	slices.Sort(job.PromptVariables)
	job.PromptVariables = slices.Compact(job.PromptVariables)
	job.Files = files
	if len(job.PromptFiles) == 0 {
		job.PromptFiles = nil
	}
	return job
}
