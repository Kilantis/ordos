package workflow

import (
	"reflect"
	"testing"
)

func TestTransition_EndPreservesOutputAndSkipsRemainingSteps(t *testing.T) {
	for _, action := range []string{"skip", "other"} {
		t.Run(action, func(t *testing.T) {
			f := newProject(Config{MaxConcurrentJobs: 2})
			producer := job("check")
			producer.SetsOutput = true
			f.declare(t, "build", Spec[string]{Steps: []Step[string]{
				{Name: "check", Jobs: []Job[string]{producer}, Transitions: []Transition{{On: "skip", End: true}}},
				{Name: "work", Jobs: []Job[string]{job("work")}},
			}})
			run := f.start(t, "build", "item")
			f.round(t)
			result := Result{Action: action, OutputContent: "summary"}
			f.end(t, run.ID, "check", JobRunSucceeded, result)
			f.round(t)
			current := f.run(t, run.ID)
			if action != "skip" {
				if current.Status.State != RunRunning || current.Status.Step != "work" {
					t.Fatalf("unmatched action should advance: %+v", current.Status)
				}
				return
			}
			if current.Status.State != RunSucceeded || current.Status.Step != "check" || !reflect.DeepEqual(current.Status.Result, result) {
				t.Fatalf("end lost its state or output: %+v", current.Status)
			}
			if len(f.attempts(t, run.ID, "work")) != 0 || len(f.history(t, run.ID, HistoryStepEntered)) != 1 {
				t.Fatal("end entered another step")
			}
			history := f.history(t, run.ID, HistoryTransitionFollowed)
			if len(history) != 1 || history[0].Detail != "skip -> end" || len(f.history(t, run.ID, HistoryRunEnded)) != 1 {
				t.Fatalf("terminal history: %+v", history)
			}
		})
	}
}

func TestTransition_EndWaitsForAfter(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 2})
	after := job("summary")
	after.SetsOutput = true
	f.declare(t, "build", Spec[string]{Steps: []Step[string]{
		{Name: "review", Jobs: []Job[string]{job("one"), job("two")}, WrapUpJob: &after, Transitions: []Transition{{On: "skip", End: true}}},
		{Name: "work", Jobs: []Job[string]{job("work")}},
	}})
	run := f.start(t, "build", "item")
	f.round(t)
	f.end(t, run.ID, "one", JobRunSucceeded, Result{Action: "skip"})
	if f.run(t, run.ID).Status.State != RunRunning {
		t.Fatal("run ended while a parallel job was still running")
	}
	f.end(t, run.ID, "two", JobRunSucceeded, Result{})
	if f.run(t, run.ID).Status.State != RunRunning {
		t.Fatal("run ended before the wrap-up job finished")
	}
	f.end(t, run.ID, "summary", JobRunSucceeded, Result{Action: "skip"})
	if f.run(t, run.ID).Status.State != RunSucceeded || len(f.attempts(t, run.ID, "work")) != 0 {
		t.Fatal("wrap-up job did not end the run")
	}
}

func TestCheckWorkflow_EndRejectsDestinationOptions(t *testing.T) {
	for name, transition := range map[string]Transition{
		"missing":  {On: "skip"},
		"step":     {On: "skip", End: true, Step: "check"},
		"workflow": {On: "skip", End: true, Workflow: "other"},
		"continue": {On: "skip", End: true, Continue: true},
		"emits":    {On: "skip", End: true, Emits: "event"},
		"loop":     {On: "skip", End: true, LoopLimit: 1},
	} {
		t.Run(name, func(t *testing.T) {
			f := newProject(Config{MaxConcurrentJobs: 1})
			spec := oneStep("check", "job")
			spec.Steps[0].Transitions = []Transition{transition}
			if err := f.engine.CheckWorkflow(t.Context(), "build", spec); err == nil {
				t.Fatal("invalid end transition accepted")
			}
		})
	}
}
