// Package brief writes what ordos tells an agent about its job, before the
// instructions of the job itself.
package brief

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/workflow"
)

// Job is a job as its brief describes it.
type Job struct {
	Project    string
	WorkflowID string
	Workflow   workflow.Spec[definitions.Job]
	// Step and Name place the job in the workflow.
	Step, Name string
	Element    string
	Languages  corpus.Languages
	Spec       definitions.Job
	Grants     []access.Grant
	// Inputs are those the job reads.
	Inputs []Input
}

// Input names an input and says where it comes from.
type Input struct{ Name, From string }

// maxListed and maxNameChars bound a brief, which shares with the prompt what a
// command accepts as an argument.
const (
	maxListed    = 20
	maxNameChars = 200
)

// Text returns the brief of the job.
func (j Job) Text() string {
	step, job := j.place()
	var text strings.Builder
	line := func(format string, values ...any) { fmt.Fprintf(&text, format+"\n", values...) }
	line("# Your job\n")
	line("You run in a job of ordos, which runs the workflows of the project %s.\n", code(j.Project))
	line("- Workflow %s", described(j.WorkflowID, j.Workflow.Name, j.Workflow.Description))
	line("- Step %s", described(step.Name, "", step.Description))
	line("- Job %s", described(job.Name, "", job.Description))
	line("- Element %s", code(j.Element))
	line("- Languages: %s with people, %s for documentation", code(j.Languages.Exchange), code(j.Languages.Documentation))
	line("\n`ordosw brief` prints this text again. `ordosw brief --workflow` lists the steps and\njobs of the workflow.")
	if j.Spec.Access.ReadsInput() {
		line("\n## Inputs\n")
		if inputs := j.inputs(); len(inputs) > 0 {
			line("`ordosw input` prints them.\n")
			for _, input := range inputs {
				line("- %s", input)
			}
		} else {
			line("None.")
		}
	}
	line("\n## What you may use\n")
	for _, grant := range j.grants(step, job.SetsOutput) {
		line("- %s", grant)
	}
	line("")
	if granted := j.Spec.Access.Write; granted.Memory || granted.Files {
		line("What you write to memory and files through `ordosw` belongs to the element.")
	}
	line("If a write returns `unretained`, the change was not saved.")
	return text.String()
}

// WorkflowText lists the steps and jobs of the workflow, and marks those of the
// job.
func (j Job) WorkflowText() string {
	var text strings.Builder
	line := func(format string, values ...any) { fmt.Fprintf(&text, format+"\n", values...) }
	line("# Workflow %s\n", described(j.WorkflowID, j.Workflow.Name, j.Workflow.Description))
	for at, step := range j.Workflow.Steps {
		mark := func(here bool, what string) string {
			if here && step.Name == j.Step {
				return " (" + what + ")"
			}
			return ""
		}
		line("%d. %s%s", at+1, described(step.Name, "", step.Description), mark(true, "current step"))
		for _, job := range jobsOf(step) {
			line("   - %s%s", described(job.Name, "", job.Description), mark(job.Name == j.Name, "your job"))
		}
	}
	return text.String()
}

// place returns the job and its step, with their names alone when the workflow
// does not have them.
func (j Job) place() (workflow.Step[definitions.Job], workflow.Job[definitions.Job]) {
	for _, step := range j.Workflow.Steps {
		if step.Name != j.Step {
			continue
		}
		for _, job := range jobsOf(step) {
			if job.Name == j.Name {
				return step, job
			}
		}
	}
	return workflow.Step[definitions.Job]{Name: j.Step}, workflow.Job[definitions.Job]{Name: j.Name}
}

// jobsOf returns the jobs of a step in the order they run.
func jobsOf(step workflow.Step[definitions.Job]) []workflow.Job[definitions.Job] {
	var jobs []workflow.Job[definitions.Job]
	if step.Prepare != nil {
		jobs = append(jobs, *step.Prepare)
	}
	jobs = append(jobs, step.Jobs...)
	if step.WrapUpJob != nil {
		jobs = append(jobs, *step.WrapUpJob)
	}
	return jobs
}

// inputs groups the inputs that have the same name and origin, and keeps the
// latest groups.
func (j Job) inputs() []string {
	counts := map[Input]int{}
	var distinct []Input
	for _, input := range slices.Backward(j.Inputs) {
		counts[input]++
		if counts[input] == 1 && len(distinct) < maxListed {
			distinct = append(distinct, input)
		}
	}
	slices.Reverse(distinct)
	var lines []string
	if more := len(counts) - maxListed; more > 0 {
		lines = append(lines, fmt.Sprintf("%d older ones", more))
	}
	for _, input := range distinct {
		line := code(input.Name) + ", " + plain(input.From)
		if count := counts[input]; count > 1 {
			line += fmt.Sprintf(", %d times", count)
		}
		lines = append(lines, line)
	}
	return lines
}

// grants says what the access and the roles of a job allow, with the command to
// use for each.
func (j Job) grants(step workflow.Step[definitions.Job], setsOutput bool) []string {
	granted := j.Spec.ContextAccess()
	var lines []string
	add := func(what, command string, allowed ...string) {
		allowed = slices.DeleteFunc(allowed, func(one string) bool { return one == "" })
		if len(allowed) > 0 {
			lines = append(lines, fmt.Sprintf("%s, with `%s`: %s", what, command, strings.Join(allowed, ", ")))
		}
	}
	when := func(allowed bool, what string) string {
		if allowed {
			return what
		}
		return ""
	}
	add("Memory", "ordosw memory", when(granted.ReadsMemory(), "read"), when(granted.Write.Memory, "write"))
	add("Knowledge", "ordosw knowledge", reach("read", granted.KnowledgeRead()), reach("write", granted.KnowledgeWrite()))
	add("Files", "ordosw files", when(granted.ReadsFiles(), "read"), when(granted.Write.Files, "write"))
	add("Files the jobs of this run share", "ordosw scratch", when(granted.ReadsScratch(), "read"), when(granted.Write.Scratch, "write"))
	add("Outputs for the later steps", "ordosw output add", when(granted.Write.Output, "write"))
	if granted.Write.Output && setsOutput {
		var actions []string
		for _, transition := range step.Transitions {
			actions = append(actions, transition.On)
		}
		action := "set the step's action"
		if len(actions) > 0 {
			action += " (transitions for " + listed(actions) + ")"
		}
		add("Step result", "ordosw output action", action)
	}
	add("Element", "ordosw elements", when(granted.Write.Element, "set its title, link and status"))
	add("Entries of the element", "ordosw entries", when(granted.Read.Entries, "read"), when(granted.Write.Entries, "write"))
	add("Cache", "ordosw cache", when(granted.Read.Cache, "read"), when(granted.Write.Cache, "write"))
	add("Secrets", "ordosw secret", listed(granted.Read.Secrets))
	add("Variables", "ordosw variable", listed(granted.Read.Variables))
	add("Parameters", "ordosw parameter", listed(granted.Read.Parameters))
	for _, grant := range j.Grants[:min(len(j.Grants), maxListed)] {
		role := "Role " + code(string(grant.Role))
		if grant.Condition.Prefix != "" {
			role += " under prefix " + code(grant.Condition.Prefix)
		}
		if grant.Condition.ElementType != "" {
			role += " for elements of type " + code(grant.Condition.ElementType)
		}
		caller := access.Caller{Grants: []access.Grant{grant}}
		permissions := listed(caller.Permissions())
		if permissions == "" {
			permissions = "no permissions"
		}
		add(role, "ordos", permissions)
	}
	if more := len(j.Grants) - maxListed; more > 0 {
		lines = append(lines, fmt.Sprintf("%d more roles", more))
	}
	if len(lines) == 0 {
		return []string{"No additional grants"}
	}
	return lines
}

// reach says what a knowledge grant covers: every key when prefixes is nil.
func reach(verb string, prefixes []string) string {
	switch {
	case prefixes == nil:
		return verb
	case len(prefixes) == 0:
		return ""
	}
	return verb + " keys that start with " + listed(prefixes)
}

func listed[T ~string](names []T) string {
	var shown []string
	for _, name := range names[:min(len(names), maxListed)] {
		shown = append(shown, code(string(name)))
	}
	text := strings.Join(shown, ", ")
	if more := len(names) - maxListed; more > 0 {
		text += fmt.Sprintf(" and %d more", more)
	}
	return text
}

func described(id, name, description string) string {
	text := code(id)
	if name != "" {
		text += " (" + plain(name) + ")"
	}
	if description != "" {
		text += ": " + plain(description)
	}
	return text
}

// code quotes a name as Markdown code. A backtick would end it.
func code(text string) string { return "`" + strings.ReplaceAll(plain(text), "`", "'") + "`" }

// plain keeps a text on its line, within maxNameChars.
func plain(text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, text)
	if runes := []rune(text); len(runes) > maxNameChars {
		return string(runes[:maxNameChars]) + "…"
	}
	return text
}
