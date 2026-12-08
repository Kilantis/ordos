package workflow

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// refusedFields extracts validation field names or fails if err is not a Refusal.
func refusedFields(t *testing.T, err error) []string {
	t.Helper()
	var refusal *Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("validation error = %v, want *Refusal", err)
	}
	fields := make([]string, 0, len(refusal.Faults))
	for _, fault := range refusal.Faults {
		fields = append(fields, fault.Field)
	}
	return fields
}

func TestCheckWorkflow_AllFaults(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	err := f.engine.CheckWorkflow(t.Context(), "9build", Spec[string]{Steps: []Step[string]{{
		Name: "compile",
		Jobs: []Job[string]{{Name: "1st"}},
	}}})
	fields := refusedFields(t, err)
	want := []string{"id", "steps.compile.jobs.1st.name"}
	if strings.Join(fields, ",") != strings.Join(want, ",") {
		t.Errorf("want the faults %v, got %v", want, fields)
	}
	if lines := strings.Count(err.Error(), "\n") + 1; lines != len(want) {
		t.Errorf("want %d lines of refusal, got %d in %q", len(want), lines, err.Error())
	}
}

func TestCheckWorkflow_ConcurrencyLimits(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	spec := oneStep("compile", "one")
	spec.MaxConcurrentRuns, spec.MaxConcurrentGroupRuns = -1, -2
	fields := refusedFields(t, f.engine.CheckWorkflow(t.Context(), "build", spec))
	if strings.Join(fields, ",") != "max-concurrent-runs,max-concurrent-group-runs" {
		t.Fatalf("negative limits: %v", fields)
	}
	spec.MaxConcurrentRuns, spec.MaxConcurrentGroupRuns = 1, 2
	f.declare(t, "build", spec)
	spec.ConcurrencyGroup = "build"
	spec.MaxConcurrentGroupRuns = 3
	fields = refusedFields(t, f.engine.CheckWorkflow(t.Context(), "release", spec))
	if len(fields) != 1 || fields[0] != "max-concurrent-group-runs" {
		t.Fatalf("group conflict: %v", fields)
	}
	if err := f.engine.CheckWorkflow(t.Context(), "build", spec); err != nil {
		t.Fatalf("replacing sole group member: %v", err)
	}
	spec.MaxConcurrentGroupRuns = 2
	if err := f.engine.CheckWorkflow(t.Context(), "release", spec); err != nil {
		t.Fatalf("matching group limit: %v", err)
	}
}

// Wrap-up participates in the same output-job uniqueness rule as ordinary jobs.
func TestCheckWorkflow_DuplicateOutputJobs(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	mainJob, wrapUp := job("one"), job("other")
	mainJob.SetsOutput, wrapUp.SetsOutput = true, true
	err := f.engine.CheckWorkflow(t.Context(), "build", Spec[string]{Steps: []Step[string]{{
		Name:      "compile",
		Jobs:      []Job[string]{mainJob},
		WrapUpJob: &wrapUp,
	}}})
	if fields := refusedFields(t, err); len(fields) != 1 || fields[0] != "steps.compile.jobs" {
		t.Errorf("validation fields = %v, want [steps.compile.jobs]", fields)
	}
}

func TestCheckWorkflow_MissingDestination(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	spec := oneStep("compile", "one")
	spec.Steps[0].Transitions = []Transition{{On: "done"}}
	err := f.engine.CheckWorkflow(t.Context(), "build", spec)
	if fields := refusedFields(t, err); len(fields) != 1 || fields[0] != "steps.compile.transitions[0]" {
		t.Errorf("validation fields = %v, want [steps.compile.transitions[0].to]", fields)
	}
}

func TestCheckWorkflow_DuplicateAction(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	spec := oneStep("compile", "one")
	spec.Steps[0].Transitions = []Transition{
		{On: "again", Step: "compile"},
		{On: "again", Step: "compile"},
	}
	err := f.engine.CheckWorkflow(t.Context(), "build", spec)
	if fields := refusedFields(t, err); len(fields) != 1 || fields[0] != "steps.compile.transitions[1].on" {
		t.Errorf("validation fields = %v, want [steps.compile.transitions[1].on]", fields)
	}
}

// Reject an impossible job timeout before the enclosing step cuts execution short.
func TestCheckWorkflow_JobExceedsStepTimeout(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1, Limits: Limits{MaxJobDuration: Duration(time.Hour)}})
	spec := oneStep("compile", "one")
	spec.Timeout = Duration(30 * time.Minute)
	spec.Steps[0].Timeout = Duration(20 * time.Minute)
	spec.Steps[0].Jobs[0].Timeout = Duration(25 * time.Minute)
	err := f.engine.CheckWorkflow(t.Context(), "build", spec)
	if fields := refusedFields(t, err); len(fields) != 1 || fields[0] != "steps.compile.jobs.one.timeout" {
		t.Errorf("validation fields = %v, want [steps.compile.jobs.one.timeout]", fields)
	}
	if !strings.Contains(err.Error(), "at most 20m0s") {
		t.Errorf("error %q omits enclosing timeout", err.Error())
	}
}

func TestRetryPolicy_DelayExceedsDefaultMaximum(t *testing.T) {
	policy := RetryPolicy{Attempts: 3, Delay: Duration(6 * time.Minute)}
	if fields := refusedFields(t, policy.Check()); len(fields) != 1 || fields[0] != "technicalRetry.delay" {
		t.Fatalf("fields = %v", fields)
	}
}

func TestCheckWorkflow_MissingWorkflowAndStep(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "deploy", oneStep("push", "one"))
	spec := oneStep("compile", "one")
	spec.Steps[0].Transitions = []Transition{
		{On: "ship", Workflow: "deploy", Step: "nowhere"},
		{On: "audit", Workflow: "audit"},
	}
	err := f.engine.CheckWorkflow(t.Context(), "build", spec)
	want := []string{"steps.compile.transitions[0].step", "steps.compile.transitions[1].workflow"}
	if fields := refusedFields(t, err); strings.Join(fields, ",") != strings.Join(want, ",") {
		t.Errorf("want the faults %v, got %v", want, fields)
	}
}

func TestAddWorkflow_DuplicateID(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "build", oneStep("compile", "one"))
	err := f.engine.AddWorkflow(t.Context(), "build", oneStep("other", "one"))
	if fields := refusedFields(t, err); len(fields) != 1 || fields[0] != "id" {
		t.Errorf("validation fields = %v, want [id]", fields)
	}
	definition, err := f.engine.GetWorkflow(t.Context(), "build")
	if err != nil {
		t.Fatalf("reading the workflow: %v", err)
	}
	if definition.Spec.Steps[0].Name != "compile" {
		t.Errorf("step after duplicate AddWorkflow = %s, want compile", definition.Spec.Steps[0].Name)
	}
}

func TestDeleteWorkflow_ReferencedWorkflow(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "deploy", oneStep("push", "one"))
	spec := oneStep("compile", "one")
	spec.Steps[0].Transitions = []Transition{{On: "ship", Workflow: "deploy"}}
	f.declare(t, "build", spec)

	err := f.engine.DeleteWorkflow(t.Context(), "deploy", 1)
	if fields := refusedFields(t, err); len(fields) != 1 || fields[0] != "workflows.build.steps.compile.transitions[0].workflow" {
		t.Errorf("want incoming transition reported, got fields %v", fields)
	}
}

func TestDeleteWorkflow_UnfinishedRun(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "build", oneStep("compile", "one"))
	run := f.start(t, "build", "one")

	err := f.engine.DeleteWorkflow(t.Context(), "build", 1)
	if fields := refusedFields(t, err); len(fields) != 1 || fields[0] != "id" {
		t.Errorf("validation fields = %v, want [id]", fields)
	}
	if err := f.engine.CancelRun(t.Context(), run.ID); err != nil {
		t.Fatalf("cancelling the run: %v", err)
	}
	if err := f.engine.DeleteWorkflow(t.Context(), "build", 1); err != nil {
		t.Errorf("delete workflow after cancelling its run: %v", err)
	}
}

func TestRetryPolicy_CappedBackoff(t *testing.T) {
	maxDelay := Duration(5 * time.Second)
	policy := RetryPolicy{Attempts: 6, Delay: Duration(time.Second), MaximumDelay: &maxDelay}
	want := []time.Duration{0, 0, time.Second, 2 * time.Second, 4 * time.Second, 5 * time.Second, 5 * time.Second}
	for attempt, delay := range want {
		if got := policy.Wait(attempt); got != delay {
			t.Errorf("attempt %d: want a wait of %s, got %s", attempt, delay, got)
		}
	}
}

func TestRetryPolicy_LargeDelayDoesNotOverflow(t *testing.T) {
	maximum := Duration(1<<63 - 1)
	policy := RetryPolicy{Delay: maximum/2 + 1, MaximumDelay: &maximum}
	if got := policy.Wait(3); got != maximum.AsDuration() {
		t.Errorf("third-attempt delay = %s, want cap %s", got, maximum)
	}
}

// An ordos project's job ceiling does not cap whole workflows; its run timeout does.
func TestCheckWorkflow_ProjectTimeouts(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1, Limits: Limits{
		MaxJobDuration: Duration(10 * time.Minute),
		Run:            Duration(2 * time.Hour),
	}})
	spec := oneStep("compile", "one")
	spec.Timeout = Duration(time.Hour)
	if err := f.engine.CheckWorkflow(t.Context(), "build", spec); err != nil {
		t.Errorf("workflow timeout above job ceiling but below run limit rejected: %v", err)
	}

	spec.Timeout = Duration(3 * time.Hour)
	err := f.engine.CheckWorkflow(t.Context(), "build", spec)
	if fields := refusedFields(t, err); len(fields) != 1 || fields[0] != "timeout" {
		t.Fatalf("validation fields = %v, want [timeout]", fields)
	}
	if want := "field timeout: want at most 2h0m0s (project run limit), got 3h0m0s"; err.Error() != want {
		t.Errorf("want the refusal %q, got %q", want, err.Error())
	}

	spec.Timeout = Duration(time.Hour)
	spec.Steps[0].Jobs[0].Timeout = Duration(30 * time.Minute)
	err = f.engine.CheckWorkflow(t.Context(), "build", spec)
	if fields := refusedFields(t, err); len(fields) != 1 || fields[0] != "steps.compile.jobs.one.timeout" {
		t.Fatalf("validation fields = %v, want [steps.compile.jobs.one.timeout]", fields)
	}
	if want := "at most 10m0s (project job ceiling)"; !strings.Contains(err.Error(), want) {
		t.Errorf("want the refusal to say %q, got %q", want, err.Error())
	}
}

// Only cross-workflow transitions may emit events, and names must be identifiers.
func TestCheckWorkflow_EmittedEvent(t *testing.T) {
	for _, tc := range []struct {
		name   string
		target Transition
		emits  string
	}{
		{"local step", Transition{Step: "compile"}, "reworked"},
		{"explicit current workflow", Transition{Workflow: "build", Step: "compile"}, "reworked"},
		{"invalid event identifier", Transition{Workflow: "release"}, "not an identifier"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newProject(Config{MaxConcurrentJobs: 1})
			f.declare(t, "release", oneStep("ship", "one"))
			err := f.engine.CheckWorkflow(t.Context(), "build", Spec[string]{Steps: []Step[string]{{
				Name:        "compile",
				Jobs:        []Job[string]{job("one")},
				Transitions: []Transition{{On: "rework", Workflow: tc.target.Workflow, Step: tc.target.Step, Emits: tc.emits}},
			}}})
			fields := refusedFields(t, err)
			if len(fields) != 1 || fields[0] != "steps.compile.transitions[0].emits" {
				t.Errorf("validation fields = %v, want [steps.compile.transitions[0].emits]", fields)
			}
		})
	}
}

// Explicit zero disables waiting; nil uses the default cap.
func TestRetryPolicy_ExplicitZeroMaximum(t *testing.T) {
	zero := Duration(0)
	noBackoff := RetryPolicy{Attempts: 4, Delay: Duration(time.Minute), MaximumDelay: &zero}
	if wait := noBackoff.Wait(4); wait != 0 {
		t.Errorf("delay with explicit zero maximum = %s, want zero", wait)
	}
	defaultBackoff := RetryPolicy{Attempts: 4, Delay: Duration(time.Minute)}
	if wait := defaultBackoff.Wait(4); wait != 4*time.Minute {
		t.Errorf("fourth-attempt delay = %s, want 4m0s", wait)
	}
}
