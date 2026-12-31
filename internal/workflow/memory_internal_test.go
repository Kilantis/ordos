package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"time"
)

// memory is a deterministic test store. It models unique group and slot claims,
// conditional updates, and queue ordering, retaining insertion order for stable
// results between test runs.
type memory struct {
	mu               sync.Mutex
	queue            QueuePolicy
	paused           bool
	workflows        map[string]Workflow[string]
	names            []string
	runs             []Run
	definitions      map[string]Workflow[string]
	admissions       map[string]struct{ fingerprint, runID string }
	refuseDefinition map[string]error
	// locks records each started run's concurrency key. A run paused before
	// its first start has never claimed a key.
	locks      map[string]string
	jobRuns    []JobRun[string]
	history    map[string][]HistoryEntry
	timings    map[string]RunTiming
	runConfigs map[string]Config
	jobConfigs map[string]Config
	endings    map[string]RunEnding
	// refuseStart and refuseSlot inject errors by ID to simulate lost races.
	refuseStart map[string]error
	refuseSlot  map[string]error
	// refuseHistory injects an AppendHistory failure.
	refuseHistory error
	// beforeJobRunUpdate simulates a writer between the engine's read and update.
	beforeJobRunUpdate func(id string)
	// Mutation callbacks run outside the mutex so they can call the store to
	// simulate a competing scheduler without deadlocking.
	beforeEnterStep     func(id string)
	beforeCreateJobRuns func(jobRuns []JobRun[string])
	beforeCreateRun     func(run Run)
	beforeEndRun        func(id string)
}

func newMemory() *memory {
	return &memory{
		endings:          make(map[string]RunEnding),
		workflows:        make(map[string]Workflow[string]),
		definitions:      make(map[string]Workflow[string]),
		admissions:       make(map[string]struct{ fingerprint, runID string }),
		refuseDefinition: make(map[string]error),
		locks:            make(map[string]string),
		history:          make(map[string][]HistoryEntry),
		timings:          make(map[string]RunTiming),
		runConfigs:       make(map[string]Config), jobConfigs: make(map[string]Config),
		refuseStart: make(map[string]error),
		refuseSlot:  make(map[string]error),
	}
}

func (m *memory) CreateWorkflow(_ context.Context, id string, spec Spec[string]) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.workflows[id]; exists {
		return ErrWorkflowExists
	}
	m.names = append(m.names, id)
	m.workflows[id] = Workflow[string]{ID: id, Revision: 1, Spec: cloneSpec(spec)}
	return nil
}

// pausedFor models the store's admission predicate: ordos pause stops
// ordinary work, while reserved runs keep progressing.
func (m *memory) pausedFor(run Run) bool {
	return m.paused && !m.workflows[run.Spec.WorkflowID].Reserved
}

// reserve marks a declared workflow as the server's own, as PutReservedWorkflow
// does in the persistent store.
func (m *memory) reserve(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	definition := m.workflows[id]
	definition.Reserved = true
	m.workflows[id] = definition
}

func (m *memory) UpdateWorkflow(_ context.Context, id string, revision int64, spec Spec[string]) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	definition, exists := m.workflows[id]
	if !exists {
		return ErrNoWorkflow
	}
	if definition.Revision != revision {
		return ErrWorkflowChanged
	}
	definition.Revision++
	definition.Spec = cloneSpec(spec)
	m.workflows[id] = definition
	return nil
}

func cloneSpec(spec Spec[string]) Spec[string] {
	encoded, err := json.Marshal(spec)
	if err != nil {
		panic(err)
	}
	var cloned Spec[string]
	if err := json.Unmarshal(encoded, &cloned); err != nil {
		panic(err)
	}
	return cloned
}

func (m *memory) DeleteWorkflow(_ context.Context, id string, revision int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	definition, exists := m.workflows[id]
	if !exists {
		return ErrNoWorkflow
	}
	if definition.Revision != revision {
		return ErrWorkflowChanged
	}
	for _, other := range m.workflows {
		if other.ID == id {
			continue
		}
		if err := deletionReference(id, "workflows."+other.ID, other.Spec); err != nil {
			return err
		}
	}
	for _, run := range m.runs {
		if run.Status.State.IsTerminal() {
			continue
		}
		if run.Spec.WorkflowID == id {
			return &Refusal{Faults: []Fault{{Field: "id", Want: "a workflow without unfinished runs", Got: id}}}
		}
		if err := deletionReference(id, "runs."+run.ID, m.definitions[run.ID].Spec); err != nil {
			return err
		}
	}
	delete(m.workflows, id)
	m.names = slices.DeleteFunc(m.names, func(name string) bool { return name == id })
	return nil
}

func deletionReference(id, source string, spec Spec[string]) error {
	for _, step := range spec.Steps {
		for i, transition := range step.Transitions {
			if transition.Workflow == id {
				return &Refusal{Faults: []Fault{{Field: fmt.Sprintf("%s.steps.%s.transitions[%d].workflow", source, step.Name, i), Want: "a workflow without incoming transitions", Got: id}}}
			}
		}
	}
	return nil
}

func (m *memory) GetWorkflow(_ context.Context, id string) (Workflow[string], error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	definition, exists := m.workflows[id]
	if !exists {
		return Workflow[string]{}, ErrNoWorkflow
	}
	definition.Spec = cloneSpec(definition.Spec)
	return definition, nil
}

func (m *memory) ListWorkflows(_ context.Context, q WorkflowQuery) (Page[Workflow[string]], error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var definitions []Workflow[string]
	for _, id := range m.names {
		if len(q.IDs) > 0 && !slices.Contains(q.IDs, id) {
			continue
		}
		definitions = append(definitions, m.workflows[id])
	}
	return page(definitions, q.Limit, q.Cursor)
}

func (m *memory) SetWorkflowPaused(_ context.Context, id string, paused bool, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	definition, exists := m.workflows[id]
	if !exists {
		return ErrNoWorkflow
	}
	definition.Status.Paused = paused
	m.workflows[id] = definition
	for _, run := range m.runs {
		if run.Spec.WorkflowID == id {
			m.refreshTiming(run.ID, at)
		}
	}
	return nil
}

// CreateRun models distinct primary-key and handover uniqueness errors.
func (m *memory) CreateRun(_ context.Context, run Run, definition Spec[string]) error {
	if m.beforeCreateRun != nil {
		m.beforeCreateRun(run)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.insertRun(run, definition)
}

func (m *memory) insertRun(run Run, definition Spec[string]) error {
	for _, existing := range m.runs {
		if existing.ID == run.ID {
			return fmt.Errorf("creating run %s: duplicate identifier", run.ID)
		}
		if handover := run.Spec.Handover; handover != nil && existing.Spec.Handover != nil && *existing.Spec.Handover == *handover {
			return ErrHandoverTaken
		}
	}
	m.runs = append(m.runs, run)
	m.definitions[run.ID] = Workflow[string]{ID: run.Spec.WorkflowID, Revision: run.Spec.WorkflowRevision, Spec: cloneSpec(definition)}
	return nil
}

func (m *memory) GetAdmission(_ context.Context, identity Admission) (Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.readAdmission(identity)
}

func (m *memory) readAdmission(identity Admission) (Run, error) {
	stored, exists := m.admissions[identity.Key]
	if !exists {
		return Run{}, ErrNoAdmission
	}
	if stored.fingerprint != identity.Fingerprint {
		return Run{}, ErrAdmissionConflict
	}
	for _, run := range m.runs {
		if run.ID == stored.runID {
			return run, nil
		}
	}
	return Run{}, ErrNoRun
}

func (m *memory) AdmitRun(_ context.Context, admission RunAdmission[string]) (Run, error) {
	if m.beforeCreateRun != nil {
		m.beforeCreateRun(admission.Run)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if admission.Identity != nil {
		if _, exists := m.admissions[admission.Identity.Key]; exists {
			return m.readAdmission(*admission.Identity)
		}
	}
	accepted := admission.Run
	joined := false
	if admission.Aggregate {
		for index, run := range m.runs {
			if _, ending := m.endings[run.ID]; ending || run.Spec.StartStep != "" || run.Spec.Handover != nil {
				continue
			}
			if run.Status.State != RunQueued || run.Spec.WorkflowID != accepted.Spec.WorkflowID || run.Spec.WorkflowRevision != accepted.Spec.WorkflowRevision || run.Spec.Element != accepted.Spec.Element {
				continue
			}
			if !slices.ContainsFunc(run.Spec.Events, func(event Event) bool { return event.Name == accepted.Spec.Events[0].Name }) {
				continue
			}
			if contentOf(run.Spec.Events)+contentOf(accepted.Spec.Events) > admission.MaxContent {
				return Run{}, ErrRunFull
			}
			m.runs[index].Spec.Events = append(slices.Clone(run.Spec.Events), accepted.Spec.Events...)
			accepted = m.runs[index]
			joined = true
			break
		}
	}
	if !joined {
		if err := m.insertRun(accepted, admission.Definition); err != nil {
			return Run{}, err
		}
	}
	if admission.Identity != nil {
		m.admissions[admission.Identity.Key] = struct{ fingerprint, runID string }{admission.Identity.Fingerprint, accepted.ID}
	}
	return accepted, nil
}

func (m *memory) GetRunWorkflow(_ context.Context, id string) (Workflow[string], error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.refuseDefinition[id]; err != nil {
		return Workflow[string]{}, err
	}
	definition, exists := m.definitions[id]
	if !exists {
		return Workflow[string]{}, ErrNoRun
	}
	definition.Spec = cloneSpec(definition.Spec)
	definition.Status = m.workflows[definition.ID].Status
	return definition, nil
}

func (m *memory) StartRun(_ context.Context, id string, at time.Time, config ...Config) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.refuseStart[id]; err != nil {
		return err
	}
	found := -1
	for index, run := range m.runs {
		if run.ID == id {
			found = index
		}
	}
	if found < 0 {
		return ErrNoRun
	}
	run := m.runs[found]
	if _, ending := m.endings[id]; ending || m.pausedFor(run) || m.workflows[run.Spec.WorkflowID].Status.Paused || run.Status.State != RunQueued {
		// Another scheduler already admitted this run.
		return ErrRunLeftQueue
	}
	lock := m.lock(run)
	// Model the partial unique index over running and paused runs, using the
	// key claimed at start rather than recomputing it from changed definitions.
	for _, other := range m.runs {
		if other.ID == id || !(other.Status.State == RunRunning || other.Status.State == RunPaused) {
			continue
		}
		if m.locks[other.ID] == lock {
			return ErrGroupTaken
		}
	}
	m.locks[id] = lock
	m.runs[found].Status.State = RunRunning
	m.runs[found].Status.StartTime = at
	if len(config) > 0 {
		m.runConfigs[id] = config[0]
	}
	return nil
}

// lock composes the workflow group and element into a concurrency key.
func (m *memory) lock(run Run) string {
	definition := m.definitions[run.ID]
	return definition.Spec.Group(run.Spec.WorkflowID) + "|" + run.Spec.Element.String()
}

func (m *memory) GetRun(_ context.Context, id string) (Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, run := range m.runs {
		if run.ID == id {
			return run, nil
		}
	}
	return Run{}, ErrNoRun
}

func (m *memory) ListRuns(_ context.Context, q RunQuery) (Page[Run], error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var matches []Run
	for _, run := range m.runs {
		switch {
		case q.WorkflowID != "" && run.Spec.WorkflowID != q.WorkflowID:
		case q.WorkflowRevision != 0 && run.Spec.WorkflowRevision != q.WorkflowRevision:
		case q.Element != nil && run.Spec.Element != *q.Element:
		case len(q.States) > 0 && !slices.Contains(q.States, run.Status.State):
		case len(q.IDs) > 0 && !slices.Contains(q.IDs, run.ID):
		default:
			matches = append(matches, run)
		}
	}
	return page(matches, q.Limit, q.Cursor)
}

func (m *memory) ChangeRunState(_ context.Context, id string, expected, next RunState, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for index, run := range m.runs {
		if run.ID != id {
			continue
		}
		if run.Status.State != expected || run.Status.State.IsTerminal() {
			return ErrRunMoved
		}
		m.runs[index].Status.State = next
		m.refreshTiming(id, at)
		return nil
	}
	return ErrNoRun
}

// EndRun models the store's conditional terminal update.
func (m *memory) EndRun(_ context.Context, id string, state RunState, result Result, at time.Time) error {
	if m.beforeEndRun != nil {
		m.beforeEndRun(id)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for index, run := range m.runs {
		if run.ID != id {
			continue
		}
		if run.Status.State.IsTerminal() {
			// Preserve a concurrent ending.
			return ErrRunEnded
		}
		m.runs[index].Status.State = state
		m.runs[index].Status.Result = result
		m.runs[index].Status.EndTime = at
		m.refreshTiming(id, at)
		return nil
	}
	return ErrNoRun
}

// EnterStep changes the visit and inserts its first attempts under one lock.
func (m *memory) EnterStep(_ context.Context, start StepStart[string]) error {
	if m.beforeEnterStep != nil {
		m.beforeEnterStep(start.RunID)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for index, run := range m.runs {
		if run.ID != start.RunID {
			continue
		}
		if _, ending := m.endings[run.ID]; ending || m.pausedFor(run) || m.workflows[run.Spec.WorkflowID].Status.Paused || run.Status.State != RunRunning || run.Status.StepEntry != start.ExpectedEntry {
			return ErrRunMoved
		}
		if err := m.checkJobRunBatch(start.JobRuns); err != nil {
			return err
		}
		events := slices.Clone(run.Spec.Events)
		attempts := slices.Clone(start.JobRuns)
		for index := range attempts {
			attempts[index].Spec.Events = slices.Clone(events)
		}
		m.runs[index].Status.Step = start.Step
		m.runs[index].Status.StepSince = start.At
		m.runs[index].Status.StepEntry = start.ExpectedEntry + 1
		if start.Passes != nil {
			m.runs[index].Status.Passes = start.Passes
		}
		if start.Followed != nil {
			m.runs[index].Status.Followed = slices.Clone(start.Followed)
		}
		m.jobRuns = append(m.jobRuns, attempts...)
		m.refreshTiming(start.RunID, start.At)
		return nil
	}
	return ErrNoRun
}

// CreateJobRuns models atomic batch insertion and attempt uniqueness.
func (m *memory) CreateJobRuns(_ context.Context, jobRuns []JobRun[string]) error {
	if m.beforeCreateJobRuns != nil {
		m.beforeCreateJobRuns(jobRuns)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.checkJobRunBatch(jobRuns); err != nil {
		return err
	}
	for _, attempt := range jobRuns {
		if _, ending := m.endings[attempt.Spec.RunID]; ending {
			return ErrRunMoved
		}
	}
	m.jobRuns = append(m.jobRuns, jobRuns...)
	for _, attempt := range jobRuns {
		m.refreshTiming(attempt.Spec.RunID, attempt.Status.StateSince)
	}
	return nil
}

// checkJobRunBatch runs before either insertion path changes stored state.
// The caller holds m.mu.
func (m *memory) checkJobRunBatch(jobRuns []JobRun[string]) error {
	// Check both persisted attempts and earlier items in this batch.
	for index, attempt := range jobRuns {
		for _, batch := range [][]JobRun[string]{m.jobRuns, jobRuns[:index]} {
			for _, existing := range batch {
				if existing.ID == attempt.ID || (existing.Spec.RunID == attempt.Spec.RunID && existing.Spec.StepName == attempt.Spec.StepName &&
					existing.Spec.StepEntry == attempt.Spec.StepEntry && existing.Spec.JobName == attempt.Spec.JobName &&
					existing.Spec.Attempt == attempt.Spec.Attempt) {
					return ErrJobRunTaken
				}
			}
		}
	}
	return nil
}

func (m *memory) TakeSlot(_ context.Context, jobRunID string, slot int, at time.Time, config ...Config) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.refuseSlot[jobRunID]; err != nil {
		return err
	}
	for _, attempt := range m.jobRuns {
		if attempt.Status.State.holdsSlot() && attempt.Status.Slot == slot {
			return ErrSlotTaken
		}
	}
	for index, attempt := range m.jobRuns {
		if attempt.ID != jobRunID {
			continue
		}
		if attempt.Status.State != JobRunQueued {
			// Another scheduler already claimed the attempt.
			return ErrJobRunLeftQueue
		}
		for _, run := range m.runs {
			if run.ID != attempt.Spec.RunID {
				continue
			}
			if _, ending := m.endings[run.ID]; ending || m.pausedFor(run) || run.Status.State != RunRunning || m.workflows[run.Spec.WorkflowID].Status.Paused {
				return ErrJobRunLeftQueue
			}
		}
		m.jobRuns[index].Status.Slot = slot
		m.jobRuns[index].Status.State = JobRunCreating
		m.jobRuns[index].Status.StateSince = at
		if len(config) > 0 {
			m.jobConfigs[jobRunID] = config[0]
		}
		m.refreshTiming(attempt.Spec.RunID, at)
		return nil
	}
	return ErrNoJobRun
}

func (m *memory) GetJobRun(_ context.Context, id string) (JobRun[string], error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, attempt := range m.jobRuns {
		if attempt.ID == id {
			return attempt, nil
		}
	}
	return JobRun[string]{}, ErrNoJobRun
}

func (m *memory) ListJobRuns(_ context.Context, q JobRunQuery) (Page[JobRun[string]], error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var matches []JobRun[string]
	for _, attempt := range m.jobRuns {
		switch {
		case q.RunID != "" && attempt.Spec.RunID != q.RunID:
		case q.WorkflowID != "" && attempt.Spec.WorkflowID != q.WorkflowID:
		case q.StepName != "" && attempt.Spec.StepName != q.StepName:
		case q.StepEntry != 0 && attempt.Spec.StepEntry != q.StepEntry:
		case len(q.States) > 0 && !slices.Contains(q.States, attempt.Status.State):
		case len(q.IDs) > 0 && !slices.Contains(q.IDs, attempt.ID):
		default:
			matches = append(matches, attempt)
		}
	}
	return page(matches, q.Limit, q.Cursor)
}

func (m *memory) UpdateJobRun(_ context.Context, id string, expectedState JobRunState, u JobRunUpdate) error {
	if u.State != nil && u.StateSince == nil {
		return fmt.Errorf("changing job run %s state requires StateSince", id)
	}
	if m.beforeJobRunUpdate != nil {
		m.beforeJobRunUpdate(id)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for index, attempt := range m.jobRuns {
		if attempt.ID != id {
			continue
		}
		if attempt.Status.State != expectedState {
			// Preserve a concurrent state change.
			return ErrJobRunMoved
		}
		if u.State != nil {
			m.jobRuns[index].Status.State = *u.State
		}
		if u.StateSince != nil {
			m.jobRuns[index].Status.StateSince = *u.StateSince
		}
		if u.StartedAt != nil {
			m.jobRuns[index].Status.StartedAt = *u.StartedAt
		}
		if u.EndedAt != nil {
			m.jobRuns[index].Status.EndedAt = *u.EndedAt
		}
		if u.Result != nil {
			m.jobRuns[index].Status.Result = *u.Result
		}
		if u.StateSince != nil {
			m.refreshTiming(attempt.Spec.RunID, *u.StateSince)
		}
		return nil
	}
	return ErrNoJobRun
}

// arrival applies the same queue policy as the persistent store.
func (m *memory) arrival(run Run) time.Time {
	return m.queue.Position(run.Status.CreationTime, run.Spec.Priority)
}

func (m *memory) ListStartableRuns(ctx context.Context, at time.Time, limit int) ([]Run, error) {
	return m.startableRuns(ctx, at, limit, false)
}

func (m *memory) ListStartableReservedRuns(ctx context.Context, at time.Time, limit int) ([]Run, error) {
	return m.startableRuns(ctx, at, limit, true)
}

func (m *memory) startableRuns(_ context.Context, at time.Time, limit int, reserved bool) ([]Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var eligible []Run
	for _, run := range m.runs {
		definition := m.workflows[run.Spec.WorkflowID]
		if run.Status.State == RunQueued && !definition.Status.Paused && definition.Reserved == reserved {
			eligible = append(eligible, run)
		}
	}
	slices.SortStableFunc(eligible, func(first, second Run) int {
		return m.arrival(first).Compare(m.arrival(second))
	})
	if len(eligible) > limit {
		eligible = eligible[:limit]
	}
	return eligible, nil
}

func (m *memory) ListStartableJobRuns(ctx context.Context, at time.Time, limit int) ([]JobRun[string], error) {
	return m.startableJobRuns(ctx, at, limit, false)
}

func (m *memory) ListStartableReservedJobRuns(ctx context.Context, at time.Time, limit int) ([]JobRun[string], error) {
	return m.startableJobRuns(ctx, at, limit, true)
}

func (m *memory) IsReservedRun(_ context.Context, id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, run := range m.runs {
		if run.ID == id {
			return m.workflows[run.Spec.WorkflowID].Reserved, nil
		}
	}
	return false, nil
}

func (m *memory) startableJobRuns(_ context.Context, at time.Time, limit int, reserved bool) ([]JobRun[string], error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	running := make(map[string]Run, len(m.runs))
	for _, run := range m.runs {
		definition := m.workflows[run.Spec.WorkflowID]
		if run.Status.State == RunRunning && !definition.Status.Paused && definition.Reserved == reserved {
			running[run.ID] = run
		}
	}
	var eligible []JobRun[string]
	for _, attempt := range m.jobRuns {
		if attempt.Status.State != JobRunQueued {
			continue
		}
		if _, active := running[attempt.Spec.RunID]; !active {
			continue
		}
		if attempt.Status.StartNotBefore.After(at) {
			continue
		}
		eligible = append(eligible, attempt)
	}
	slices.SortStableFunc(eligible, func(first, second JobRun[string]) int {
		return m.arrival(running[first.Spec.RunID]).Compare(m.arrival(running[second.Spec.RunID]))
	})
	if len(eligible) > limit {
		eligible = eligible[:limit]
	}
	return eligible, nil
}

func (m *memory) ListTakenSlots(context.Context) ([]int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var slots []int
	for _, attempt := range m.jobRuns {
		if attempt.Status.State.holdsSlot() {
			slots = append(slots, attempt.Status.Slot)
		}
	}
	return slots, nil
}

func (m *memory) CountRuns(_ context.Context, states []RunState) (map[RunState]int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	counts := make(map[RunState]int, len(states))
	for _, run := range m.runs {
		if slices.Contains(states, run.Status.State) {
			counts[run.Status.State]++
		}
	}
	return counts, nil
}

func (m *memory) AppendHistory(_ context.Context, runID string, entry HistoryEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.refuseHistory != nil {
		return m.refuseHistory
	}
	if entry.Kind == HistoryStepStopped {
		for _, prior := range m.history[runID] {
			if prior.Kind == entry.Kind && prior.StepEntry == entry.StepEntry && prior.Step == entry.Step {
				return nil
			}
		}
	}
	m.history[runID] = append(m.history[runID], entry)
	return nil
}

func (m *memory) ListHistory(_ context.Context, runID string, q HistoryQuery) (Page[HistoryEntry], error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var entries []HistoryEntry
	for _, entry := range m.history[runID] {
		if q.ProblemsOnly {
			switch entry.Kind {
			case HistoryJobRunRetried, HistoryTimeoutHit, HistoryRunCancelled, HistoryRunPaused, HistoryStepStopped:
			case HistoryJobRunEnded, HistoryRunEnded:
				if entry.Detail == "succeeded" {
					continue
				}
			default:
				continue
			}
		}
		if len(q.Kinds) > 0 && !slices.Contains(q.Kinds, entry.Kind) {
			continue
		}
		entries = append(entries, entry)
	}
	return page(entries, q.Limit, q.Cursor)
}

func (m *memory) IsPaused(context.Context) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.paused, nil
}

func (m *memory) SetPaused(_ context.Context, paused bool, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.paused = paused
	for _, run := range m.runs {
		m.refreshTiming(run.ID, at)
	}
	return nil
}

func (m *memory) GetRunTiming(_ context.Context, id string, at time.Time) (RunTiming, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	timing := m.timings[id]
	timing.Elapse(at)
	return timing, nil
}

func (m *memory) refreshTiming(id string, at time.Time) {
	for _, run := range m.runs {
		if run.ID != id {
			continue
		}
		var attempts []JobRunStatus
		for _, attempt := range m.jobRuns {
			if attempt.Spec.RunID == id && attempt.Spec.StepEntry == run.Status.StepEntry {
				attempts = append(attempts, attempt.Status)
			}
		}
		timing := m.timings[id]
		timing.Refresh(at, run.Status.State, run.Status.StepEntry, m.pausedFor(run) || m.workflows[run.Spec.WorkflowID].Status.Paused, attempts)
		m.timings[id] = timing
		return
	}
}

// page uses an integer offset cursor to return a bounded slice of test data.
func page[T any](items []T, limit int, cursor string) (Page[T], error) {
	from := 0
	if cursor != "" {
		offset, err := strconv.Atoi(cursor)
		if err != nil {
			return Page[T]{}, fmt.Errorf("reading the cursor %q: %w", cursor, err)
		}
		from = offset
	}
	if from > len(items) {
		from = len(items)
	}
	items = items[from:]
	if limit > 0 && len(items) > limit {
		return Page[T]{Items: items[:limit], Next: strconv.Itoa(from + limit)}, nil
	}
	return Page[T]{Items: items}, nil
}

// stub records runtime calls without executing jobs.
type stub struct {
	mu      sync.Mutex
	started []string
	stopped []string
	// graces records each Stop grace period in call order.
	graces []time.Duration
	// refuse injects a Start error.
	refuse error
	// refuseStop injects a Stop error.
	refuseStop     error
	stopDiagnostic string
	// stopping simulates a state change while Stop is in progress.
	stopping func(jobRunID string)
}

func (s *stub) Start(_ context.Context, jobRunID string, _ JobRunSpec[string]) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refuse != nil {
		return s.refuse
	}
	s.started = append(s.started, jobRunID)
	return nil
}

func (s *stub) Stop(_ context.Context, jobRunID string, grace time.Duration) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopped = append(s.stopped, jobRunID)
	s.graces = append(s.graces, grace)
	if s.stopping != nil {
		s.stopping(jobRunID)
	}
	return s.stopDiagnostic, s.refuseStop
}
