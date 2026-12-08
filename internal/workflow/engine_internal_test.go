package workflow

import (
	"testing"
	"time"
)

// clockStart is a fixed, nonzero origin for deterministic timestamp assertions.
var clockStart = time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)

// project bundles the engine, test store, runtime stub, and manually advanced clock.
type project struct {
	engine  *Engine[string]
	store   *memory
	runtime *stub
	at      time.Time
}

// newProject constructs an empty engine with the given configuration.
func newProject(cfg Config) *project {
	f := &project{store: newMemory(), runtime: &stub{}, at: clockStart}
	f.engine = New[string](f.runtime, f.store, cfg)
	f.engine.now = func() time.Time { return f.at }
	return f
}

// tick advances the test clock without sleeping.
func (f *project) tick(d time.Duration) { f.at = f.at.Add(d) }

// declare registers a workflow or fails the test.
func (f *project) declare(t *testing.T, id string, spec Spec[string]) {
	t.Helper()
	if err := f.engine.AddWorkflow(t.Context(), id, spec); err != nil {
		t.Fatalf("declaring the workflow %s: %v", id, err)
	}
}

// start queues a run for an issue element.
func (f *project) start(t *testing.T, workflowID, element string) Run {
	t.Helper()
	run, err := f.engine.CreateRun(t.Context(), RunRequest{
		WorkflowID: workflowID,
		Element:    Element{Type: "issue", ID: element},
	})
	if err != nil {
		t.Fatalf("creating the run of %s: %v", workflowID, err)
	}
	return run
}

// round executes one scheduling round or fails the test.
func (f *project) round(t *testing.T) {
	t.Helper()
	if err := f.engine.RunScheduler(t.Context()); err != nil {
		t.Fatalf("running the scheduler: %v", err)
	}
}

// run reloads a run's current state.
func (f *project) run(t *testing.T, id string) Run {
	t.Helper()
	run, err := f.engine.GetRun(t.Context(), id)
	if err != nil {
		t.Fatalf("reading the run %s: %v", id, err)
	}
	return run
}

// attempt returns the last-created attempt for a job or fails if none exists.
func (f *project) attempt(t *testing.T, runID, jobName string) JobRun[string] {
	t.Helper()
	page, err := f.engine.ListJobRuns(t.Context(), JobRunQuery{RunID: runID, Limit: maxPage})
	if err != nil {
		t.Fatalf("reading the job runs of %s: %v", runID, err)
	}
	var found JobRun[string]
	for _, attempt := range page.Items {
		if attempt.Spec.JobName == jobName {
			found = attempt
		}
	}
	if found.ID == "" {
		t.Fatalf("run %s has no attempt for job %s", runID, jobName)
	}
	return found
}

// attempts returns a job's attempts, oldest first, within the test's single page.
func (f *project) attempts(t *testing.T, runID, jobName string) []JobRun[string] {
	t.Helper()
	page, err := f.engine.ListJobRuns(t.Context(), JobRunQuery{RunID: runID, Limit: maxPage})
	if err != nil {
		t.Fatalf("reading the job runs of %s: %v", runID, err)
	}
	var found []JobRun[string]
	for _, attempt := range page.Items {
		if attempt.Spec.JobName == jobName {
			found = append(found, attempt)
		}
	}
	return found
}

// history selects events of a kind from the run's first history page.
func (f *project) history(t *testing.T, runID string, kind HistoryKind) []HistoryEntry {
	t.Helper()
	page, err := f.engine.ListRunHistory(t.Context(), runID, HistoryQuery{Limit: maxPage})
	if err != nil {
		t.Fatalf("reading the history of the run %s: %v", runID, err)
	}
	var found []HistoryEntry
	for _, entry := range page.Items {
		if entry.Kind == kind {
			found = append(found, entry)
		}
	}
	return found
}

// kinds returns history event types in order for ordering assertions.
func (f *project) kinds(t *testing.T, runID string) []HistoryKind {
	t.Helper()
	page, err := f.engine.ListRunHistory(t.Context(), runID, HistoryQuery{Limit: maxPage})
	if err != nil {
		t.Fatalf("reading the history of the run %s: %v", runID, err)
	}
	var found []HistoryKind
	for _, entry := range page.Items {
		found = append(found, entry.Kind)
	}
	return found
}

// end reports a terminal result for the job's latest attempt.
func (f *project) end(t *testing.T, runID, jobName string, state JobRunState, result Result) {
	t.Helper()
	attempt := f.attempt(t, runID, jobName)
	if err := f.engine.EndJobRun(t.Context(), attempt.ID, state, result); err != nil {
		t.Fatalf("end attempt for job %s: %v", jobName, err)
	}
}

// oneStep builds a workflow with one step and one non-retrying job.
func oneStep(name, jobName string) Spec[string] {
	return Spec[string]{Steps: []Step[string]{{
		Name: name,
		Jobs: []Job[string]{{Name: jobName, Spec: jobName}},
	}}}
}

// job returns a job that runs once.
func job(name string) Job[string] {
	return Job[string]{Name: name, Spec: name}
}

func TestGetStatus_Counts(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 3})
	f.declare(t, "build", oneStep("compile", "one"))
	running := f.start(t, "build", "one")
	// The shared element keeps the second run queued behind the first.
	f.start(t, "build", "one")
	f.round(t)

	status, err := f.engine.GetStatus(t.Context())
	if err != nil {
		t.Fatalf("reading the status: %v", err)
	}
	want := EngineStatus{Capacity: 3, JobsRunning: 1, RunsRunning: 1, RunsQueued: 1}
	if status != want {
		t.Errorf("want %+v, got %+v", want, status)
	}
	if f.run(t, running.ID).Status.State != RunRunning {
		t.Errorf("started run state = %s, want running", f.run(t, running.ID).Status.State)
	}
}

func TestPause_StopsAdmissionUntilResume(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 2})
	f.declare(t, "build", oneStep("compile", "one"))
	run := f.start(t, "build", "one")

	if err := f.engine.Pause(t.Context()); err != nil {
		t.Fatalf("pausing the engine: %v", err)
	}
	f.round(t)
	if state := f.run(t, run.ID).Status.State; state != RunQueued {
		t.Errorf("run state while engine is paused = %s, want queued", state)
	}

	if err := f.engine.Resume(t.Context()); err != nil {
		t.Fatalf("resuming the engine: %v", err)
	}
	f.round(t)
	if state := f.run(t, run.ID).Status.State; state != RunRunning {
		t.Errorf("run state after engine resume = %s, want running", state)
	}
}

func TestListRunHistory_RequiresLimit(t *testing.T) {
	f := newProject(Config{MaxConcurrentJobs: 1})
	f.declare(t, "build", oneStep("compile", "one"))
	run := f.start(t, "build", "one")

	if _, err := f.engine.ListRunHistory(t.Context(), run.ID, HistoryQuery{}); err == nil {
		t.Fatal("history request without a page limit succeeded")
	}
	page, err := f.engine.ListRunHistory(t.Context(), run.ID, HistoryQuery{Limit: maxPage})
	if err != nil {
		t.Fatalf("reading the history: %v", err)
	}
	if len(page.Items) == 0 || page.Items[0].Kind != HistoryRunCreated {
		t.Errorf("want first history entry to be run-created, got %+v", page.Items)
	}
}

func (f *project) retry(policy RetryPolicy) {
	cfg := f.engine.config()
	cfg.TechnicalRetry = policy
	f.engine.Configure(cfg)
}
