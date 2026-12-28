package definitions

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/compute"
	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/workflow"
)

// Available lists the project's configured names a declaration may
// reference. A nil slice skips the lookup for that kind; a non-nil slice is
// exhaustive. The variables of the definitions add to the variable names.
type Available struct {
	Secrets   []string
	Variables []string
	// Resources are the keys of the files published with the definitions.
	Resources []string
	// Prompts are the prompts of the project, by name; a workflow's own
	// replace those of the same name.
	Prompts map[string]string
}

// ValidateWorkflow checks the display name, descriptions, executable job configuration and
// resource permissions.
// Executed jobs must fit ordos compute policy once its defaults apply.
// The workflow engine separately validates scheduling rules and references.
func ValidateWorkflow(spec workflow.Spec[Job], limits workflow.Limits, policy compute.Policy, available Available) error {
	refusal := &Refusal{}
	checkName(refusal, "name", spec.Name)
	requireDescription(refusal, "description", spec.Description)
	if available.Variables != nil && len(spec.Defaults.VersionVariables) > 0 {
		available.Variables = append(slices.Clip(available.Variables), slices.Collect(maps.Keys(spec.Defaults.VersionVariables))...)
	}
	checkJobSettings(refusal, "workflow", spec.Defaults, available)
	if err := spec.Defaults.Access.Validate(); err != nil {
		refusal.refuse("access", "valid grants", err.Error())
	}
	checkRoles(refusal, "roles", spec.Defaults.Roles)
	checkPrompts(refusal, "prompts", spec.Prompts)
	prompts := WorkflowPrompts(available.Prompts, spec.Prompts)
	checkPromptUse(refusal, "workflow", spec.Defaults, prompts)
	for _, name := range slices.Sorted(maps.Keys(spec.Jobs)) {
		requireDescription(refusal, "jobs."+shorten(name)+".description", spec.Jobs[name].Description)
		checkPromptUse(refusal, "jobs."+shorten(name), spec.Jobs[name].Spec, prompts)
		checkRoles(refusal, "jobs."+shorten(name)+".roles", spec.Jobs[name].Spec.Roles)
	}
	used := make(map[string]bool)
	for _, step := range spec.Steps {
		field := "steps." + shorten(step.Name)
		requireDescription(refusal, field+".description", step.Description)
		checkJobSettings(refusal, field, step.Defaults, available)
		checkPromptUse(refusal, field, step.Defaults, prompts)
		if err := step.Defaults.Access.Validate(); err != nil {
			refusal.refuse(field+".access", "valid grants", err.Error())
		}
		jobs := slices.Clone(step.Jobs)
		if step.Prepare != nil {
			jobs = append(jobs, *step.Prepare)
		}
		if step.WrapUpJob != nil {
			jobs = append(jobs, *step.WrapUpJob)
		}
		for i, job := range jobs {
			used[job.Name] = true
			where := fmt.Sprintf("%s.jobs[%d]", field, i)
			if step.Prepare != nil && i == len(step.Jobs) {
				where = field + ".before"
			} else if i >= len(step.Jobs) {
				where = field + ".after"
			}
			checkJobConfig(refusal, where, job.Spec, available)
			if err := job.Spec.Access.Validate(); err != nil {
				refusal.refuse(where+".access", "valid grants", err.Error())
			}
			checkJobCeiling(refusal, where+".timeout", job.Timeout, limits)
			checkJobCompute(refusal, where+".compute", job.Spec.Compute, policy)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(spec.Jobs)) {
		if used[name] {
			continue
		}
		where := "jobs." + shorten(name)
		job := ResolvePrompts(spec.Jobs[name].Spec, prompts)
		checkJobCommands(refusal, where, job)
		checkJobSettings(refusal, where, job, available)
		if err := job.Access.Validate(); err != nil {
			refusal.refuse(where+".access", "valid grants", err.Error())
		}
	}
	return refusal.err()
}

// checkPromptUse checks the prompts a declaration names: its context, its
// prompt files and its agent commands' prompts. Resolved jobs carry the same
// names, so they are reported once, where they are written.
func checkPromptUse(refusal *Refusal, field string, job Job, prompts map[string]string) {
	checkPromptReferences(refusal, field+".context", job.Context, prompts)
	for _, path := range slices.Sorted(maps.Keys(job.PromptFiles)) {
		where := field + ".files." + shorten(path)
		if len(job.PromptFiles[path]) == 0 {
			refusal.refuse(where, "text or {prompt: name}", "an empty list")
		}
		checkPromptReferences(refusal, where, job.PromptFiles[path], prompts)
	}
	for index, command := range job.Commands {
		if command.Agent != nil {
			checkPromptReferences(refusal, fmt.Sprintf("%s.commands[%d].prompt", field, index), command.Prompt, prompts)
		}
	}
}

func checkJobConfig(refusal *Refusal, field string, job Job, available Available) {
	if job.Image == "" {
		refusal.refuse(field+".image", "a container image", "nothing")
	}
	checkJobCommands(refusal, field, job)
	checkJobSettings(refusal, field, job, available)
}

// runnerTag is a slug of 1 to 64 characters.
var runnerTag = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

// maxVersionVariableBytes bounds the value of a definitions variable like a
// project variable's.
const maxVersionVariableBytes = 64 << 10

// CheckVersionVariables checks the variables of definitions: names and values
// follow the rules of project variables, and, when the project's names are
// known, no name is also a project variable's.
func CheckVersionVariables(variables map[string]string, projectNames []string) error {
	refusal := &Refusal{}
	for _, name := range slices.Sorted(maps.Keys(variables)) {
		field := "variables." + shorten(name)
		if name == "" || len(name) > 200 || strings.TrimSpace(name) != name || strings.ContainsRune(name, 0) || !utf8.ValidString(name) {
			refusal.refuse(field, "a name of 1 to 200 bytes without surrounding whitespace or NUL", quote(name))
		} else if slices.Contains(projectNames, name) {
			refusal.refuse(field, "a name no project variable uses", quote(name))
		}
		if value := variables[name]; len(value) > maxVersionVariableBytes || strings.ContainsRune(value, 0) || !utf8.ValidString(value) {
			refusal.refuse(field, "UTF-8 text of at most 65536 bytes without NUL", fmt.Sprintf("%d bytes", len(value)))
		}
	}
	return refusal.err()
}

func checkJobCommands(refusal *Refusal, field string, job Job) {
	if len(job.Commands) == 0 {
		refusal.refuse(field+".commands", "at least one shell command", "none")
	}
	for i, command := range job.Commands {
		if err := command.Check(); err != nil {
			refusal.refuse(fmt.Sprintf("%s.commands[%d]", field, i), "a shell, agent or ordosw command", err.Error())
		}
	}
}

func checkJobSettings(refusal *Refusal, field string, job Job, available Available) {
	sources := []struct {
		field, want string
		values      map[string]string
		names       []string
	}{
		{"env", "", job.Env, nil},
		{"env", "an available secret name", job.Secrets, available.Secrets},
		{"env", "an available variable name", job.Variables, available.Variables},
	}
	// Reserve ORDOS_PROMPT so job environment entries cannot replace the command prompt.
	if slices.ContainsFunc(job.Commands, func(c Command) bool { return c.Agent != nil && c.Input == "env" }) {
		for _, source := range sources {
			if _, exists := source.values[protocol.PromptVariable]; exists {
				refusal.refuse(field+"."+source.field,
					protocol.PromptVariable+" reserved for a command's prompt", protocol.PromptVariable)
			}
		}
	}
	for _, source := range sources {
		for _, variable := range protocol.JobVariables {
			if _, exists := source.values[variable]; exists {
				refusal.refuse(field+"."+source.field+"."+variable, "a name other than a job variable set by ordos", quote(variable))
			}
		}
	}
	// One environment variable has one source, so a job cannot depend on which
	// declaration wins.
	for i, source := range sources {
		for _, variable := range slices.Sorted(maps.Keys(source.values)) {
			for _, other := range sources[i+1:] {
				if _, both := other.values[variable]; both {
					refusal.refuse(field+"."+source.field+"."+shorten(variable),
						"one source per environment destination", quote(variable))
				}
			}
			if source.want == "" {
				continue
			}
			if name := source.values[variable]; name == "" || source.names != nil && !slices.Contains(source.names, name) {
				refusal.refuse(field+"."+source.field+"."+shorten(variable), source.want, quote(name))
			}
		}
	}
	for _, list := range []struct {
		field, want string
		declared    []string
		names       []string
	}{
		{"access.read.secrets", "an available secret name", job.Access.Read.Secrets, available.Secrets},
		{"access.read.variables", "an available variable name", job.Access.Read.Variables, available.Variables},
	} {
		for _, name := range list.declared {
			if name == "" || list.names != nil && !slices.Contains(list.names, name) {
				refusal.refuse(field+"."+list.field, list.want, quote(name))
			}
		}
	}
	checkJobFiles(refusal, field, job, available)
	if job.Workdir != "" && (!strings.HasPrefix(job.Workdir, "/") || strings.ContainsAny(job.Workdir, "\x00\n")) {
		refusal.refuse(field+".workdir", "an absolute directory path", quote(job.Workdir))
	}
	for _, tag := range job.RunnerTags {
		if !runnerTag.MatchString(tag) {
			refusal.refuse(field+".runnerTags", "1 to 64 lowercase letters, digits or hyphens", quote(tag))
		}
	}
	_, problems := compute.Parse(job.Compute)
	for _, problem := range problems {
		refusal.refuse(field+".compute."+problem.Field, problem.Want, problem.Got)
	}
}

func checkJobFiles(refusal *Refusal, field string, job Job, available Available) {
	seen := make(map[string]bool)
	checkPath := func(path string) string {
		where := field + ".files." + shorten(path)
		if path == "" || strings.ContainsRune(path, 0) || strings.HasPrefix(path, "~") && !strings.HasPrefix(path, "~/") {
			refusal.refuse(where, "a file path, optionally starting with ~/", quote(path))
		}
		if seen[path] {
			refusal.refuse(where, "one source per file destination", quote(path))
		}
		seen[path] = true
		return where
	}
	for _, file := range job.SecretFiles {
		where := checkPath(file.Path)
		if file.Secret == "" || available.Secrets != nil && !slices.Contains(available.Secrets, file.Secret) {
			refusal.refuse(where, "an available secret name", quote(file.Secret))
		}
	}
	for _, file := range job.VariableFiles {
		where := checkPath(file.Path)
		if file.Variable == "" || available.Variables != nil && !slices.Contains(available.Variables, file.Variable) {
			refusal.refuse(where, "an available variable name", quote(file.Variable))
		}
	}
	for _, path := range slices.Sorted(maps.Keys(job.Files)) {
		checkPath(path)
	}
	for _, path := range slices.Sorted(maps.Keys(job.PromptFiles)) {
		checkPath(path)
	}
	for _, path := range slices.Sorted(maps.Keys(job.ResourceFiles)) {
		where, resource := checkPath(path), job.ResourceFiles[path]
		if _, several := protocol.ResourcePrefix(resource); strings.HasSuffix(path, "/") && !several {
			refusal.refuse(where, "a file path for one resource, or a resource prefix ending with a slash", quote(resource))
		}
		if !available.hasResource(resource) {
			refusal.refuse(where, "a resource of the definitions, or a prefix with a trailing slash that holds some", quote(resource))
		}
	}
}

func (a Available) hasResource(resource string) bool {
	if a.Resources == nil {
		return resource != ""
	}
	prefix, several := protocol.ResourcePrefix(resource)
	if !several {
		return slices.Contains(a.Resources, resource)
	}
	return slices.ContainsFunc(a.Resources, func(key string) bool { return strings.HasPrefix(key, prefix) })
}

// checkJobCompute checks an executed job's resources with the project defaults
// applied. Invalid amounts are reported by checkJobSettings.
func checkJobCompute(refusal *Refusal, field string, declared compute.Resources, policy compute.Policy) {
	if _, problems := compute.Parse(declared); len(problems) > 0 {
		return
	}
	_, problems := compute.Check(compute.Inherit(policy.Defaults, declared), policy.MaximumValues())
	for _, problem := range problems {
		refusal.refuse(field+"."+problem.Field, problem.Want, problem.Got)
	}
}

func checkJobCeiling(refusal *Refusal, field string, timeout workflow.Duration, limits workflow.Limits) {
	if ceiling := limits.MaxJobDuration.AsDuration(); ceiling > 0 && timeout.AsDuration() > ceiling {
		refusal.refuse(field, fmt.Sprintf("at most the project job ceiling of %s", ceiling), timeout.String())
	}
}
