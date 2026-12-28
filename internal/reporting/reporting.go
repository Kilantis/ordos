// Package reporting provides read-only queries across runs and execution usage.
// It does not drive scheduling or change component state.
package reporting

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	// Embedded zone data makes timeZone support independent of the host's zoneinfo.
	_ "time/tzdata"

	"code.kilantis.com/ordos/internal/corpus/entrykey"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/workflow"
)

type Store struct {
	database          *db.Database
	runs, jobs, usage string
	runTiming         string
	history           string
	// elements and entries are the element store's tables, which share the
	// workflow store's prefix.
	elements, entries, entryChanges string
}

var tablePrefix = regexp.MustCompile(`^([a-z_][a-z0-9_]*)?$`)

func New(database *db.Database, workflowPrefix, executionPrefix string) (*Store, error) {
	if !tablePrefix.MatchString(workflowPrefix) || !tablePrefix.MatchString(executionPrefix) {
		return nil, fmt.Errorf("invalid reporting table prefix")
	}
	return &Store{database: database, runs: workflowPrefix + "workflow_runs", jobs: workflowPrefix + "job_runs", runTiming: workflowPrefix + "run_timing", history: workflowPrefix + "run_history",
		elements: workflowPrefix + "elements", entries: workflowPrefix + "element_entries", entryChanges: workflowPrefix + "element_entry_changes", usage: executionPrefix + "job_usage"}, nil
}

// maxRuns bounds the run IDs of one query, matching the largest page of runs.
const maxRuns = 200

// Query selects a half-open UTC time interval. Usage uses report acceptance time;
// run statistics use run creation or end time and the run's current state.
type Query struct {
	From        time.Time `json:"from,omitzero"`
	To          time.Time `json:"to,omitzero"`
	Workflow    string    `json:"workflow,omitempty"`
	ElementType string    `json:"elementType,omitempty"`
	ElementID   string    `json:"elementId,omitempty"`
	// Runs selects any of these runs; empty selects all runs.
	Runs      []string `json:"runs,omitempty"`
	Execution string   `json:"execution,omitempty"`
	Model     string   `json:"model,omitempty"`
	// RunStates selects usage reports whose run is currently in one of these states.
	RunStates []string `json:"runStates,omitempty"`
	// Time names the run timestamp used by From, To and time grouping: "created"
	// (the default) or "ended", which selects completed runs only.
	Time string `json:"time,omitempty"`
	// TimeZone is the IANA zone of day and hour keys; empty means UTC.
	TimeZone string `json:"timeZone,omitempty"`
	GroupBy  string `json:"groupBy,omitempty"`
	// Experiment names the one whose arms group the runs; the runs outside it
	// are left out, and so are trials.
	Experiment string `json:"experiment,omitempty"`
	After      string `json:"after,omitempty"`
	Limit      int    `json:"limit"`
}

// Check validates the fields every query shares.
func (q Query) Check() error {
	if !q.From.IsZero() && !q.To.IsZero() && !q.From.Before(q.To) {
		return fmt.Errorf("from must precede to")
	}
	if q.Limit < 1 || q.Limit > 200 {
		return fmt.Errorf("limit must be between 1 and 200")
	}
	switch q.GroupBy {
	case "", "workflow", "element", "model", "day", "hour", "step", "job", "run", "arm":
	default:
		return fmt.Errorf("unknown grouping")
	}
	if (q.GroupBy == "arm") != (q.Experiment != "") {
		return fmt.Errorf("arm grouping and an experiment go together")
	}
	if q.Experiment != "" && !entrykey.Slug(q.Experiment) {
		return fmt.Errorf("invalid experiment name")
	}
	switch q.Time {
	case "", "created", "ended":
	default:
		return fmt.Errorf("time must be created or ended")
	}
	if _, err := location(q.TimeZone); err != nil {
		return err
	}
	if len(q.Runs) > maxRuns {
		return fmt.Errorf("at most %d runs per query", maxRuns)
	}
	return checkRunStates(q.RunStates)
}

// CheckStatistics validates q for run statistics, or for attempt statistics
// when attempts is set.
func (q Query) CheckStatistics(attempts bool) error {
	if err := q.Check(); err != nil {
		return err
	}
	switch {
	case q.Model != "" || q.GroupBy == "model":
		return fmt.Errorf("model filters belong to usage statistics")
	case !attempts && (q.GroupBy == "step" || q.GroupBy == "job" || q.Execution != ""):
		return fmt.Errorf("step, job and execution require job statistics")
	case q.GroupBy == "run":
		return fmt.Errorf("run grouping belongs to usage statistics")
	case len(q.RunStates) > 0:
		return fmt.Errorf("runState belongs to usage statistics")
	case attempts && q.Time != "":
		return fmt.Errorf("time belongs to run statistics")
	}
	return nil
}

// CheckUsage validates q for usage statistics.
func (q Query) CheckUsage() error {
	if err := q.Check(); err != nil {
		return err
	}
	if q.Time != "" {
		return fmt.Errorf("time belongs to run statistics")
	}
	return nil
}

// arm returns the SQL expression of the arm a checked query groups a run by, and
// the condition that selects the runs of its experiment.
func (s *Store) arm(q Query, run string) (value, condition string) {
	// The name is a slug, which needs no escaping.
	value = "(SELECT json_extract(a.arms,'$.\"" + q.Experiment + "\"') FROM " + s.runs + " a WHERE a.id=" + run + " AND a.trial IS NULL)"
	return value, " AND " + value + " IS NOT NULL"
}

func checkRunStates(states []string) error {
	for _, state := range states {
		switch workflow.RunState(state) {
		case workflow.RunQueued, workflow.RunRunning, workflow.RunPaused, workflow.RunSucceeded, workflow.RunFailed, workflow.RunCancelled:
		default:
			return fmt.Errorf("invalid run state")
		}
	}
	return nil
}

// location resolves an IANA zone name; empty means UTC. Local is refused
// because it names the server's own zone.
func location(name string) (*time.Location, error) {
	if name == "Local" {
		return nil, fmt.Errorf("unknown time zone")
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("unknown time zone")
	}
	return loc, nil
}

const timeLayout = "2006-01-02T15:04:05.000000000Z07:00"

func timestamp(at time.Time) string { return at.UTC().Format(timeLayout) }
func placeholders(n int) string     { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }
func filter(q Query, at, runIDColumn string) (string, []any) {
	clause := "1=1"
	args := []any{}
	for _, v := range []struct{ column, value string }{{"j.workflow", q.Workflow}, {"j.element_type", q.ElementType}, {"j.element_id", q.ElementID}, {"j.id", q.Execution}} {
		if v.value != "" {
			clause += " AND " + v.column + "=?"
			args = append(args, v.value)
		}
	}
	if len(q.Runs) > 0 {
		clause += " AND " + runIDColumn + " IN (" + placeholders(len(q.Runs)) + ")"
		for _, run := range q.Runs {
			args = append(args, run)
		}
	}
	if !q.From.IsZero() {
		clause += " AND " + at + ">=?"
		args = append(args, timestamp(q.From))
	}
	if !q.To.IsZero() {
		clause += " AND " + at + "<?"
		args = append(args, timestamp(q.To))
	}
	return clause, args
}

// zoneOffset is a UTC offset in effect from start until the next offset starts.
type zoneOffset struct {
	start   time.Time
	seconds int
}

// zoneOffsets lists the offsets of loc in effect from first to last.
func zoneOffsets(loc *time.Location, first, last time.Time) []zoneOffset {
	var offsets []zoneOffset
	for at := first; ; {
		local := at.In(loc)
		_, seconds := local.Zone()
		if len(offsets) == 0 || offsets[len(offsets)-1].seconds != seconds {
			offsets = append(offsets, zoneOffset{start: at, seconds: seconds})
		}
		_, end := local.ZoneBounds()
		if end.IsZero() || end.After(last) {
			return offsets
		}
		at = end
	}
}

// timeKey returns an SQL expression for the local day or hour, per q.GroupBy,
// of the stored UTC timestamp column. Each row is shifted by the offset in
// effect at its instant. When the zone's offset can change, the offsets cover
// the earliest to the latest timestamp of the rows that selection
// (" FROM ... WHERE ...") and args select, so an omitted from or to needs no
// substitute bound.
func timeKey(ctx context.Context, tx *sql.Tx, q Query, column, selection string, args []any) (string, error) {
	loc, err := location(q.TimeZone)
	if err != nil {
		return "", err
	}
	format := "%Y-%m-%d"
	if q.GroupBy == "hour" {
		format = "%Y-%m-%dT%H"
	}
	now := time.Now()
	offsets := zoneOffsets(loc, now, now)
	if start, end := now.In(loc).ZoneBounds(); !start.IsZero() || !end.IsZero() {
		var first, last sql.NullString
		if err := tx.QueryRowContext(ctx, "SELECT min("+column+"),max("+column+")"+selection, args...).Scan(&first, &last); err != nil {
			return "", fmt.Errorf("read the selected time span: %w", err)
		}
		if first.Valid {
			from, err := time.Parse(timeLayout, first.String)
			if err != nil {
				return "", err
			}
			to, err := time.Parse(timeLayout, last.String)
			if err != nil {
				return "", err
			}
			offsets = zoneOffsets(loc, from, to)
		}
	}
	shift := strconv.Itoa(offsets[len(offsets)-1].seconds)
	if len(offsets) > 1 {
		var b strings.Builder
		b.WriteString("CASE")
		for i, offset := range offsets[1:] {
			// Stored timestamps use timeLayout in UTC, so text order is time order.
			fmt.Fprintf(&b, " WHEN %s<'%s' THEN %d", column, timestamp(offset.start), offsets[i].seconds)
		}
		b.WriteString(" ELSE " + shift + " END")
		shift = b.String()
	}
	return "strftime('" + format + "',substr(" + column + ",1,19),(" + shift + ")||' seconds')", nil
}

func queryRows[T any](ctx context.Context, tx *sql.Tx, query string, args []any, scan func(*sql.Rows) (T, error)) ([]T, error) {
	result := []T{}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return result, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}
func read[T any](ctx context.Context, database *db.Database, query string, args []any, scan func(*sql.Rows) (T, error)) ([]T, error) {
	result := []T{}
	err := database.Read(ctx, func(tx *sql.Tx) error {
		var err error
		result, err = queryRows(ctx, tx, query, args, scan)
		return err
	})
	return result, err
}
