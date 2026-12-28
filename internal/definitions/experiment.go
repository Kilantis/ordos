package definitions

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/corpus/entrykey"
	"code.kilantis.com/ordos/internal/workflow"
)

// Variable is a text value of the definitions. A variable of an experiment has
// one value per arm instead, and a run reads the value of the arm it drew.
type Variable struct {
	Value      string
	Experiment string
	// Arms are the values by arm.
	Arms map[string]string
}

// Plain returns a variable with one value.
func Plain(value string) Variable { return Variable{Value: value} }

type armedVariable struct {
	Experiment string            `json:"experiment"`
	Arms       map[string]string `json:"arms"`
}

// MarshalJSON writes a value as text, and the values of an experiment as
// {experiment, arms}.
func (v Variable) MarshalJSON() ([]byte, error) {
	if v.Experiment == "" && v.Arms == nil {
		return json.Marshal(v.Value)
	}
	return json.Marshal(armedVariable{Experiment: v.Experiment, Arms: v.Arms})
}

// UnmarshalJSON reads what MarshalJSON writes. An experiment may be unnamed, or
// miss an arm, in a draft.
func (v *Variable) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) > 0 && data[0] == '"' {
		*v = Variable{}
		return json.Unmarshal(data, &v.Value)
	}
	var armed struct {
		Experiment *string            `json:"experiment"`
		Arms       map[string]*string `json:"arms"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if len(data) == 0 || data[0] != '{' || decoder.Decode(&armed) != nil || armed.Experiment == nil || armed.Arms == nil {
		return errors.New("a variable must be text, quoted when needed, or {experiment: name, arms: {arm: text}}")
	}
	arms := make(map[string]string, len(armed.Arms))
	for arm, value := range armed.Arms {
		if value == nil {
			return fmt.Errorf("arm %q requires a text value", arm)
		}
		arms[arm] = *value
	}
	*v = Variable{Experiment: *armed.Experiment, Arms: arms}
	return nil
}

// values lists the values a run may read.
func (v Variable) values() []string {
	if v.Arms == nil {
		return []string{v.Value}
	}
	return slices.Collect(maps.Values(v.Arms))
}

// Experiment gives the weight of each arm. An arm of weight zero receives no new
// element, and keeps those that already drew it.
type Experiment map[string]int

// maxArmWeight is the largest allowed weight of a single arm.
const maxArmWeight = 1_000_000

// draw picks an arm, each with a probability in proportion to its weight.
func (e Experiment) draw() string {
	var total int64
	for _, weight := range e {
		total += int64(weight)
	}
	at := rand.Int64N(total)
	for _, arm := range slices.Sorted(maps.Keys(e)) {
		if at -= int64(e[arm]); at < 0 {
			return arm
		}
	}
	panic("definitions: an experiment without weight")
}

func (e Experiment) check(refusal *Refusal, field string) {
	var total int64
	for _, arm := range slices.Sorted(maps.Keys(e)) {
		if !entrykey.Slug(arm) {
			refusal.refuse(field+"."+shorten(arm), "an arm named with lowercase letters, digits and single hyphens", quote(arm))
		}
		if weight := e[arm]; weight < 0 || weight > maxArmWeight {
			refusal.refuse(field+"."+shorten(arm), fmt.Sprintf("a weight from 0 to %d", maxArmWeight), fmt.Sprint(weight))
		} else {
			total += int64(weight)
		}
	}
	if total == 0 {
		refusal.refuse(field, "an arm with a weight above 0", "none")
	}
}

// CheckVersionVariables checks the variables and the experiments of
// definitions: names and values follow the rules of project variables, no name
// is also a project variable's when those are known, and each variable of an
// experiment has a value for every arm.
func CheckVersionVariables(defs Definitions, projectNames []string) error {
	refusal := &Refusal{}
	for _, name := range slices.Sorted(maps.Keys(defs.Experiments)) {
		field := "experiments." + shorten(name)
		if !entrykey.Slug(name) {
			refusal.refuse(field, "a name with lowercase letters, digits and single hyphens", quote(name))
		}
		defs.Experiments[name].check(refusal, field)
	}
	for _, name := range slices.Sorted(maps.Keys(defs.Variables)) {
		field, variable := "variables."+shorten(name), defs.Variables[name]
		if name == "" || len(name) > 200 || strings.TrimSpace(name) != name || strings.ContainsRune(name, 0) || !utf8.ValidString(name) {
			refusal.refuse(field, "a name of 1 to 200 bytes without surrounding whitespace or NUL", quote(name))
		} else if slices.Contains(projectNames, name) {
			refusal.refuse(field, "a name no project variable uses", quote(name))
		}
		if variable.Arms == nil {
			checkVariableValue(refusal, field, variable.Value)
			continue
		}
		experiment, declared := defs.Experiments[variable.Experiment]
		if !declared {
			refusal.refuse(field+".experiment", "an experiment of these definitions", quote(variable.Experiment))
		}
		for _, arm := range slices.Sorted(maps.Keys(variable.Arms)) {
			if _, known := experiment[arm]; declared && !known {
				refusal.refuse(field+".arms."+shorten(arm), "an arm of the experiment "+quote(variable.Experiment), quote(arm))
			}
			checkVariableValue(refusal, field+".arms."+shorten(arm), variable.Arms[arm])
		}
		for _, arm := range slices.Sorted(maps.Keys(experiment)) {
			if _, valued := variable.Arms[arm]; !valued {
				refusal.refuse(field+".arms."+shorten(arm), "a value for every arm of the experiment "+quote(variable.Experiment), "nothing")
			}
		}
	}
	return refusal.err()
}

func checkVariableValue(refusal *Refusal, field, value string) {
	if len(value) > maxVersionVariableBytes || strings.ContainsRune(value, 0) || !utf8.ValidString(value) {
		refusal.refuse(field, "UTF-8 text of at most 65536 bytes without NUL", fmt.Sprintf("%d bytes", len(value)))
	}
}

// Experiments returns the experiments a captured workflow reads a variable of,
// until InArms applies the arms of a run.
func Experiments(spec workflow.Spec[Job]) map[string]Experiment {
	// Declarations are validated even when no step uses them. Only executable
	// jobs participate in the experiment.
	if len(spec.Defaults.Experiments) == 0 {
		return nil
	}
	used := make(map[string]Experiment)
	for _, job := range spec.StepJobs() {
		for _, variable := range job.Spec.VersionVariables {
			if experiment, ok := spec.Defaults.Experiments[variable.Experiment]; ok && variable.Arms != nil {
				used[variable.Experiment] = experiment
			}
		}
	}
	return used
}

// DrawArms gives a run an arm of each experiment: the one of kept when the
// experiment still has it, or another drawn by weight.
func DrawArms(experiments map[string]Experiment, kept map[string]string) map[string]string {
	if len(experiments) == 0 {
		return nil
	}
	arms := make(map[string]string, len(experiments))
	for name, experiment := range experiments {
		arm := kept[name]
		if _, exists := experiment[arm]; !exists {
			arm = experiment.draw()
		}
		arms[name] = arm
	}
	return arms
}

// InArms returns the workflow as a run in these arms executes it: each variable
// of an experiment has the value of its arm, and the prompts they choose are
// text.
func InArms(spec workflow.Spec[Job], arms map[string]string) workflow.Spec[Job] {
	if len(spec.Defaults.Experiments) == 0 {
		return spec
	}
	choices := spec.Defaults.PromptChoices
	settle := func(job Job) Job {
		if len(job.VersionVariables) == 0 {
			return job
		}
		job.VersionVariables = maps.Clone(job.VersionVariables)
		for name, variable := range job.VersionVariables {
			if variable.Arms != nil {
				job.VersionVariables[name] = Plain(variable.Arms[arms[variable.Experiment]])
			}
		}
		return job
	}
	spec.Defaults = settle(spec.Defaults)
	variables := spec.Defaults.VersionVariables
	spec.Defaults.Experiments, spec.Defaults.PromptChoices = nil, nil
	return mapStepJobs(spec, func(job Job) Job {
		return ResolvePrompts(settle(job), choices, variables)
	})
}
