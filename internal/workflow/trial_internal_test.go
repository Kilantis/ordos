package workflow

import (
	"errors"
	"reflect"
	"slices"
	"testing"
)

func trialSpec() Spec[string] {
	setup, sum := job("setup"), job("sum")
	return Spec[string]{
		ConcurrencyGroup: "shared", MaxConcurrentRuns: 1, MaxConcurrentGroupRuns: 1,
		Jobs: map[string]Job[string]{"setup": setup, "one": job("one"), "two": job("two"), "sum": sum, "send": job("send")},
		Steps: []Step[string]{
			{Name: "plan", Prepare: &setup, Jobs: []Job[string]{job("one"), job("two")}, WrapUpJob: &sum, Transitions: []Transition{
				{On: "again", Step: "plan"},
				{On: "restart", Workflow: "build", Step: "plan"},
				{On: "deploy", Workflow: "deploy"},
				{On: "tell", Workflow: "notify", Continue: true},
			}},
			{Name: "ship", Jobs: []Job[string]{job("send"), job("one")}},
		},
	}
}

func TestForTrial_KeepsWhatIsTried(t *testing.T) {
	for name, tc := range map[string]struct {
		step, job string
		jobs      []string
	}{
		"workflow":                {"", "", []string{"one", "two", "setup", "sum", "send", "one"}},
		"step":                    {"plan", "", []string{"one", "two", "setup", "sum"}},
		"job":                     {"", "send", []string{"send"}},
		"job before the others":   {"", "setup", []string{"setup"}},
		"job after the others":    {"", "sum", []string{"sum"}},
		"job several steps share": {"ship", "one", []string{"one"}},
	} {
		t.Run(name, func(t *testing.T) {
			declared := trialSpec()
			tried, err := declared.ForTrial("build", tc.step, tc.job)
			if err != nil {
				t.Fatal(err)
			}
			var jobs []string
			for name, job := range tried.StepJobs() {
				jobs = append(jobs, name)
				if _, known := tried.Jobs[name]; !known {
					t.Errorf("%s lost its declaration", name)
				}
				if tc.job != "" && !job.SetsOutput {
					t.Errorf("the only job does not set the action")
				}
			}
			if !slices.Equal(jobs, tc.jobs) {
				t.Errorf("runs %v, want %v", jobs, tc.jobs)
			}
			if tried.ConcurrencyGroup != "" || tried.MaxConcurrentRuns != 0 || tried.MaxConcurrentGroupRuns != 0 {
				t.Errorf("shares the limits of the workflow: %+v", tried)
			}
			if tc.step+tc.job != "" && len(tried.Steps[0].Transitions) != 0 {
				t.Errorf("follows %+v", tried.Steps[0].Transitions)
			}
			if !reflect.DeepEqual(declared, trialSpec()) {
				t.Error("the declaration changed")
			}
		})
	}
	for name, at := range map[string]struct{ step, job, field string }{
		"unknown step":                   {"absent", "", "step"},
		"unknown job":                    {"", "absent", "job"},
		"job of another step":            {"plan", "send", "job"},
		"job several steps run, no step": {"", "one", "step"},
	} {
		var refusal *Refusal
		if _, err := trialSpec().ForTrial("build", at.step, at.job); !errors.As(err, &refusal) || refusal.Faults[0].Field != at.field {
			t.Errorf("%s: %v, want a refusal of %s", name, err, at.field)
		}
	}
}

func TestTrial_StartsNoOtherWorkflow(t *testing.T) {
	for action, want := range map[string]struct {
		state RunState
		step  string
	}{
		"again":   {RunRunning, "plan"},
		"restart": {RunRunning, "plan"},
		"deploy":  {RunSucceeded, "plan"},
		"tell":    {RunRunning, "ship"},
	} {
		t.Run(action, func(t *testing.T) {
			f := newProject(Config{MaxConcurrentJobs: 4})
			spec := trialSpec()
			producer := job("one")
			producer.SetsOutput = true
			spec.Steps[0].Prepare, spec.Steps[0].WrapUpJob, spec.Steps[0].Jobs = nil, nil, []Job[string]{producer}
			spec, err := spec.ForTrial("build", "", "")
			if err != nil {
				t.Fatal(err)
			}
			run, err := f.engine.CreateTrial(t.Context(), "build", spec, nil, Trial{Draft: "draft", Element: Element{Type: "issue", ID: "1"}})
			if err != nil {
				t.Fatal(err)
			}
			if run.Spec.Element != (Element{Type: TrialElementType, ID: run.ID}) || run.Spec.Subject() != (Element{Type: "issue", ID: "1"}) {
				t.Errorf("the trial works on %+v for %+v", run.Spec.Element, run.Spec.Subject())
			}
			f.round(t)
			f.end(t, run.ID, "one", JobRunSucceeded, Result{Action: action})
			f.round(t)
			if got := f.run(t, run.ID).Status; got.State != want.state || got.Step != want.step {
				t.Errorf("after %s the trial is %s at %s, want %s at %s", action, got.State, got.Step, want.state, want.step)
			}
		})
	}
}
