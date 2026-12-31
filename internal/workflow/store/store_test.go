//go:build integration

package store_test

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/db"
	_ "code.kilantis.com/ordos/internal/db/driver"
	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

// job is an opaque job specification used to test serialization by the store.
type job struct {
	Image    string   `json:"image"`
	Commands []string `json:"commands"`
}

// began is the creation time shared by test runs.
var began = time.Date(2026, 8, 30, 14, 5, 6, 123456789, time.FixedZone("elsewhere", 2*60*60))

func newStore[J any](t *testing.T, database *db.Database) *workflowstore.Store[J] {
	t.Helper()
	store, err := workflowstore.New[J](database, "", workflow.QueuePolicy{PriorityInterval: time.Minute})
	if err != nil {
		t.Fatalf("construct workflow store: %v", err)
	}
	return store
}

// openStore opens and migrates a store. Reopening reads the persisted data.
func openStore(t *testing.T, path string) *workflowstore.Store[job] {
	t.Helper()
	database, err := db.Open(t.Context(), db.Settings{Path: path})
	if err != nil {
		t.Fatalf("open database %s: %v", path, err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("closing the database %s: %v", path, err)
		}
	})
	name, schema, err := workflowstore.Schema("")
	if err != nil {
		t.Fatalf("read workflow store schema: %v", err)
	}
	if err := database.Migrate(t.Context(), name, schema); err != nil {
		t.Fatalf("migrate database %s: %v", path, err)
	}
	return newStore[job](t, database)
}

// workflowSpec builds a one-step workflow in the given concurrency group.
func workflowSpec(group string) workflow.Spec[job] {
	return workflow.Spec[job]{
		ConcurrencyGroup: group,
		Priority:         2,
		Timeout:          workflow.Duration(30 * time.Minute),
		Steps: []workflow.Step[job]{{
			Name: "compile",
			Jobs: []workflow.Job[job]{{
				Name:    "one",
				Timeout: workflow.Duration(10 * time.Minute),
				Spec:    job{Image: "golang", Commands: []string{"go build ./..."}},
			}},
		}},
	}
}

// queuedRun builds a queued run for the given workflow and element.
func queuedRun(id, workflowID, element string, priority int) workflow.Run {
	return workflow.Run{
		ID: id,
		Spec: workflow.RunSpec{
			WorkflowID: workflowID,
			StartStep:  "compile",
			Element:    workflow.Element{Type: "issue", ID: element},
			Events:     []workflow.Event{{Name: "push", Content: "{}", Key: "body"}},
			Priority:   priority,
		},
		Status: workflow.RunStatus{
			State:        workflow.RunQueued,
			Step:         "compile",
			CreationTime: began,
			Followed: []workflow.FollowedTransition{{
				Workflow: "plan", Step: "draft", Action: "ship",
				Element: workflow.Element{Type: "issue", ID: "481"},
			}},
		},
	}
}

// Reopening preserves job specifications, run inputs and execution progress.
func TestStore_Reopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordos.db")
	spec := workflowSpec("ci")
	run := queuedRun("run-one", "build", "482", 3)

	store := openStore(t, path)
	if err := store.CreateWorkflow(t.Context(), "build", spec); err != nil {
		t.Fatalf("save workflow: %v", err)
	}
	if err := store.CreateRun(t.Context(), run, spec); err != nil {
		t.Fatalf("create run: %v", err)
	}

	reopened := openStore(t, path)
	definition, err := reopened.GetWorkflow(t.Context(), "build")
	if err != nil {
		t.Fatalf("reload workflow: %v", err)
	}
	if !reflect.DeepEqual(definition.Spec, spec) {
		t.Errorf("want the workflow %+v, got %+v", spec, definition.Spec)
	}
	read, err := reopened.GetRun(t.Context(), run.ID)
	if err != nil {
		t.Fatalf("reload run: %v", err)
	}
	if !reflect.DeepEqual(read.Spec, run.Spec) {
		t.Errorf("run spec = %+v, want %+v", read.Spec, run.Spec)
	}
	if !read.Status.CreationTime.Equal(run.Status.CreationTime) {
		t.Errorf("want the run created at %s, got %s", run.Status.CreationTime, read.Status.CreationTime)
	}
	if !read.Status.StartTime.IsZero() || !read.Status.EndTime.IsZero() {
		t.Errorf("queued run has start or end timestamps: %+v", read.Status)
	}
	if !reflect.DeepEqual(read.Status.Followed, run.Status.Followed) {
		t.Errorf("followed transitions changed after reload: %+v", read.Status.Followed)
	}

	// Step entry identifies the activity budget; transition counts bound loops.
	// Both must survive a restart along with the current step.
	entered := began.Add(time.Minute)
	step := "publish"
	passes := []workflow.Pass{{Step: "compile", Action: "again", Times: 2}}
	if err := reopened.StartRun(t.Context(), run.ID, began); err != nil {
		t.Fatalf("start run before step entry: %v", err)
	}
	if err := reopened.EnterStep(t.Context(), workflow.StepStart[job]{RunID: run.ID, Step: step, At: entered, Passes: passes}); err != nil {
		t.Fatalf("record step entry: %v", err)
	}
	advanced, err := openStore(t, path).GetRun(t.Context(), run.ID)
	if err != nil {
		t.Fatalf("reload run after step entry: %v", err)
	}
	if advanced.Status.Step != step || !advanced.Status.StepSince.Equal(entered) {
		t.Errorf("want the run in %s since %s, got %s since %s",
			step, entered, advanced.Status.Step, advanced.Status.StepSince)
	}
	if advanced.Status.StepEntry != 1 {
		t.Errorf("step entry = %d, want 1", advanced.Status.StepEntry)
	}
	if !reflect.DeepEqual(advanced.Status.Passes, passes) {
		t.Errorf("transition counts = %+v, want %+v", advanced.Status.Passes, passes)
	}
}

// Workflows in the same group exclude each other on the same element. A rejected
// start leaves the run queued; another element or group can start independently.
func TestStore_OneRunPerGroupAndElement(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	for _, id := range []string{"build", "audit"} {
		if err := store.CreateWorkflow(t.Context(), id, workflowSpec("ci")); err != nil {
			t.Fatalf("save workflow %s: %v", id, err)
		}
	}
	if err := store.CreateWorkflow(t.Context(), "free", workflowSpec("")); err != nil {
		t.Fatalf("save workflow free: %v", err)
	}
	runs := map[string]workflow.Run{
		"first":     queuedRun("first", "build", "482", 0),
		"of-group":  queuedRun("of-group", "audit", "482", 0),
		"elsewhere": queuedRun("elsewhere", "build", "999", 0),
		"free":      queuedRun("free", "free", "482", 0),
	}
	for _, run := range runs {
		definition, err := store.GetWorkflow(t.Context(), run.Spec.WorkflowID)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.CreateRun(t.Context(), run, definition.Spec); err != nil {
			t.Fatalf("create run %s: %v", run.ID, err)
		}
	}

	if err := store.StartRun(t.Context(), "first", began); err != nil {
		t.Fatalf("start first run: %v", err)
	}
	if err := store.StartRun(t.Context(), "of-group", began); !errors.Is(err, workflow.ErrGroupTaken) {
		t.Errorf("start conflicting run: got %v, want ErrGroupTaken", err)
	}
	if err := store.StartRun(t.Context(), "elsewhere", began); err != nil {
		t.Errorf("start same workflow on another element: %v", err)
	}
	if err := store.StartRun(t.Context(), "free", began); err != nil {
		t.Errorf("start another group on the same element: %v", err)
	}
	refused, err := store.GetRun(t.Context(), "of-group")
	if err != nil {
		t.Fatalf("reload run after rejected start: %v", err)
	}
	if refused.Status.State != workflow.RunQueued || !refused.Status.StartTime.IsZero() {
		t.Errorf("rejected start changed queued run status: %+v", refused.Status)
	}
}

// Pausing a started run retains its lock until the run ends.
func TestStore_PausedRunRetainsLock(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	if err := store.CreateWorkflow(t.Context(), "build", workflowSpec("ci")); err != nil {
		t.Fatalf("writing the workflow: %v", err)
	}
	for _, id := range []string{"first", "second"} {
		if err := store.CreateRun(t.Context(), queuedRun(id, "build", "482", 0), workflowSpec("ci")); err != nil {
			t.Fatalf("writing the run %s: %v", id, err)
		}
	}
	if err := store.StartRun(t.Context(), "first", began); err != nil {
		t.Fatalf("starting the first run: %v", err)
	}
	if err := store.ChangeRunState(t.Context(), "first", workflow.RunRunning, workflow.RunPaused, began); err != nil {
		t.Fatalf("pausing the first run: %v", err)
	}

	if err := store.StartRun(t.Context(), "second", began); !errors.Is(err, workflow.ErrGroupTaken) {
		t.Errorf("start run conflicting with paused run: got %v, want ErrGroupTaken", err)
	}
	if err := store.EndRun(t.Context(), "first", workflow.RunSucceeded, workflow.Result{}, began.Add(time.Minute)); err != nil {
		t.Fatalf("ending the first run: %v", err)
	}
	if err := store.StartRun(t.Context(), "second", began); err != nil {
		t.Errorf("start run after lock release: %v", err)
	}
}

// Pausing a queued run neither conflicts with nor acquires an element lock.
func TestStore_QueuedRunHasNoLock(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	if err := store.CreateWorkflow(t.Context(), "build", workflowSpec("ci")); err != nil {
		t.Fatalf("writing the workflow: %v", err)
	}
	for _, id := range []string{"running", "queued", "contender"} {
		if err := store.CreateRun(t.Context(), queuedRun(id, "build", "482", 0), workflowSpec("ci")); err != nil {
			t.Fatalf("writing the run %s: %v", id, err)
		}
	}
	if err := store.StartRun(t.Context(), "running", began); err != nil {
		t.Fatalf("starting the first run: %v", err)
	}

	if err := store.ChangeRunState(t.Context(), "queued", workflow.RunQueued, workflow.RunPaused, began); err != nil {
		t.Errorf("pause queued run: %v", err)
	}
	if err := store.EndRun(t.Context(), "running", workflow.RunSucceeded, workflow.Result{}, began.Add(time.Minute)); err != nil {
		t.Fatalf("complete running run: %v", err)
	}
	if err := store.StartRun(t.Context(), "contender", began); err != nil {
		t.Errorf("paused queued run unexpectedly blocks another run: %v", err)
	}
}

// Each slot admits one attempt and becomes available when that attempt ends.
func TestStore_OneAttemptPerSlot(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	if err := store.CreateWorkflow(t.Context(), "build", workflowSpec("ci")); err != nil {
		t.Fatalf("writing the workflow: %v", err)
	}
	if err := store.CreateRun(t.Context(), queuedRun("run-one", "build", "482", 0), workflowSpec("ci")); err != nil {
		t.Fatalf("writing the run: %v", err)
	}
	if err := store.StartRun(t.Context(), "run-one", began); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateJobRuns(t.Context(), []workflow.JobRun[job]{
		attempt("first", "run-one"), attempt("second", "run-one"),
	}); err != nil {
		t.Fatalf("writing the attempts: %v", err)
	}

	if err := store.TakeSlot(t.Context(), "first", 1, began); err != nil {
		t.Fatalf("claim first slot: %v", err)
	}
	if err := store.TakeSlot(t.Context(), "second", 1, began); !errors.Is(err, workflow.ErrSlotTaken) {
		t.Errorf("claim occupied slot: got %v, want ErrSlotTaken", err)
	}
	if err := store.TakeSlot(t.Context(), "second", 2, began); err != nil {
		t.Errorf("claim second slot: %v", err)
	}
	taken, err := store.ListTakenSlots(t.Context())
	if err != nil {
		t.Fatalf("list occupied slots: %v", err)
	}
	if len(taken) != 2 {
		t.Errorf("want 2 occupied slots, got %v", taken)
	}

	ended, at := workflow.JobRunSucceeded, began.Add(time.Minute)
	if err := store.UpdateJobRun(t.Context(), "first", workflow.JobRunCreating, workflow.JobRunUpdate{State: &ended, StateSince: &at, EndedAt: &at}); err != nil {
		t.Fatalf("ending the attempt: %v", err)
	}
	taken, err = store.ListTakenSlots(t.Context())
	if err != nil {
		t.Fatalf("list occupied slots after completion: %v", err)
	}
	if len(taken) != 1 || taken[0] != 2 {
		t.Errorf("want only slot 2 occupied after completion, got %v", taken)
	}
}

// An update with a stale expected state must not overwrite a newer state.
func TestStore_StaleAttemptUpdate(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	if err := store.CreateWorkflow(t.Context(), "build", workflowSpec("ci")); err != nil {
		t.Fatalf("writing the workflow: %v", err)
	}
	if err := store.CreateRun(t.Context(), queuedRun("run-one", "build", "482", 0), workflowSpec("ci")); err != nil {
		t.Fatalf("writing the run: %v", err)
	}
	if err := store.StartRun(t.Context(), "run-one", began); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateJobRuns(t.Context(), []workflow.JobRun[job]{attempt("first", "run-one")}); err != nil {
		t.Fatalf("writing the attempt: %v", err)
	}
	if err := store.TakeSlot(t.Context(), "first", 1, began); err != nil {
		t.Fatalf("claim slot: %v", err)
	}

	cancelled := workflow.JobRunCancelled
	err := store.UpdateJobRun(t.Context(), "first", workflow.JobRunQueued, workflow.JobRunUpdate{State: &cancelled, StateSince: &began})
	if !errors.Is(err, workflow.ErrJobRunMoved) {
		t.Errorf("stale attempt update: got %v, want ErrJobRunMoved", err)
	}
	jobRun, err := store.GetJobRun(t.Context(), "first")
	if err != nil {
		t.Fatalf("reading the attempt: %v", err)
	}
	if jobRun.Status.State != workflow.JobRunCreating {
		t.Errorf("stale update changed attempt state to %s", jobRun.Status.State)
	}
	if err := store.UpdateJobRun(t.Context(), "first", workflow.JobRunCreating, workflow.JobRunUpdate{State: &cancelled, StateSince: &began}); err != nil {
		t.Errorf("update attempt with current expected state: %v", err)
	}
}

// Queue order combines priority with waiting time and breaks ties by arrival.
func TestStore_QueuePriorityAndArrival(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	if err := store.CreateWorkflow(t.Context(), "build", workflowSpec("ci")); err != nil {
		t.Fatalf("writing the workflow: %v", err)
	}
	// Each priority point offsets one minute. Ten extra minutes outweigh
	// the urgent run's five points. Arrival orders the two ordinary runs.
	runs := []workflow.Run{
		queuedRun("urgent", "build", "1", 5),
		queuedRun("old", "build", "2", 0),
		queuedRun("later", "build", "3", 0),
	}
	runs[0].Status.CreationTime = began.Add(10 * time.Minute)
	runs[2].Status.CreationTime = began.Add(time.Second)
	for _, run := range runs {
		if err := store.CreateRun(t.Context(), run, workflowSpec("ci")); err != nil {
			t.Fatalf("writing the run %s: %v", run.ID, err)
		}
	}

	read, err := store.ListStartableRuns(t.Context(), began.Add(time.Hour), 10)
	if err != nil {
		t.Fatalf("reading the queue: %v", err)
	}
	var order []string
	for _, run := range read {
		order = append(order, run.ID)
	}
	want := []string{"old", "later", "urgent"}
	if !reflect.DeepEqual(order, want) {
		t.Errorf("want the queue %v, got %v", want, order)
	}
}

func TestStore_OccupiedGroupExcludedBeforeLimit(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	for _, id := range []string{"build", "other"} {
		if err := store.CreateWorkflow(t.Context(), id, workflowSpec("shared")); err != nil {
			t.Fatal(err)
		}
	}
	// The live definitions share a group. Runs retain the group captured when
	// created, including an older definition of "other" with an independent group.
	for _, fixture := range []struct{ id, workflow, element, group string }{
		{"active", "build", "482", "shared"},
		{"blocked", "other", "482", "shared"},
		{"eligible", "other", "482", "independent"},
		{"another-element", "build", "483", "shared"},
	} {
		if err := store.CreateRun(t.Context(), queuedRun(fixture.id, fixture.workflow, fixture.element, 0), workflowSpec(fixture.group)); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.StartRun(t.Context(), "active", began); err != nil {
		t.Fatal(err)
	}
	for _, state := range []workflow.RunState{workflow.RunRunning, workflow.RunPaused} {
		if state == workflow.RunPaused {
			if err := store.ChangeRunState(t.Context(), "active", workflow.RunRunning, state, began); err != nil {
				t.Fatal(err)
			}
		}
		runs, err := store.ListStartableRuns(t.Context(), began, 1)
		if err != nil || len(runs) != 1 || runs[0].ID != "eligible" {
			t.Fatalf("candidate while holder is %s: %+v, %v", state, runs, err)
		}
		runs, err = store.ListStartableRuns(t.Context(), began, 2)
		if err != nil || len(runs) != 2 || runs[1].ID != "another-element" {
			t.Fatalf("independent element excluded: %+v, %v", runs, err)
		}
	}
	if err := store.EndRun(t.Context(), "active", workflow.RunSucceeded, workflow.Result{}, began); err != nil {
		t.Fatal(err)
	}
	runs, err := store.ListStartableRuns(t.Context(), began, 1)
	if err != nil || len(runs) != 1 || runs[0].ID != "blocked" {
		t.Fatalf("released group did not rejoin queue: %+v, %v", runs, err)
	}
}

// Attempts are eligible only while their run is running and their retry delay
// has elapsed.
func TestStore_AttemptEligibility(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	if err := store.CreateWorkflow(t.Context(), "build", workflowSpec("ci")); err != nil {
		t.Fatalf("writing the workflow: %v", err)
	}
	for _, id := range []string{"running", "queued"} {
		if err := store.CreateRun(t.Context(), queuedRun(id, "build", id, 0), workflowSpec("ci")); err != nil {
			t.Fatalf("writing the run %s: %v", id, err)
		}
	}
	if err := store.StartRun(t.Context(), "running", began); err != nil {
		t.Fatalf("starting the run: %v", err)
	}
	ready := attempt("ready", "running")
	later := attempt("delayed", "running")
	later.Status.StartNotBefore = began.Add(time.Minute)
	if err := store.CreateJobRuns(t.Context(), []workflow.JobRun[job]{
		ready, later, attempt("queued-parent", "queued"),
	}); err != nil {
		t.Fatalf("writing the attempts: %v", err)
	}

	read, err := store.ListStartableJobRuns(t.Context(), began, 10)
	if err != nil {
		t.Fatalf("reading the attempts that could start: %v", err)
	}
	if len(read) != 1 || read[0].ID != "ready" {
		t.Fatalf("want only the ready attempt, got %+v", read)
	}
	if read[0].Spec.Job.Image != "golang" {
		t.Errorf("loaded attempt lost its job specification: %+v", read[0].Spec.Job)
	}

	read, err = store.ListStartableJobRuns(t.Context(), began.Add(2*time.Minute), 10)
	if err != nil {
		t.Fatalf("reading the attempts that could start: %v", err)
	}
	if len(read) != 2 {
		t.Errorf("want 2 eligible attempts after retry delay, got %d", len(read))
	}
}

// Paused workflows must be filtered before pagination so their runs and attempts
// do not consume space in a scheduler batch.
func TestStore_PausedWorkflowExcluded(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	for _, id := range []string{"paused", "active"} {
		if err := store.CreateWorkflow(t.Context(), id, workflowSpec("")); err != nil {
			t.Fatalf("writing the workflow %s: %v", id, err)
		}
	}
	if err := store.CreateRun(t.Context(), queuedRun("paused-workflow-run", "paused", "482", 0), workflowSpec("")); err != nil {
		t.Fatalf("writing the run of the paused workflow: %v", err)
	}
	if err := store.CreateRun(t.Context(), queuedRun("paused-queued-run", "paused", "483", 0), workflowSpec("")); err != nil {
		t.Fatalf("writing the queued run of the paused workflow: %v", err)
	}
	if err := store.CreateRun(t.Context(), queuedRun("active-run", "active", "482", 0), workflowSpec("")); err != nil {
		t.Fatalf("create run of active workflow: %v", err)
	}
	if err := store.StartRun(t.Context(), "paused-workflow-run", began); err != nil {
		t.Fatalf("starting the run: %v", err)
	}
	if err := store.CreateJobRuns(t.Context(), []workflow.JobRun[job]{attempt("first", "paused-workflow-run")}); err != nil {
		t.Fatalf("writing the attempt: %v", err)
	}

	if err := store.SetWorkflowPaused(t.Context(), "paused", true, began); err != nil {
		t.Fatalf("pausing the workflow: %v", err)
	}
	runs, err := store.ListStartableRuns(t.Context(), began, 1)
	if err != nil {
		t.Fatalf("reading the queue: %v", err)
	}
	if len(runs) != 1 || runs[0].ID != "active-run" {
		t.Errorf("want only the active workflow's run eligible, got %+v", runs)
	}
	attempts, err := store.ListStartableJobRuns(t.Context(), began, 10)
	if err != nil {
		t.Fatalf("reading the attempts that could start: %v", err)
	}
	if len(attempts) != 0 {
		t.Errorf("want no attempt of a paused workflow, got %+v", attempts)
	}
}

// maxContent is the test's event-content limit. The store enforces the value
// supplied by its caller; the engine chooses its own policy.
const maxContent = 1 << 20

// Appending enforces both queue membership and the total content limit.
func TestStore_AdmissionContentLimit(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	if err := store.CreateWorkflow(t.Context(), "build", workflowSpec("ci")); err != nil {
		t.Fatalf("writing the workflow: %v", err)
	}
	initial := admission("run-one", "first")
	if _, err := store.AdmitRun(t.Context(), initial); err != nil {
		t.Fatalf("writing the run: %v", err)
	}

	joined := workflow.Event{Name: "push", Content: "again", Key: "second"}
	request := admission("unused", "second")
	request.Run.Spec.Events = []workflow.Event{joined}
	request.MaxContent = maxContent
	if _, err := store.AdmitRun(t.Context(), request); err != nil {
		t.Fatalf("append event: %v", err)
	}
	run, err := store.GetRun(t.Context(), "run-one")
	if err != nil {
		t.Fatalf("reading the run: %v", err)
	}
	if len(run.Spec.Events) != 2 || run.Spec.Events[1] != joined {
		t.Errorf("want new event appended after existing event, got %+v", run.Spec.Events)
	}

	full := workflow.Event{Name: "push", Content: strings.Repeat("x", maxContent)}
	request.Identity = &workflow.Admission{Key: "oversized", Fingerprint: "oversized-body"}
	request.Run.Spec.Events = []workflow.Event{full}
	if _, err := store.AdmitRun(t.Context(), request); !errors.Is(err, workflow.ErrRunFull) {
		t.Errorf("append oversized event: got %v, want ErrRunFull", err)
	}
	read, err := store.GetRun(t.Context(), "run-one")
	if err != nil {
		t.Fatalf("reading the run: %v", err)
	}
	if len(read.Spec.Events) != 2 {
		t.Errorf("rejected append changed event count to %d", len(read.Spec.Events))
	}

	if _, err := store.GetAdmission(t.Context(), *request.Identity); !errors.Is(err, workflow.ErrNoAdmission) {
		t.Errorf("rejected append reserved delivery: %v", err)
	}
}

// Following cursors returns every run exactly once in insertion order.
func TestStore_RunPagination(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	if err := store.CreateWorkflow(t.Context(), "build", workflowSpec("ci")); err != nil {
		t.Fatalf("writing the workflow: %v", err)
	}
	for _, id := range []string{"one", "two", "three", "four", "five"} {
		if err := store.CreateRun(t.Context(), queuedRun(id, "build", id, 0), workflowSpec("ci")); err != nil {
			t.Fatalf("writing the run %s: %v", id, err)
		}
	}

	var read []string
	q := workflow.RunQuery{WorkflowID: "build", Limit: 2}
	for pages := 0; ; pages++ {
		if pages > 5 {
			t.Fatal("pagination did not terminate")
		}
		page, err := store.ListRuns(t.Context(), q)
		if err != nil {
			t.Fatalf("reading a page of runs: %v", err)
		}
		for _, run := range page.Items {
			read = append(read, run.ID)
		}
		if page.Next == "" {
			break
		}
		q.Cursor = page.Next
	}
	want := []string{"one", "two", "three", "four", "five"}
	if !reflect.DeepEqual(read, want) {
		t.Errorf("want every run once, in the order they were written, got %v", read)
	}
}

// History preserves insertion order and supports filtering by kind.
func TestStore_HistoryOrderAndFilter(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	entries := []workflow.HistoryEntry{
		{At: began, Kind: workflow.HistoryRunCreated, Step: "compile"},
		{At: began.Add(time.Second), Kind: workflow.HistoryRunStarted, Step: "compile"},
		{At: began.Add(2 * time.Second), Kind: workflow.HistoryJobRunCreated, Step: "compile", JobRunID: "first", Detail: "one"},
	}
	for _, entry := range entries {
		if err := store.AppendHistory(t.Context(), "run-one", entry); err != nil {
			t.Fatalf("append history entry: %v", err)
		}
	}

	page, err := store.ListHistory(t.Context(), "run-one", workflow.HistoryQuery{Limit: 10})
	if err != nil {
		t.Fatalf("reading the history: %v", err)
	}
	if len(page.Items) != 3 {
		t.Fatalf("history entry count = %d, want 3", len(page.Items))
	}
	for i, entry := range page.Items {
		if entry.Kind != entries[i].Kind || !entry.At.Equal(entries[i].At) {
			t.Errorf("history entry %d: want %+v, got %+v", i, entries[i], entry)
		}
	}
	page, err = store.ListHistory(t.Context(), "run-one", workflow.HistoryQuery{
		Kinds: []workflow.HistoryKind{workflow.HistoryJobRunCreated},
		Limit: 10,
	})
	if err != nil {
		t.Fatalf("reading the history of one kind: %v", err)
	}
	if len(page.Items) != 1 || page.Items[0].JobRunID != "first" {
		t.Errorf("want only job-run-created entry, got %+v", page.Items)
	}
}

// Entry numbers distinguish repeated visits to the same step in history.
func TestStore_HistoryStepEntries(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	entries := []workflow.HistoryEntry{
		{At: began, Kind: workflow.HistoryRunCreated, Step: "compile"},
		{At: began.Add(time.Second), Kind: workflow.HistoryStepEntered, Step: "compile", StepEntry: 1},
		{At: began.Add(2 * time.Second), Kind: workflow.HistoryStepEntered, Step: "compile", StepEntry: 2},
	}
	for _, entry := range entries {
		if err := store.AppendHistory(t.Context(), "run-one", entry); err != nil {
			t.Fatalf("append history entry: %v", err)
		}
	}

	page, err := store.ListHistory(t.Context(), "run-one", workflow.HistoryQuery{Limit: 10})
	if err != nil {
		t.Fatalf("reading the history: %v", err)
	}
	if len(page.Items) != 3 {
		t.Fatalf("history entry count = %d, want 3", len(page.Items))
	}
	for i, entry := range page.Items {
		if entry.StepEntry != entries[i].StepEntry {
			t.Errorf("history entry %d: StepEntry = %d, want %d", i, entry.StepEntry, entries[i].StepEntry)
		}
	}
}

func TestStore_SetWorkflowPaused(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	if err := store.SetWorkflowPaused(t.Context(), "missing", true, began); !errors.Is(err, workflow.ErrNoWorkflow) {
		t.Fatalf("pause missing workflow: got %v, want ErrNoWorkflow", err)
	}
	if err := store.CreateWorkflow(t.Context(), "build", workflowSpec("ci")); err != nil {
		t.Fatal(err)
	}
	// Repeating a pause succeeds; resuming clears it without changing the spec.
	for _, paused := range []bool{true, true, false} {
		if err := store.SetWorkflowPaused(t.Context(), "build", paused, began); err != nil {
			t.Fatal(err)
		}
		stored, err := store.GetWorkflow(t.Context(), "build")
		if err != nil {
			t.Fatal(err)
		}
		if stored.Status.Paused != paused {
			t.Errorf("paused = %v, want %v", stored.Status.Paused, paused)
		}
		if !reflect.DeepEqual(stored.Spec, workflowSpec("ci")) {
			t.Errorf("pause update changed workflow spec: %+v", stored.Spec)
		}
	}
}

// The engine starts unpaused and preserves a pause across reopening.
func TestStore_PausePersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordos.db")
	store := openStore(t, path)
	paused, err := store.IsPaused(t.Context())
	if err != nil {
		t.Fatalf("reading whether the engine is paused: %v", err)
	}
	if paused {
		t.Error("new store is paused, want unpaused default")
	}
	if err := store.SetPaused(t.Context(), true, began); err != nil {
		t.Fatalf("pausing the engine: %v", err)
	}

	reopened := openStore(t, path)
	paused, err = reopened.IsPaused(t.Context())
	if err != nil {
		t.Fatalf("reading whether the engine is paused: %v", err)
	}
	if !paused {
		t.Error("engine pause status lost after reopening")
	}
}

// Missing records return the corresponding domain error.
func TestStore_MissingRecords(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	if _, err := store.GetWorkflow(t.Context(), "build"); !errors.Is(err, workflow.ErrNoWorkflow) {
		t.Errorf("get missing workflow: got %v, want ErrNoWorkflow", err)
	}
	if _, err := store.GetRun(t.Context(), "run-one"); !errors.Is(err, workflow.ErrNoRun) {
		t.Errorf("get missing run: got %v, want ErrNoRun", err)
	}
	if _, err := store.GetJobRun(t.Context(), "first"); !errors.Is(err, workflow.ErrNoJobRun) {
		t.Errorf("get missing attempt: got %v, want ErrNoJobRun", err)
	}
}

// Attempts are unique per job, attempt number and step entry. This prevents two
// schedulers from creating the same retry while allowing later loop iterations.
func TestStore_OneRowPerAttempt(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	if err := store.CreateWorkflow(t.Context(), "build", workflowSpec("ci")); err != nil {
		t.Fatalf("writing the workflow: %v", err)
	}
	if err := store.CreateRun(t.Context(), queuedRun("run-one", "build", "482", 0), workflowSpec("ci")); err != nil {
		t.Fatalf("writing the run: %v", err)
	}
	if err := store.CreateJobRuns(t.Context(), []workflow.JobRun[job]{attempt("first", "run-one")}); err != nil {
		t.Fatalf("create attempt: %v", err)
	}

	// A duplicate with a different ID must roll back the entire batch,
	// including the unrelated attempt.
	duplicate := attempt("second", "run-one")
	duplicate.Spec.JobName = "first"
	unrelated := attempt("unrelated", "run-one")
	err := store.CreateJobRuns(t.Context(), []workflow.JobRun[job]{unrelated, duplicate})
	if !errors.Is(err, workflow.ErrJobRunTaken) {
		t.Errorf("create duplicate attempt: got %v, want ErrJobRunTaken", err)
	}
	read, err := store.ListJobRuns(t.Context(), workflow.JobRunQuery{RunID: "run-one", Limit: 10})
	if err != nil {
		t.Fatalf("reading the attempts: %v", err)
	}
	if len(read.Items) != 1 || read.Items[0].ID != "first" {
		t.Errorf("rejected batch changed stored attempts: %+v", read.Items)
	}

	// The same job can run again under a new step entry.
	looped := attempt("looped", "run-one")
	looped.Spec.JobName = "first"
	looped.Spec.StepEntry = 2
	if err := store.CreateJobRuns(t.Context(), []workflow.JobRun[job]{looped}); err != nil {
		t.Errorf("create attempt for a new step entry: %v", err)
	}
}

// A stale step entry must not overwrite the current step, timestamp or counts.
func TestStore_StaleStepEntry(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	if err := store.CreateWorkflow(t.Context(), "build", workflowSpec("ci")); err != nil {
		t.Fatalf("writing the workflow: %v", err)
	}
	if err := store.CreateRun(t.Context(), queuedRun("run-one", "build", "482", 0), workflowSpec("ci")); err != nil {
		t.Fatalf("writing the run: %v", err)
	}
	entered := began.Add(time.Minute)
	passes := []workflow.Pass{{Step: "compile", Action: "again", Times: 1}}
	if err := store.StartRun(t.Context(), "run-one", began); err != nil {
		t.Fatalf("start run: %v", err)
	}
	if err := store.EnterStep(t.Context(), workflow.StepStart[job]{RunID: "run-one", Step: "publish", At: entered, Passes: passes}); err != nil {
		t.Fatalf("enter step: %v", err)
	}

	// Simulate another scheduler acting on the old entry number.
	stale := attempt("stale", "run-one")
	stale.Spec.StepName = "publish"
	err := store.EnterStep(t.Context(), workflow.StepStart[job]{RunID: "run-one", Step: "publish", At: entered.Add(time.Second),
		Passes: []workflow.Pass{{Step: "compile", Action: "again", Times: 1}}, JobRuns: []workflow.JobRun[job]{stale}})
	if !errors.Is(err, workflow.ErrRunMoved) {
		t.Errorf("enter step with stale entry number: got %v, want ErrRunMoved", err)
	}
	if _, err := store.GetJobRun(t.Context(), stale.ID); !errors.Is(err, workflow.ErrNoJobRun) {
		t.Errorf("stale entry inserted an attempt: %v", err)
	}
	read, err := store.GetRun(t.Context(), "run-one")
	if err != nil {
		t.Fatalf("reading the run: %v", err)
	}
	if read.Status.StepEntry != 1 || !read.Status.StepSince.Equal(entered) {
		t.Errorf("want original entry 1 since %s, got entry %d since %s",
			entered, read.Status.StepEntry, read.Status.StepSince)
	}
	if !reflect.DeepEqual(read.Status.Passes, passes) {
		t.Errorf("transition counts = %+v, want preserved counts %+v", read.Status.Passes, passes)
	}

	// An update using the current entry succeeds and nil passes preserve counts.
	if err := store.EnterStep(t.Context(), workflow.StepStart[job]{RunID: "run-one", ExpectedEntry: 1, Step: "sign", At: entered.Add(time.Minute)}); err != nil {
		t.Fatalf("enter next step: %v", err)
	}
	read, err = store.GetRun(t.Context(), "run-one")
	if err != nil {
		t.Fatalf("reading the run: %v", err)
	}
	if read.Status.Step != "sign" || read.Status.StepEntry != 2 {
		t.Errorf("want the run in sign at its second entry, got %s at %d", read.Status.Step, read.Status.StepEntry)
	}
	if !reflect.DeepEqual(read.Status.Passes, passes) {
		t.Errorf("transition counts after nil update = %+v, want %+v", read.Status.Passes, passes)
	}
}

// A later insert failure rolls back the visit and earlier inserts together.
func TestStore_EnterStepRollsBackAttemptConflict(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	if err := store.CreateWorkflow(t.Context(), "build", workflowSpec("ci")); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateRun(t.Context(), queuedRun("run-one", "build", "482", 0), workflowSpec("ci")); err != nil {
		t.Fatal(err)
	}
	if err := store.StartRun(t.Context(), "run-one", began); err != nil {
		t.Fatal(err)
	}
	existing := attempt("existing", "run-one")
	if err := store.CreateJobRuns(t.Context(), []workflow.JobRun[job]{existing}); err != nil {
		t.Fatal(err)
	}
	before, err := store.GetRun(t.Context(), "run-one")
	if err != nil {
		t.Fatal(err)
	}
	err = store.EnterStep(t.Context(), workflow.StepStart[job]{
		RunID: "run-one", Step: "compile", At: began.Add(time.Minute),
		Passes:  []workflow.Pass{{Step: "compile", Action: "again", Times: 1}},
		JobRuns: []workflow.JobRun[job]{attempt("new", "run-one"), existing},
	})
	if !errors.Is(err, workflow.ErrJobRunTaken) {
		t.Fatalf("conflicting attempt: got %v, want ErrJobRunTaken", err)
	}
	after, err := store.GetRun(t.Context(), "run-one")
	if err != nil || !reflect.DeepEqual(after.Status, before.Status) {
		t.Errorf("failed entry changed run: before %+v, after %+v, error %v", before.Status, after.Status, err)
	}
	if _, err := store.GetJobRun(t.Context(), "new"); !errors.Is(err, workflow.ErrNoJobRun) {
		t.Errorf("earlier insert survived rollback: %v", err)
	}
	// Retrying without the conflicting attempt atomically publishes both pieces.
	if err := store.EnterStep(t.Context(), workflow.StepStart[job]{RunID: "run-one", Step: "compile", At: began,
		JobRuns: []workflow.JobRun[job]{attempt("new", "run-one")}}); err != nil {
		t.Fatalf("retrying step entry: %v", err)
	}
	if _, err := store.GetJobRun(t.Context(), "new"); err != nil {
		t.Fatalf("reading initial attempt after success: %v", err)
	}
	committed, err := store.GetRun(t.Context(), "run-one")
	if err != nil || committed.Status.StepEntry != 1 {
		t.Fatalf("initial attempt persisted without its visit: %+v, error %v", committed.Status, err)
	}
}

func TestStore_EnterStepRequiresRunningRun(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	if err := store.CreateWorkflow(t.Context(), "build", workflowSpec("ci")); err != nil {
		t.Fatal(err)
	}
	for _, state := range []workflow.RunState{workflow.RunQueued, workflow.RunPaused, workflow.RunSucceeded} {
		id := string(state)
		run := queuedRun(id, "build", "482", 0)
		run.Status.State = state
		if err := store.CreateRun(t.Context(), run, workflowSpec("ci")); err != nil {
			t.Fatal(err)
		}
		before, err := store.GetRun(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		err = store.EnterStep(t.Context(), workflow.StepStart[job]{RunID: id, Step: "compile", At: began,
			JobRuns: []workflow.JobRun[job]{attempt(id, id)}})
		if !errors.Is(err, workflow.ErrRunMoved) {
			t.Errorf("enter step on %s run: got %v, want ErrRunMoved", state, err)
		}
		stored, err := store.GetRun(t.Context(), id)
		if err != nil || !reflect.DeepEqual(stored.Status, before.Status) {
			t.Errorf("rejected entry changed %s run: %+v, error %v", state, stored.Status, err)
		}
		if _, err := store.GetJobRun(t.Context(), id); !errors.Is(err, workflow.ErrNoJobRun) {
			t.Errorf("rejected entry created %s attempt: %v", state, err)
		}
	}
	if err := store.EnterStep(t.Context(), workflow.StepStart[job]{RunID: "missing", Step: "compile", At: began}); !errors.Is(err, workflow.ErrNoRun) {
		t.Errorf("enter missing run: got %v, want ErrNoRun", err)
	}
}

func TestStore_EnterStepRollsBackEncodingFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordos.db")
	store := openStore(t, path)
	if err := store.CreateWorkflow(t.Context(), "build", workflowSpec("ci")); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateRun(t.Context(), queuedRun("run-one", "build", "482", 0), workflowSpec("ci")); err != nil {
		t.Fatal(err)
	}
	if err := store.StartRun(t.Context(), "run-one", began); err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(t.Context(), db.Settings{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	generic := newStore[any](t, database)
	first := workflow.JobRun[any]{ID: "first", Spec: workflow.JobRunSpec[any]{
		RunID: "run-one", WorkflowID: "build", StepName: "compile", StepEntry: 1, JobName: "first", Attempt: 1, Job: "valid"},
		Status: workflow.JobRunStatus{State: workflow.JobRunQueued, StateSince: began}}
	second := first
	second.ID, second.Spec.JobName, second.Spec.Job = "second", "second", make(chan int)
	err = generic.EnterStep(t.Context(), workflow.StepStart[any]{RunID: "run-one", Step: "compile", At: began,
		JobRuns: []workflow.JobRun[any]{first, second}})
	var unsupported *json.UnsupportedTypeError
	if !errors.As(err, &unsupported) || !strings.Contains(err.Error(), "second") {
		t.Fatalf("encoding unsupported job: got %v, want failure identifying second attempt", err)
	}
	run, err := store.GetRun(t.Context(), "run-one")
	if err != nil || run.Status.StepEntry != 0 || !run.Status.StepSince.IsZero() {
		t.Errorf("encoding failure advanced run: %+v, error %v", run.Status, err)
	}
	if _, err := generic.GetJobRun(t.Context(), "first"); !errors.Is(err, workflow.ErrNoJobRun) {
		t.Errorf("first attempt survived encoding rollback: %v", err)
	}
}

func TestStore_ListJobRunsByStepEntry(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	if err := store.CreateWorkflow(t.Context(), "build", workflowSpec("ci")); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateRun(t.Context(), queuedRun("run", "build", "482", 1), workflowSpec("ci")); err != nil {
		t.Fatal(err)
	}
	previous := attempt("previous", "run")
	current := attempt("current", "run")
	current.Spec.JobName = previous.Spec.JobName
	current.Spec.StepEntry = 2
	retry := current
	retry.ID = "retry"
	retry.Spec.Attempt = 2
	if err := store.CreateJobRuns(t.Context(), []workflow.JobRun[job]{previous, current, retry}); err != nil {
		t.Fatal(err)
	}

	query := workflow.JobRunQuery{RunID: "run", StepName: "compile", StepEntry: 2, Limit: 1}
	for _, want := range []string{"current", "retry"} {
		page, err := store.ListJobRuns(t.Context(), query)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Items) != 1 || page.Items[0].ID != want {
			t.Fatalf("page = %+v, want attempt %s", page.Items, want)
		}
		if (page.Next != "") != (want == "current") {
			t.Fatalf("attempt %s: unexpected continuation %q", want, page.Next)
		}
		query.Cursor = page.Next
	}
	all, err := store.ListJobRuns(t.Context(), workflow.JobRunQuery{RunID: "run", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, attempt := range all.Items {
		ids = append(ids, attempt.ID)
	}
	if !slices.Equal(ids, []string{"previous", "current", "retry"}) {
		t.Fatalf("unfiltered attempts = %v, want all visits in creation order", ids)
	}
}

// attempt builds a queued job attempt. Naming the job after its ID keeps test
// attempts distinct under the unique run/step/entry/job/attempt index.
func attempt(id, runID string) workflow.JobRun[job] {
	return workflow.JobRun[job]{
		ID: id,
		Spec: workflow.JobRunSpec[job]{
			RunID:      runID,
			WorkflowID: "build",
			StepName:   "compile",
			StepEntry:  1,
			JobName:    id,
			Attempt:    1,
			Element:    workflow.Element{Type: "issue", ID: "482"},
			Events:     []workflow.Event{{Name: "push", Content: "{}"}},
			Job:        job{Image: "golang", Commands: []string{"go build ./..."}},
		},
		Status: workflow.JobRunStatus{State: workflow.JobRunQueued, StateSince: began},
	}
}

// A handover creates at most one downstream run. Directly requested runs are
// outside this uniqueness constraint.
func TestStore_OneRunPerHandover(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	if err := store.CreateWorkflow(t.Context(), "deploy", workflowSpec("cd")); err != nil {
		t.Fatalf("writing the workflow: %v", err)
	}
	if err := store.CreateWorkflow(t.Context(), "build", workflowSpec("ci")); err != nil {
		t.Fatal(err)
	}
	source := queuedRun("run-before", "build", "482", 0)
	source.Status.State, source.Status.StepEntry, source.Status.StartTime = workflow.RunRunning, 2, began
	if err := store.CreateRun(t.Context(), source, workflowSpec("ci")); err != nil {
		t.Fatal(err)
	}
	downstream := queuedRun("run-one", "deploy", "482", 0)
	downstream.Spec.Handover = &workflow.Handover{RunID: "run-before", Step: "compile", StepEntry: 2}
	if err := store.CreateRun(t.Context(), downstream, workflowSpec("cd")); err != nil {
		t.Fatalf("create downstream run: %v", err)
	}

	// Another scheduler tries to create the same handover with a different ID.
	duplicate := downstream
	duplicate.ID = "run-two"
	if err := store.CreateRun(t.Context(), duplicate, workflowSpec("cd")); !errors.Is(err, workflow.ErrHandoverTaken) {
		t.Errorf("duplicate handover: got %v, want ErrHandoverTaken", err)
	}
	read, err := store.ListRuns(t.Context(), workflow.RunQuery{WorkflowID: "deploy", Limit: 10})
	if err != nil {
		t.Fatalf("reading the runs: %v", err)
	}
	if len(read.Items) != 1 || read.Items[0].ID != "run-one" {
		t.Errorf("runs after duplicate handover = %+v, want only run-one", read.Items)
	}
	reloaded, err := store.GetRun(t.Context(), "run-one")
	if err != nil {
		t.Fatalf("reading the run back: %v", err)
	}
	if reloaded.Spec.Handover == nil || *reloaded.Spec.Handover != *downstream.Spec.Handover {
		t.Errorf("reloaded handover = %+v, want %+v", reloaded.Spec.Handover, downstream.Spec.Handover)
	}

	// Later step entries and directly requested runs remain independent.
	if err := store.EnterStep(t.Context(), workflow.StepStart[job]{RunID: source.ID, Step: "compile", ExpectedEntry: 2, At: began}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateRun(t.Context(), duplicate, workflowSpec("cd")); !errors.Is(err, workflow.ErrRunMoved) {
		t.Fatalf("stale handover: %v", err)
	}
	looped := downstream
	looped.ID = "run-three"
	looped.Spec.Handover = &workflow.Handover{RunID: "run-before", Step: "compile", StepEntry: 3}
	if err := store.CreateRun(t.Context(), looped, workflowSpec("cd")); err != nil {
		t.Errorf("create handover from a later step entry: %v", err)
	}
	for _, id := range []string{"asked-one", "asked-two"} {
		direct := queuedRun(id, "deploy", "482", 0)
		if err := store.CreateRun(t.Context(), direct, workflowSpec("cd")); err != nil {
			t.Errorf("create directly requested run %s: %v", id, err)
		}
	}

	// An ID conflict without a handover must not report ErrHandoverTaken:
	// the caller would treat that error as successful delegation and end the
	// source run even though no downstream run had been created.
	if err := store.CreateRun(t.Context(), queuedRun("asked-one", "deploy", "482", 0), workflowSpec("cd")); err == nil {
		t.Error("duplicate run ID accepted")
	} else if errors.Is(err, workflow.ErrHandoverTaken) {
		t.Errorf("duplicate direct run ID incorrectly returned ErrHandoverTaken: %v", err)
	}
}

// Duplicate completion preserves the first terminal state, result and time.
func TestStore_DuplicateCompletion(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	if err := store.CreateWorkflow(t.Context(), "build", workflowSpec("ci")); err != nil {
		t.Fatalf("writing the workflow: %v", err)
	}
	if err := store.CreateRun(t.Context(), queuedRun("run-one", "build", "482", 0), workflowSpec("ci")); err != nil {
		t.Fatalf("writing the run: %v", err)
	}
	at := began.Add(time.Minute)
	firstResult := workflow.Result{Action: "ship", Detail: "first completion"}
	if err := store.EndRun(t.Context(), "run-one", workflow.RunSucceeded, firstResult, at); err != nil {
		t.Fatalf("complete run: %v", err)
	}

	// Simulate another scheduler completing a stale copy of the run.
	err := store.EndRun(t.Context(), "run-one", workflow.RunFailed,
		workflow.Result{Detail: "duplicate completion"}, at.Add(time.Second))
	if !errors.Is(err, workflow.ErrRunEnded) {
		t.Errorf("duplicate completion: got %v, want ErrRunEnded", err)
	}
	read, err := store.GetRun(t.Context(), "run-one")
	if err != nil {
		t.Fatalf("reading the run: %v", err)
	}
	if read.Status.State != workflow.RunSucceeded || !read.Status.EndTime.Equal(at) {
		t.Errorf("want original success at %s, got %s at %s",
			at, read.Status.State, read.Status.EndTime)
	}
	if read.Status.Result != firstResult {
		t.Errorf("result = %+v, want original result %+v", read.Status.Result, firstResult)
	}
	if err := store.EndRun(t.Context(), "missing", workflow.RunFailed, workflow.Result{}, at); !errors.Is(err, workflow.ErrNoRun) {
		t.Errorf("complete missing run: got %v, want ErrNoRun", err)
	}
}

func TestStore_ChangeRunStatePauseAndResume(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	if err := store.CreateWorkflow(t.Context(), "build", workflowSpec("ci")); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateRun(t.Context(), queuedRun("run-one", "build", "482", 0), workflowSpec("ci")); err != nil {
		t.Fatal(err)
	}
	for _, state := range []workflow.RunState{workflow.RunQueued, workflow.RunRunning} {
		if state == workflow.RunRunning {
			if err := store.StartRun(t.Context(), "run-one", began); err != nil {
				t.Fatalf("starting run: %v", err)
			}
		}
		if err := store.ChangeRunState(t.Context(), "run-one", state, workflow.RunPaused, began); err != nil {
			t.Fatalf("pausing %s run: %v", state, err)
		}
		// Another caller's old observation cannot undo the pause.
		if err := store.ChangeRunState(t.Context(), "run-one", state, workflow.RunPaused, began); !errors.Is(err, workflow.ErrRunMoved) {
			t.Fatalf("stale pause: got %v, want ErrRunMoved", err)
		}
		if err := store.ChangeRunState(t.Context(), "run-one", workflow.RunPaused, state, began); err != nil {
			t.Fatalf("resuming to %s: %v", state, err)
		}
		run, err := store.GetRun(t.Context(), "run-one")
		if err != nil || run.Status.State != state {
			t.Fatalf("resumed state = %s, error = %v; want %s", run.Status.State, err, state)
		}
	}
	if err := store.ChangeRunState(t.Context(), "missing", workflow.RunQueued, workflow.RunPaused, began); !errors.Is(err, workflow.ErrNoRun) {
		t.Errorf("missing run: got %v, want ErrNoRun", err)
	}
}

func TestStore_ChangeRunStatePreservesCompletion(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	if err := store.CreateWorkflow(t.Context(), "build", workflowSpec("ci")); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateRun(t.Context(), queuedRun("run-one", "build", "482", 0), workflowSpec("ci")); err != nil {
		t.Fatal(err)
	}
	at := began.Add(time.Minute)
	result := workflow.Result{Action: "ship", Detail: "completed before stale operator request"}
	if err := store.EndRun(t.Context(), "run-one", workflow.RunSucceeded, result, at); err != nil {
		t.Fatalf("ending run: %v", err)
	}
	for _, change := range []struct{ expected, next workflow.RunState }{
		{workflow.RunQueued, workflow.RunPaused},
		{workflow.RunRunning, workflow.RunPaused},
		{workflow.RunPaused, workflow.RunQueued},
		{workflow.RunPaused, workflow.RunRunning},
	} {
		if err := store.ChangeRunState(t.Context(), "run-one", change.expected, change.next, at); !errors.Is(err, workflow.ErrRunMoved) {
			t.Errorf("stale %s to %s: got %v, want ErrRunMoved", change.expected, change.next, err)
		}
	}
	if err := store.ChangeRunState(t.Context(), "run-one", workflow.RunSucceeded, workflow.RunPaused, at); err == nil {
		t.Error("accepted pause with terminal expected state")
	}
	run, err := store.GetRun(t.Context(), "run-one")
	if err != nil {
		t.Fatal(err)
	}
	if run.Status.State != workflow.RunSucceeded || !run.Status.EndTime.Equal(at) || run.Status.Result != result {
		t.Errorf("stale state changes altered completion: %+v", run.Status)
	}
}

func TestStore_ChangeRunStateRejectsOtherTransitions(t *testing.T) {
	store := openStore(t, filepath.Join(t.TempDir(), "ordos.db"))
	if err := store.CreateWorkflow(t.Context(), "build", workflowSpec("ci")); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateRun(t.Context(), queuedRun("run-one", "build", "482", 0), workflowSpec("ci")); err != nil {
		t.Fatal(err)
	}
	for _, next := range []workflow.RunState{workflow.RunRunning, workflow.RunSucceeded, workflow.RunFailed, "unknown"} {
		if err := store.ChangeRunState(t.Context(), "run-one", workflow.RunQueued, next, began); err == nil {
			t.Errorf("accepted queued to %s without StartRun or EndRun", next)
		}
	}
	run, err := store.GetRun(t.Context(), "run-one")
	if err != nil || run.Status.State != workflow.RunQueued || !run.Status.StartTime.IsZero() || !run.Status.EndTime.IsZero() {
		t.Errorf("rejected transitions changed run: %+v, error %v", run.Status, err)
	}
}
