package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/workflow"
)

// runColumns lists columns in scanRun order.
const runColumns = "id, workflow, workflow_revision, start_step, element_type, element_id, events, priority, " +
	"handover_run, handover_step, handover_step_entry, " +
	"state, step, step_since, step_entry, result, created_at, started_at, ended_at, followed, passes, definitions_version, trial, arms"

// CreateRun inserts a queued run with a fixed queue position. StartRun sets its
// element lock later, so changing a queued run's state cannot acquire a lock.
// The handover index rejects duplicate handovers with ErrHandoverTaken without
// a separate existence check. Runs created directly have no handover.
func (s *Store[J]) CreateRun(ctx context.Context, run workflow.Run, definition workflow.Spec[J]) error {
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		return s.insertRun(ctx, tx, &run, definition)
	})
}

func (s *Store[J]) insertRun(ctx context.Context, tx *sql.Tx, run *workflow.Run, definition workflow.Spec[J]) error {
	if source := run.Spec.Handover; source != nil {
		var blocked bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+s.tables.runs+" WHERE id = ? AND (state != 'running' OR NOT ("+s.progressAllowedSQL()+")))", source.RunID).Scan(&blocked); err != nil {
			return err
		}
		if blocked {
			return workflow.ErrRunMoved
		}
	}
	if s.captureRun != nil {
		var err error
		if definition, err = s.captureRun(ctx, tx, run, definition); err != nil {
			return err
		}
	}
	snapshot, err := writeJSON(definition)
	if err != nil {
		return fmt.Errorf("writing definition for run %s: %w", run.ID, err)
	}
	events, err := writeJSON(run.Spec.Events)
	if err != nil {
		return fmt.Errorf("writing the run %s: %w", run.ID, err)
	}
	result, err := writeJSON(run.Status.Result)
	if err != nil {
		return fmt.Errorf("writing the run %s: %w", run.ID, err)
	}
	followed, err := writeJSON(run.Status.Followed)
	if err != nil {
		return fmt.Errorf("writing the run %s: %w", run.ID, err)
	}
	passes, err := writeJSON(run.Status.Passes)
	if err != nil {
		return fmt.Errorf("writing the run %s: %w", run.ID, err)
	}
	arms := "{}"
	if len(run.Spec.Arms) > 0 {
		arms, err = writeJSON(run.Spec.Arms)
		if err != nil {
			return fmt.Errorf("writing the run %s: %w", run.ID, err)
		}
	}
	trial, err := writeTrial(run.Spec.Trial)
	if err != nil {
		return fmt.Errorf("writing the run %s: %w", run.ID, err)
	}
	handoverRun, handoverStep, handoverEntry := writeHandover(run.Spec.Handover)
	group, err := s.checkRunWorkflow(ctx, tx, run.Spec, definition)
	if err != nil {
		return err
	}
	policy, err := s.queuePolicy(ctx, tx)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx,
		"INSERT INTO "+s.tables.runs+" ("+runColumns+", effective_arrival, workflow_spec, group_name)"+
			" VALUES ("+placeholders(27)+")",
		run.ID, run.Spec.WorkflowID, run.Spec.WorkflowRevision, run.Spec.StartStep,
		run.Spec.Element.Type, run.Spec.Element.ID, events, run.Spec.Priority,
		handoverRun, handoverStep, handoverEntry,
		string(run.Status.State), run.Status.Step,
		nullableTime(run.Status.StepSince), run.Status.StepEntry, result,
		formatTime(run.Status.CreationTime),
		nullableTime(run.Status.StartTime), nullableTime(run.Status.EndTime),
		followed, passes, nullableVersion(run.Spec.DefinitionsVersion), trial, arms,
		formatTime(policy.Position(run.Status.CreationTime, run.Spec.Priority)), snapshot, group)
	if db.ConflictOf(err) == db.UniqueConflict && run.Spec.Handover != nil {
		// A conflicting insert leaves the existing run unchanged.
		return workflow.ErrHandoverTaken
	}
	if err != nil {
		return fmt.Errorf("writing the run %s: %w", run.ID, err)
	}
	// Assemblers validate references owned by other domains against the newly
	// captured snapshot, before it becomes runnable. This also covers handovers.
	if s.initializeRun != nil {
		if err := s.initializeRun(ctx, tx, run.ID); err != nil {
			return err
		}
	}
	return s.checkDefinitions(ctx, tx)
}

// checkRunWorkflow returns the group the run joins. A trial joins none, and its
// workflow need not be published.
func (s *Store[J]) checkRunWorkflow(ctx context.Context, tx *sql.Tx, spec workflow.RunSpec, definition workflow.Spec[J]) (string, error) {
	var reserved bool
	err := tx.QueryRowContext(ctx, "SELECT reserved FROM "+s.tables.workflows+" WHERE id = ?", spec.WorkflowID).Scan(&reserved)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if spec.Trial != nil {
		if reserved {
			return "", referenceFault("workflow", "an identifier that the server does not reserve", spec.WorkflowID)
		}
		return "", nil
	}
	if err != nil {
		return "", workflow.ErrNoWorkflow
	}
	return definition.Group(spec.WorkflowID), s.checkDestinations(ctx, tx, spec.WorkflowID, definition)
}

// writeTrial stores the absence of a trial as SQL NULL.
func writeTrial(trial *workflow.Trial) (any, error) {
	if trial == nil {
		return nil, nil
	}
	return writeJSON(trial)
}

// nullableVersion stores an unknown definitions version as SQL NULL.
func nullableVersion(version int64) any {
	if version == 0 {
		return nil
	}
	return version
}

// writeHandover encodes a handover. NULL values exclude directly requested runs
// from the unique handover index.
func writeHandover(handover *workflow.Handover) (any, any, any) {
	if handover == nil {
		return nil, nil, nil
	}
	return handover.RunID, handover.Step, handover.StepEntry
}

// StartRun atomically starts a queued run and acquires its group/element lock.
// A conflicting lock returns ErrGroupTaken and leaves the run queued. This is
// the only operation that sets the lock; runs that never start have none.
func (s *Store[J]) StartRun(ctx context.Context, id string, at time.Time, config ...workflow.Config) error {
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		lock, err := s.readLock(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := s.checkRunCapacity(ctx, tx, id); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx,
			"UPDATE "+s.tables.runs+" SET state = ?, started_at = ?, lock = ? WHERE id = ? AND state = ? AND "+s.progressAllowedSQL(),
			string(workflow.RunRunning), formatTime(at), lock, id, string(workflow.RunQueued))
		if db.ConflictOf(err) == db.UniqueConflict {
			return workflow.ErrGroupTaken
		}
		if err != nil {
			return fmt.Errorf("starting the run %s: %w", id, err)
		}
		started, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("starting the run %s: %w", id, err)
		}
		if started == 0 {
			// Distinguish a missing run from one that already left the queue.
			return s.leftQueue(ctx, tx, id)
		}
		return s.captureConfig(ctx, tx, "run", id, config)
	})
}

// readLock uses the captured group, so a later publication cannot change exclusion.
func (s *Store[J]) readLock(ctx context.Context, tx *sql.Tx, id string) (string, error) {
	var group, elementType, elementID string
	err := tx.QueryRowContext(ctx,
		"SELECT group_name, element_type, element_id FROM "+s.tables.runs+" WHERE id = ?", id).
		Scan(&group, &elementType, &elementID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", workflow.ErrNoRun
	}
	if err != nil {
		return "", fmt.Errorf("reading workflow and element for run %s: %w", id, err)
	}
	return group + "|" + workflow.Element{Type: elementType, ID: elementID}.String(), nil
}

// leftQueue distinguishes ErrNoRun from ErrRunLeftQueue after a conditional
// update affects no rows.
func (s *Store[J]) leftQueue(ctx context.Context, tx *sql.Tx, id string) error {
	var state string
	err := tx.QueryRowContext(ctx, "SELECT state FROM "+s.tables.runs+" WHERE id = ?", id).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return workflow.ErrNoRun
	}
	if err != nil {
		return fmt.Errorf("reading the state of the run %s: %w", id, err)
	}
	return workflow.ErrRunLeftQueue
}

// GetRun returns a run by ID, or ErrNoRun if it does not exist.
func (s *Store[J]) GetRun(ctx context.Context, id string) (workflow.Run, error) {
	var run workflow.Run
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		record, err := s.GetRunTx(ctx, tx, id)
		if err != nil {
			return err
		}
		items := []workflow.Run{record}
		if err := s.loadRunPipelines(ctx, tx, items); err != nil {
			return err
		}
		run = items[0]
		return nil
	})
	if err != nil {
		return workflow.Run{}, err
	}
	return run, nil
}

// GetRunTx reads a run without the steps it went through.
func (s *Store[J]) GetRunTx(ctx context.Context, tx *sql.Tx, id string) (workflow.Run, error) {
	run, err := scanRun(tx.QueryRowContext(ctx, "SELECT "+runColumns+" FROM "+s.tables.runs+" WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return workflow.Run{}, workflow.ErrNoRun
	}
	if err != nil {
		return workflow.Run{}, fmt.Errorf("reading the run %s: %w", id, err)
	}
	return run, nil
}

// GetRunWorkflow reads the immutable definition and revision stored with the run.
// Only pause status comes from published definitions; deleted definitions default
// unpaused, and a trial does not follow the pause of its workflow.
func (s *Store[J]) GetRunWorkflow(ctx context.Context, runID string) (workflow.Workflow[J], error) {
	var definition workflow.Workflow[J]
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		row := tx.QueryRowContext(ctx,
			"SELECT r.workflow, r.workflow_revision, r.workflow_spec, COALESCE(w.paused, 0) AND NOT "+onTrial("r")+", COALESCE(w.reserved, 0) FROM "+s.tables.runs+" r"+
				" LEFT JOIN "+s.tables.workflows+" w ON w.id = r.workflow WHERE r.id = ?", runID)
		loaded, err := scanWorkflow[J](row)
		if errors.Is(err, sql.ErrNoRows) {
			return workflow.ErrNoRun
		}
		if err != nil {
			return fmt.Errorf("reading definition of run %s: %w", runID, err)
		}
		definition = loaded
		return nil
	})
	return definition, err
}

type runListCursor struct {
	Sort, Order, Value, ID string
	Rank                   int
}

// subjectSQL gives the columns of the element the jobs of the listed runs are
// told.
func subjectSQL(kind workflow.RunKind) (elementType, elementID, name string) {
	elementType, elementID = "element_type", "element_id"
	if kind == workflow.AllRuns {
		elementType, elementID = "coalesce(json_extract(trial, '$.Element.Type'), element_type)", "coalesce(json_extract(trial, '$.Element.ID'), element_id)"
	} else if kind == workflow.TrialRuns {
		elementType, elementID = "json_extract(trial, '$.Element.Type')", "json_extract(trial, '$.Element.ID')"
	}
	return elementType, elementID, "(" + elementType + " || '/' || " + elementID + ")"
}

func runListOrder(sort, order, element string) (column, direction, comparison string, err error) {
	switch sort {
	case "created":
		column = "created_at"
	case "element":
		column = element
	case "workflow":
		column = "workflow"
	case "state":
		column = "state"
	default:
		return "", "", "", fmt.Errorf("field sort: want created, workflow, element or state")
	}
	if order == "" {
		order = "asc"
		if sort == "created" {
			order = "desc"
		}
	}
	switch order {
	case "asc":
		return column, "ASC", ">", nil
	case "desc":
		return column, "DESC", "<", nil
	default:
		return "", "", "", fmt.Errorf("field order: want asc or desc")
	}
}

// ListRuns pages runs in insertion order unless an explicit column is selected.
func (s *Store[J]) ListRuns(ctx context.Context, q workflow.RunQuery) (workflow.Page[workflow.Run], error) {
	if err := checkLimit(q.Limit); err != nil {
		return workflow.Page[workflow.Run]{}, err
	}
	var err error
	var values []any
	where := []string{"1 = 1"}
	elementType, elementID, element := subjectSQL(q.Kind)
	switch q.Kind {
	case workflow.PublishedRuns:
		where = append(where, "NOT "+onTrial(""))
	case workflow.TrialRuns:
		where = append(where, onTrial(""))
	}
	rank := ""
	if q.Text != "" && q.Sort != "" {
		rank = "CASE WHEN instr(lower(" + element + "),lower(?))>0 OR instr(lower(id),lower(?))>0 THEN 0 ELSE 1 END"
	}
	order := "rowid"
	if q.Sort == "" {
		if q.Order != "" {
			return workflow.Page[workflow.Run]{}, fmt.Errorf("field order: requires sort")
		}
		from, err := after(q.Cursor)
		if err != nil {
			return workflow.Page[workflow.Run]{}, err
		}
		if q.NewestFirst {
			order = "rowid DESC"
			if q.Cursor != "" {
				where, values = append(where, "rowid < ?"), []any{from}
			}
		} else {
			where, values = append(where, "rowid > ?"), []any{from}
		}
	} else {
		column, direction, comparison, err := runListOrder(q.Sort, q.Order, element)
		if err != nil {
			return workflow.Page[workflow.Run]{}, err
		}
		order = column + " " + direction + ", id " + direction
		if q.Cursor != "" {
			var cursor runListCursor
			if err := json.Unmarshal([]byte(q.Cursor), &cursor); err != nil || cursor.Sort != q.Sort || cursor.Order != direction || cursor.ID == "" {
				return workflow.Page[workflow.Run]{}, fmt.Errorf("field cursor: invalid run ordering cursor")
			}
			predicate := "(" + column + comparison + "? OR (" + column + "=? AND id" + comparison + "?))"
			if rank != "" {
				predicate = "(" + rank + ">? OR (" + rank + "=? AND " + predicate + "))"
				values = append(values, q.Text, q.Text, cursor.Rank, q.Text, q.Text, cursor.Rank)
			}
			where = append(where, predicate)
			values = append(values, cursor.Value, cursor.Value, cursor.ID)
		}
	}
	if rank != "" {
		order = rank + " ASC, " + order
	}
	if q.Text != "" {
		where = append(where, "(instr(lower(id),lower(?))>0 OR instr(lower(workflow),lower(?))>0 OR instr(lower("+element+"),lower(?))>0)")
		values = append(values, q.Text, q.Text, q.Text)
	}
	if q.WorkflowID != "" {
		where = append(where, "workflow = ?")
		values = append(values, q.WorkflowID)
	}
	if q.WorkflowRevision != 0 {
		where = append(where, "workflow_revision = ?")
		values = append(values, q.WorkflowRevision)
	}
	if q.Element != nil {
		where = append(where, elementType+" = ?", elementID+" = ?")
		values = append(values, q.Element.Type, q.Element.ID)
	}
	if q.Draft != "" {
		where = append(where, "json_extract(trial, '$.Draft') = ?")
		values = append(values, q.Draft)
	}
	if len(q.States) > 0 {
		where = append(where, "state IN ("+placeholders(len(q.States))+")")
		values = append(values, states(q.States)...)
	}
	if !q.EndedFrom.IsZero() {
		where = append(where, "ended_at >= ?")
		values = append(values, formatTime(q.EndedFrom))
	}
	if !q.EndedTo.IsZero() {
		where = append(where, "ended_at < ?")
		values = append(values, formatTime(q.EndedTo))
	}
	if len(q.IDs) > 0 {
		where = append(where, "id IN ("+placeholders(len(q.IDs))+")")
		for _, id := range q.IDs {
			values = append(values, id)
		}
	}
	query := "SELECT rowid, " + runColumns + " FROM " + s.tables.runs +
		" WHERE " + strings.Join(where, " AND ") + " ORDER BY " + order + " LIMIT ?"
	if rank != "" {
		values = append(values, q.Text, q.Text)
	}
	values = append(values, q.Limit+1)

	var page workflow.Page[workflow.Run]
	err = s.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, query, values...)
		if err != nil {
			return fmt.Errorf("reading the runs: %w", err)
		}
		defer rows.Close()

		page.Items = nil
		var last int64
		for rows.Next() {
			if len(page.Items) == q.Limit {
				if q.Sort == "" {
					page.Next = strconv.FormatInt(last, 10)
				} else {
					previous := page.Items[len(page.Items)-1]
					value := previous.Spec.WorkflowID
					if q.Sort == "element" {
						value = previous.Spec.Subject().String()
					}
					if q.Sort == "state" {
						value = string(previous.Status.State)
					}
					if q.Sort == "created" {
						value = formatTime(previous.Status.CreationTime)
					}
					_, direction, _, _ := runListOrder(q.Sort, q.Order, element)
					searchRank := 0
					text := strings.ToLower(q.Text)
					if !strings.Contains(strings.ToLower(previous.Spec.Subject().String()), text) && !strings.Contains(strings.ToLower(previous.ID), text) {
						searchRank = 1
					}
					encoded, err := json.Marshal(runListCursor{Sort: q.Sort, Order: direction, Value: value, ID: previous.ID, Rank: searchRank})
					if err != nil {
						return err
					}
					page.Next = string(encoded)
				}
				break
			}
			run, row, err := scanRunOfPage(rows)
			if err != nil {
				return err
			}
			page.Items = append(page.Items, run)
			last = row
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("reading the runs: %w", err)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		return s.loadRunPipelines(ctx, tx, page.Items)
	})
	if err != nil {
		return workflow.Page[workflow.Run]{}, err
	}
	return page, nil
}

// ChangeRunState pauses or resumes a run only if its state still matches the
// caller's observation. Starting and completing runs use their own operations
// so state changes cannot bypass lock acquisition or outcome persistence.
func (s *Store[J]) ChangeRunState(ctx context.Context, id string, expected, next workflow.RunState, at time.Time) error {
	pausing := next == workflow.RunPaused && (expected == workflow.RunQueued || expected == workflow.RunRunning)
	resuming := expected == workflow.RunPaused && (next == workflow.RunQueued || next == workflow.RunRunning)
	if !pausing && !resuming {
		return fmt.Errorf("changing run %s state: transition from %s to %s must be a pause or resume", id, expected, next)
	}
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx,
			"UPDATE "+s.tables.runs+" SET state = ? WHERE id = ? AND state = ?",
			string(next), id, string(expected))
		if db.ConflictOf(err) == db.UniqueConflict {
			// Resuming conflicts with another run's lock; leave this run unchanged.
			return workflow.ErrGroupTaken
		}
		if err != nil {
			return fmt.Errorf("writing the run %s: %w", id, err)
		}
		updated, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("writing the run %s: %w", id, err)
		}
		if updated == 0 {
			var state string
			err := tx.QueryRowContext(ctx, "SELECT state FROM "+s.tables.runs+" WHERE id = ?", id).Scan(&state)
			if errors.Is(err, sql.ErrNoRows) {
				return workflow.ErrNoRun
			}
			if err != nil {
				return fmt.Errorf("reading the state of the run %s: %w", id, err)
			}
			return workflow.ErrRunMoved
		}
		return s.refreshRunTiming(ctx, tx, id, at)
	})
}

// EndRun records the terminal state, result and completion time in one
// conditional update. Concurrent callers receive ErrRunEnded, preserving the
// first result and preventing duplicate completion history from the caller.
func (s *Store[J]) EndRun(ctx context.Context, id string, state workflow.RunState, result workflow.Result, at time.Time) error {
	terminal := workflow.TerminalRunStates()
	encoded, err := writeJSON(result)
	if err != nil {
		return fmt.Errorf("ending the run %s: %w", id, err)
	}
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx,
			"UPDATE "+s.tables.runs+" SET state = ?, result = ?, ended_at = ?"+
				" WHERE id = ? AND state NOT IN ("+placeholders(len(terminal))+")",
			append([]any{string(state), encoded, formatTime(at), id}, states(terminal)...)...)
		if err != nil {
			return fmt.Errorf("ending the run %s: %w", id, err)
		}
		updated, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("ending the run %s: %w", id, err)
		}
		if updated == 0 {
			// Distinguish a missing run from an already completed run.
			return s.alreadyEnded(ctx, tx, id)
		}
		if s.finalizeRun != nil {
			if err := s.finalizeRun(ctx, tx, id); err != nil {
				return err
			}
		}
		return s.refreshRunTiming(ctx, tx, id, at)
	})
}

// alreadyEnded distinguishes ErrNoRun from ErrRunEnded after a conditional
// completion affects no rows.
func (s *Store[J]) alreadyEnded(ctx context.Context, tx *sql.Tx, id string) error {
	var state string
	err := tx.QueryRowContext(ctx, "SELECT state FROM "+s.tables.runs+" WHERE id = ?", id).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return workflow.ErrNoRun
	}
	if err != nil {
		return fmt.Errorf("reading the state of the run %s: %w", id, err)
	}
	return workflow.ErrRunEnded
}

// EnterStep records a running run's next visit and its initial attempts in one
// transaction. Nil passes preserve existing counts. A stale visit or a run that
// is no longer running returns ErrRunMoved without inserting any attempts.
func (s *Store[J]) EnterStep(ctx context.Context, start workflow.StepStart[J]) error {
	for _, attempt := range start.JobRuns {
		if attempt.Spec.RunID != start.RunID || attempt.Spec.StepName != start.Step || attempt.Spec.StepEntry != start.ExpectedEntry+1 {
			return fmt.Errorf("entering step %s of run %s: job run %s must belong to the new step visit", start.Step, start.RunID, attempt.ID)
		}
	}
	set := []string{"step = ?", "step_since = ?", "step_entry = ?"}
	values := []any{start.Step, formatTime(start.At), start.ExpectedEntry + 1}
	if start.Passes != nil {
		encoded, err := writeJSON(start.Passes)
		if err != nil {
			return fmt.Errorf("writing the step of the run %s: %w", start.RunID, err)
		}
		set = append(set, "passes = ?")
		values = append(values, encoded)
	}
	if start.Followed != nil {
		encoded, err := writeJSON(start.Followed)
		if err != nil {
			return fmt.Errorf("writing transitions of run %s: %w", start.RunID, err)
		}
		set = append(set, "followed = ?")
		values = append(values, encoded)
	}
	values = append(values, start.RunID, start.ExpectedEntry, string(workflow.RunRunning))
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx,
			"UPDATE "+s.tables.runs+" SET "+strings.Join(set, ", ")+" WHERE id = ? AND step_entry = ? AND state = ? AND "+s.progressAllowedSQL(), values...)
		if err != nil {
			return fmt.Errorf("writing the step of the run %s: %w", start.RunID, err)
		}
		updated, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("writing the step of the run %s: %w", start.RunID, err)
		}
		if updated == 0 {
			// Distinguish a missing run from a stale entry number.
			return s.stepMoved(ctx, tx, start.RunID)
		}
		events, err := s.readRunInputs(ctx, tx, start.RunID)
		if err != nil {
			return err
		}
		attempts := slices.Clone(start.JobRuns)
		for index := range attempts {
			attempts[index].Spec.Events = events
		}
		if err := s.insertJobRuns(ctx, tx, attempts); err != nil {
			return err
		}
		return s.refreshRunTiming(ctx, tx, start.RunID, start.At)
	})
}

// readRunInputs reads the input sequence in the caller's write. Jobs
// entering the first step must include events accepted just before StartRun.
func (s *Store[J]) readRunInputs(ctx context.Context, tx *sql.Tx, id string) ([]workflow.Event, error) {
	var encoded string
	if err := tx.QueryRowContext(ctx, "SELECT events FROM "+s.tables.runs+" WHERE id = ?", id).Scan(&encoded); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, workflow.ErrNoRun
		}
		return nil, err
	}
	return readJSON[[]workflow.Event](encoded)
}

// stepMoved distinguishes ErrNoRun from ErrRunMoved after a conditional step
// update affects no rows.
func (s *Store[J]) stepMoved(ctx context.Context, tx *sql.Tx, id string) error {
	var entry int
	err := tx.QueryRowContext(ctx, "SELECT step_entry FROM "+s.tables.runs+" WHERE id = ?", id).Scan(&entry)
	if errors.Is(err, sql.ErrNoRows) {
		return workflow.ErrNoRun
	}
	if err != nil {
		return fmt.Errorf("reading current step entry for run %s: %w", id, err)
	}
	return workflow.ErrRunMoved
}

// runRow groups database values so adding a column does not require adding
// arguments to every scan call.
type runRow struct {
	id, workflowID, startStep, elementType, elementID, events string
	workflowRevision                                          int64
	priority                                                  int
	handoverRun, handoverStep                                 sql.NullString
	handoverStepEntry                                         sql.NullInt64
	state, step                                               string
	stepSince                                                 sql.NullString
	stepEntry                                                 int
	result, created                                           string
	started, ended                                            sql.NullString
	followed, passes                                          string
	definitionsVersion                                        sql.NullInt64
	trial                                                     sql.NullString
	arms                                                      string
}

// columns returns scan destinations in runColumns order.
func (r *runRow) columns() []any {
	return []any{&r.id, &r.workflowID, &r.workflowRevision, &r.startStep, &r.elementType, &r.elementID, &r.events,
		&r.priority, &r.handoverRun, &r.handoverStep, &r.handoverStepEntry,
		&r.state, &r.step, &r.stepSince, &r.stepEntry, &r.result, &r.created,
		&r.started, &r.ended, &r.followed, &r.passes, &r.definitionsVersion, &r.trial, &r.arms}
}

// scanRunOfPage reads a run and its pagination row ID.
func scanRunOfPage(rows *sql.Rows) (workflow.Run, int64, error) {
	var rowID int64
	var record runRow
	if err := rows.Scan(append([]any{&rowID}, record.columns()...)...); err != nil {
		return workflow.Run{}, 0, fmt.Errorf("reading a run: %w", err)
	}
	run, err := makeRun(record)
	return run, rowID, err
}

// scanRun reads one row as a run.
func scanRun(row interface{ Scan(...any) error }) (workflow.Run, error) {
	var record runRow
	if err := row.Scan(record.columns()...); err != nil {
		return workflow.Run{}, err
	}
	return makeRun(record)
}

// makeRun decodes stored JSON and timestamps into a run.
func makeRun(row runRow) (workflow.Run, error) {
	events, err := readJSON[[]workflow.Event](row.events)
	if err != nil {
		return workflow.Run{}, fmt.Errorf("the run %s: %w", row.id, err)
	}
	result, err := readJSON[workflow.Result](row.result)
	if err != nil {
		return workflow.Run{}, fmt.Errorf("the run %s: %w", row.id, err)
	}
	followed, err := readJSON[[]workflow.FollowedTransition](row.followed)
	if err != nil {
		return workflow.Run{}, fmt.Errorf("the run %s: %w", row.id, err)
	}
	passes, err := readJSON[[]workflow.Pass](row.passes)
	if err != nil {
		return workflow.Run{}, fmt.Errorf("the run %s: %w", row.id, err)
	}
	created, err := parseTime(row.created)
	if err != nil {
		return workflow.Run{}, fmt.Errorf("the run %s: %w", row.id, err)
	}
	stepSince, err := parseNullableTime(row.stepSince)
	if err != nil {
		return workflow.Run{}, fmt.Errorf("the run %s: %w", row.id, err)
	}
	started, err := parseNullableTime(row.started)
	if err != nil {
		return workflow.Run{}, fmt.Errorf("the run %s: %w", row.id, err)
	}
	ended, err := parseNullableTime(row.ended)
	if err != nil {
		return workflow.Run{}, fmt.Errorf("the run %s: %w", row.id, err)
	}
	var trial *workflow.Trial
	if row.trial.Valid {
		read, err := readJSON[workflow.Trial](row.trial.String)
		if err != nil {
			return workflow.Run{}, fmt.Errorf("the run %s: %w", row.id, err)
		}
		trial = &read
	}
	var arms map[string]string
	if row.arms != "{}" {
		arms, err = readJSON[map[string]string](row.arms)
		if err != nil {
			return workflow.Run{}, fmt.Errorf("the run %s: %w", row.id, err)
		}
	}
	return workflow.Run{
		ID: row.id,
		Spec: workflow.RunSpec{
			WorkflowID:         row.workflowID,
			WorkflowRevision:   row.workflowRevision,
			DefinitionsVersion: row.definitionsVersion.Int64,
			StartStep:          row.startStep,
			Element:            workflow.Element{Type: row.elementType, ID: row.elementID},
			Events:             events,
			Priority:           row.priority,
			Handover:           readHandover(row),
			Trial:              trial,
			Arms:               arms,
		},
		Status: workflow.RunStatus{
			State:        workflow.RunState(row.state),
			Step:         row.step,
			StepSince:    stepSince,
			StepEntry:    row.stepEntry,
			Result:       result,
			CreationTime: created,
			StartTime:    started,
			EndTime:      ended,
			Followed:     followed,
			Passes:       passes,
		},
	}, nil
}

// readHandover decodes a handover or returns nil for a directly requested run.
// All three columns are written together, so handoverRun determines presence.
func readHandover(row runRow) *workflow.Handover {
	if !row.handoverRun.Valid {
		return nil
	}
	return &workflow.Handover{
		RunID:     row.handoverRun.String,
		Step:      row.handoverStep.String,
		StepEntry: int(row.handoverStepEntry.Int64),
	}
}

// DeleteReservedRun removes a finished reserved run and every row the engine
// stored for it: its attempts, history, timing, captured settings and any
// admission identity. Everything is removed in one transaction, so a failure
// leaves the run intact for another attempt rather than a partial record.
//
// Ordinary runs are refused. Run history is operational state an installation
// keeps; only the server's own checks are meant to leave no trace. An unfinished
// run is refused too: its attempts may still hold a slot or a container.
func (s *Store[J]) DeleteReservedRun(ctx context.Context, runID string) error {
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		var state string
		var reserved bool
		err := tx.QueryRowContext(ctx,
			"SELECT r.state, COALESCE(w.reserved, 0) FROM "+s.tables.runs+" r"+
				" LEFT JOIN "+s.tables.workflows+" w ON w.id = r.workflow WHERE r.id = ?", runID).
			Scan(&state, &reserved)
		if errors.Is(err, sql.ErrNoRows) {
			return workflow.ErrNoRun
		}
		if err != nil {
			return fmt.Errorf("reading the run %s: %w", runID, err)
		}
		if !reserved {
			return fmt.Errorf("the run %s does not belong to a reserved workflow and cannot be deleted", runID)
		}
		if !workflow.RunState(state).IsTerminal() {
			return fmt.Errorf("the run %s is %s and cannot be deleted before it ends", runID, state)
		}
		statements := []struct {
			what string
			sql  string
		}{
			{"captured job settings", "DELETE FROM " + s.tables.runtimeConfig + " WHERE kind = 'job' AND id IN (SELECT id FROM " + s.tables.jobRuns + " WHERE run = ?)"},
			{"captured run settings", "DELETE FROM " + s.tables.runtimeConfig + " WHERE kind = 'run' AND id = ?"},
			{"admission identity", "DELETE FROM " + s.tables.admissions + " WHERE run = ?"},
			{"run timing", "DELETE FROM " + s.tables.runTiming + " WHERE run = ?"},
			{"run history", "DELETE FROM " + s.tables.runHistory + " WHERE run = ?"},
			{"attempts", "DELETE FROM " + s.tables.jobRuns + " WHERE run = ?"},
			{"the run", "DELETE FROM " + s.tables.runs + " WHERE id = ?"},
		}
		for _, statement := range statements {
			if _, err := tx.ExecContext(ctx, statement.sql, runID); err != nil {
				return fmt.Errorf("deleting %s of run %s: %w", statement.what, runID, err)
			}
		}
		return nil
	})
}

// loadRunPipelines reads one bounded page in a single query. Only step names and
// entry identifiers leave the database; job declarations and attempts are not loaded.
func (s *Store[J]) loadRunPipelines(ctx context.Context, tx *sql.Tx, runs []workflow.Run) error {
	if len(runs) == 0 {
		return nil
	}
	ids := make([]any, len(runs))
	indexes := make(map[string]int, len(runs))
	for i := range runs {
		ids[i] = runs[i].ID
		indexes[runs[i].ID] = i
	}
	query := "SELECT r.id, json_extract(step.value, '$.Name'), (SELECT json_group_array(DISTINCT h.step_entry) FROM " + s.tables.runHistory + " h WHERE h.run = r.id AND h.step = json_extract(step.value, '$.Name') AND h.kind = 'step-entered') FROM " + s.tables.runs + " r, json_each(COALESCE(json_extract(r.workflow_spec, '$.Steps'), '[]')) step WHERE r.id IN (" + placeholders(len(ids)) + ") ORDER BY r.id, CAST(step.key AS INTEGER)"
	rows, err := tx.QueryContext(ctx, query, ids...)
	if err != nil {
		return fmt.Errorf("reading run pipelines: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var step workflow.RunStep
		var entries string
		if err := rows.Scan(&id, &step.Name, &entries); err != nil {
			return err
		}
		run := &runs[indexes[id]]
		if err := json.Unmarshal([]byte(entries), &step.Entries); err != nil {
			return fmt.Errorf("reading step entries: %w", err)
		}
		// The current entry can be visible just before its diagnostic history event.
		if run.Status.Step == step.Name && run.Status.StepEntry > 0 && !slices.Contains(step.Entries, run.Status.StepEntry) {
			step.Entries = append(step.Entries, run.Status.StepEntry)
		}
		slices.Sort(step.Entries)
		step.Visits = len(step.Entries)
		run.Pipeline = append(run.Pipeline, step)
	}
	return rows.Err()
}
