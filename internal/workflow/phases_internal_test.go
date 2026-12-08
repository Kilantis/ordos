package workflow

import "testing"

func TestStep_PrepareRetriesBeforeMainJobs(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 3})
	prepare, wrap := job("prepare"), job("wrap")
	f.retry(RetryPolicy{Attempts: 2})
	f.declare(t, "build", Spec[string]{Steps: []Step[string]{{
		Name: "build", Prepare: &prepare, Jobs: []Job[string]{job("one"), job("two")}, WrapUpJob: &wrap,
	}}})
	run := f.start(t, "build", "item")
	f.round(t)
	if got := f.attempt(t, run.ID, "prepare").Status.State; got != JobRunCreating {
		t.Fatalf("prepare state = %s, want creating", got)
	}
	f.end(t, run.ID, "prepare", JobRunFailed, Result{Failure: Failure{Kind: FailureWorkerLost, ExitCode: 1}})
	for _, name := range []string{"one", "two", "wrap"} {
		if len(f.attempts(t, run.ID, name)) != 0 {
			t.Fatalf("%s started before prepare succeeded", name)
		}
	}
	f.round(t)
	f.end(t, run.ID, "prepare", JobRunSucceeded, Result{})
	f.round(t)
	for _, name := range []string{"one", "two"} {
		if got := f.attempt(t, run.ID, name).Status.State; got != JobRunCreating {
			t.Fatalf("%s state = %s, want creating", name, got)
		}
		f.end(t, run.ID, name, JobRunSucceeded, Result{})
	}
	f.round(t)
	f.end(t, run.ID, "wrap", JobRunSucceeded, Result{})
	if got := f.run(t, run.ID).Status.State; got != RunSucceeded {
		t.Fatalf("run state = %s, want succeeded", got)
	}
}

func TestStep_FailedPhaseBlocksFollowingJobs(t *testing.T) {
	for _, phase := range []string{"prepare", "main"} {
		t.Run(phase, func(t *testing.T) {
			f := newProject(Config{MaxConcurrentJobs: 2})
			prepare, wrap := job("prepare"), job("wrap")
			f.declare(t, "build", Spec[string]{Steps: []Step[string]{{
				Name: "build", Prepare: &prepare, Jobs: []Job[string]{job("main")}, WrapUpJob: &wrap,
			}}})
			run := f.start(t, "build", "item")
			f.round(t)
			if phase == "main" {
				f.end(t, run.ID, "prepare", JobRunSucceeded, Result{})
				f.round(t)
			}
			f.end(t, run.ID, phase, JobRunFailed, Result{Failure: Failure{Kind: FailureExited, ExitCode: 2}})
			if got := f.run(t, run.ID).Status.State; got != RunFailed {
				t.Fatalf("run state = %s, want failed", got)
			}
			if len(f.attempts(t, run.ID, "wrap")) != 0 {
				t.Fatal("wrap-up started after failure")
			}
			if phase == "prepare" && len(f.attempts(t, run.ID, "main")) != 0 {
				t.Fatal("main job started after prepare failure")
			}
		})
	}
}

func TestStep_ActionSelectsTransitionOnlyAfterSuccess(t *testing.T) {
	for _, tc := range []struct {
		name, action, next string
		state              JobRunState
	}{
		{"no action", "", "normal", JobRunSucceeded},
		{"unknown action", "unknown", "normal", JobRunSucceeded},
		{"known action", "review", "review", JobRunSucceeded},
		{"failed with action", "review", "build", JobRunFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newProject(Config{MaxConcurrentJobs: 1})
			output := job("one")
			output.SetsOutput = true
			f.declare(t, "build", Spec[string]{Steps: []Step[string]{
				{Name: "build", Jobs: []Job[string]{output}, Transitions: []Transition{{On: "review", Step: "review"}}},
				{Name: "normal", Jobs: []Job[string]{job("normal")}},
				{Name: "review", Jobs: []Job[string]{job("review")}},
			}})
			run := f.start(t, "build", "item")
			f.round(t)
			f.end(t, run.ID, "one", tc.state, Result{Action: tc.action})
			current := f.run(t, run.ID)
			if current.Status.Step != tc.next {
				t.Fatalf("step = %s, want %s", current.Status.Step, tc.next)
			}
			if tc.state == JobRunFailed && current.Status.State != RunFailed {
				t.Fatalf("run state = %s, want failed", current.Status.State)
			}
		})
	}
}

func TestCheckWorkflow_RequiresNamedTransition(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	spec := oneStep("build", "one")
	spec.Steps[0].Transitions = []Transition{{Step: "build"}}
	if fields := refusedFields(t, f.engine.CheckWorkflow(t.Context(), "build", spec)); len(fields) != 1 || fields[0] != "steps.build.transitions[0].on" {
		t.Fatalf("validation fields = %v, want transition action", fields)
	}
}
