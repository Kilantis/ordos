package workflow

import (
	"slices"
	"testing"
)

// declareReserved registers a workflow the server owns.
func (f *project) declareReserved(t *testing.T, id string, spec Spec[string]) {
	t.Helper()
	f.declare(t, id, spec)
	f.store.reserve(id)
}

// A check must reach its verdict on an ordos project whose admission is closed:
// standby is how an operator stops ordinary work, not how they give up
// diagnosing the installation.
func TestRunScheduler_ReservedWorkRunsWhilePaused(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 2})
	f.declare(t, "build", oneStep("compile", "one"))
	f.declareReserved(t, "ordos-selftest", oneStep("probe", "probe"))
	ordinary := f.start(t, "build", "one")
	reserved := f.start(t, "ordos-selftest", "check")
	if err := f.engine.Pause(t.Context()); err != nil {
		t.Fatalf("pausing the engine: %v", err)
	}

	f.round(t)

	if state := f.run(t, ordinary.ID).Status.State; state != RunQueued {
		t.Errorf("ordinary run state while paused = %s, want queued", state)
	}
	if state := f.attempt(t, reserved.ID, "probe").Status.State; state != JobRunCreating {
		t.Errorf("reserved attempt state while paused = %s, want creating", state)
	}
}

// The reserved attempt uses its own slot, so a saturated project still answers
// and the configured capacity is not exceeded by ordinary work.
func TestRunScheduler_ReservedWorkUsesItsOwnSlot(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "build", oneStep("compile", "one"))
	f.declareReserved(t, "ordos-selftest", oneStep("probe", "probe"))
	f.start(t, "build", "one")
	reserved := f.start(t, "ordos-selftest", "check")

	f.round(t)

	taken, err := f.store.ListTakenSlots(t.Context())
	if err != nil {
		t.Fatalf("reading occupied slots: %v", err)
	}
	slices.Sort(taken)
	if !slices.Equal(taken, []int{ReservedSlot, 1}) {
		t.Errorf("occupied slots = %v, want [%d 1]", taken, ReservedSlot)
	}
	if slot := f.attempt(t, reserved.ID, "probe").Status.Slot; slot != ReservedSlot {
		t.Errorf("reserved attempt slot = %d, want %d", slot, ReservedSlot)
	}
}

// One reserved attempt runs at a time: a second check waits for the lane rather
// than starting containers alongside the first.
func TestRunScheduler_ReservedLaneServesOneAttempt(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 4})
	f.declareReserved(t, "ordos-selftest", oneStep("probe", "probe"))
	first := f.start(t, "ordos-selftest", "one")
	f.round(t)
	second := f.start(t, "ordos-selftest", "two")

	f.round(t)

	if state := f.attempt(t, first.ID, "probe").Status.State; state != JobRunCreating {
		t.Errorf("first reserved attempt state = %s, want creating", state)
	}
	if state := f.run(t, second.ID).Status.State; state != RunQueued {
		t.Errorf("second check run state = %s, want queued behind the reserved lane", state)
	}
}
