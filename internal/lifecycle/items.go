package lifecycle

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

// ErrKept says that an item no longer meets the conditions of the rule that
// selected it.
var ErrKept = errors.New("the item no longer matches the rule")

// Items finds what rules match. Work in progress never matches: neither what
// belongs to an unfinished run, nor what an unfinished run reads from a
// finished one.
type Items struct {
	db *db.Database
	// Tables of the workflow store, which holds the elements, and of the
	// execution store.
	runs, jobs, workflows, elements, progress, logDeletions string
}

func NewItems(database *db.Database, workflowPrefix, executionPrefix string) *Items {
	return &Items{db: database, runs: workflowPrefix + "workflow_runs", jobs: workflowPrefix + "job_runs", workflows: workflowPrefix + "workflows",
		elements: workflowPrefix + "elements", progress: executionPrefix + "job_progress", logDeletions: executionPrefix + "log_deletions"}
}

const timeLayout = "2006-01-02T15:04:05.000000000Z"

// selection is a query of one column, item, that identifies what a rule
// matches: an element as type/id, a key, a run or an audit record.
type selection struct {
	from  string
	where []string
	args  []any
}

func (q *selection) and(condition string, args ...any) {
	q.where, q.args = append(q.where, condition), append(q.args, args...)
}

func (q *selection) sql() string {
	if len(q.where) == 0 {
		return q.from
	}
	return q.from + " WHERE " + strings.Join(q.where, " AND ")
}

// namespace is the SQL text of the namespace a function gives to a column.
func namespace(name func(string) string, column string) string {
	return "'" + name("'||"+column+"||'") + "'"
}

func (s *Items) matching(rule Rule, now time.Time) selection {
	before := func(age Age) string { return now.Add(-time.Duration(age)).UTC().Format(timeLayout) }
	var q selection
	var written, size, element string
	switch rule.Kind {
	case Context:
		q.from = "SELECT e.type||'/'||e.id AS item FROM " + s.elements + " e"
		q.and("e.type<>?", workflow.TrialElementType)
		q.and("NOT EXISTS(SELECT 1 FROM " + s.runs + " u WHERE u.element_type=e.type AND u.element_id=e.id AND " + unfinished("u") + ")")
		q.and("(EXISTS(SELECT 1 FROM ordos_corpus_entries d WHERE d.collection='memory' AND d.element=e.type||'/'||e.id)" +
			" OR EXISTS(SELECT 1 FROM ordos_resource_objects o WHERE o.namespace=" + namespace(objects.Layer, "e.type||'/'||e.id") + ")" +
			" OR EXISTS(SELECT 1 FROM " + s.runs + " r JOIN ordos_outputs p ON p.run=r.id WHERE r.element_type=e.type AND r.element_id=e.id AND p.removed=0 AND " + s.unread("r") + "))")
		element = "e"
	case Memory, Knowledge:
		q.from = "SELECT d.key AS item FROM ordos_corpus_entries d"
		q.and("d.collection=?", string(rule.Kind))
		q.and("d.element='' AND d.state<>'deleted'")
		written, size = "d.updated_at", "octet_length(d.text)"
		if rule.Kind == Knowledge {
			files := "FROM ordos_resource_objects o WHERE o.namespace=" + namespace(objects.Attachments, "d.key")
			written = "max(" + written + ",coalesce((SELECT max(o.updated_at) " + files + "),''))"
			size += "+coalesce((SELECT sum(o.size) " + files + "),0)"
		}
	case Files:
		q.from = "SELECT o.key AS item FROM ordos_resource_objects o"
		q.and("o.namespace=?", objects.Files)
		written, size = "o.updated_at", "o.size"
	case Conversations:
		q.from = "SELECT c.id AS item FROM ordos_conversations c"
		if rule.ElementOlderThan != nil || rule.ElementClosedFor != nil {
			q.from += " JOIN " + s.elements + " e ON e.type=c.element_type AND e.id=c.element_id"
		}
		q.and("c.closed=1 AND NOT EXISTS(SELECT 1 FROM " + s.runs + " u WHERE u.id=c.run AND " + unfinished("u") + ")")
		written, size, element = "c.updated_at", "c.bytes", "e"
	case Audit:
		q.from = "SELECT a.id AS item FROM ordos_audit a"
		written = "a.at"
	default:
		q.from = "SELECT r.id AS item FROM " + s.runs + " r"
		if rule.ElementOlderThan != nil || rule.ElementClosedFor != nil {
			q.from += " JOIN " + s.elements + " e ON e.type=r.element_type AND e.id=r.element_id"
		}
		q.and(finished("r"))
		element = "e"
	}
	jobs := s.jobs + " j LEFT JOIN " + s.progress + " p ON p.job_run=j.id WHERE j.run=r.id"
	switch rule.Kind {
	case Scratch:
		scratch := namespace(objects.Scratch, "r.id")
		q.and("EXISTS(SELECT 1 FROM ordos_resource_objects o WHERE o.namespace=" + scratch + ")")
		size = "(SELECT coalesce(sum(o.size),0) FROM ordos_resource_objects o WHERE o.namespace=" + scratch + ")"
	case Unretained:
		q.and("EXISTS(SELECT 1 FROM ordos_activity a WHERE a.run_id=r.id AND " + activity.UnretainedContent("a") + ")")
	case Runs, Trials, Logs:
		if rule.Kind == Trials {
			q.and("r.trial IS NOT NULL")
		} else {
			q.and("r.trial IS NULL AND r.workflow NOT IN (SELECT w.id FROM " + s.workflows + " w WHERE w.reserved=1)")
		}
		// Until then, a container may still run or the logs still move.
		q.and("NOT EXISTS(SELECT 1 FROM " + jobs + " AND coalesce(p.log_archived,0)=0)")
		if rule.Kind == Logs {
			q.and("EXISTS(SELECT 1 FROM " + jobs + " AND p.log_removed=0)")
		} else {
			q.and(s.unread("r"))
		}
	}
	if rule.ElementOlderThan != nil {
		q.and(element+".created_at<=?", before(*rule.ElementOlderThan))
	}
	if rule.ElementClosedFor != nil {
		q.and(element+".status='closed' AND "+element+".status_changed_at<=?", before(*rule.ElementClosedFor))
	}
	if rule.EntryUnchangedFor != nil {
		q.and(written+"<=?", before(*rule.EntryUnchangedFor))
	}
	if rule.RunEndedFor != nil {
		q.and("coalesce(r.ended_at,r.created_at)<=?", before(*rule.RunEndedFor))
	}
	if rule.SizeOver != nil {
		q.and(size+">?", int64(*rule.SizeOver))
	}
	return q
}

func finished(run string) string { return run + ".state IN (" + finishedStates() + ")" }

func unfinished(run string) string { return run + ".state NOT IN (" + finishedStates() + ")" }

func finishedStates() string {
	states := make([]string, 0, 3)
	for _, state := range workflow.TerminalRunStates() {
		states = append(states, "'"+string(state)+"'")
	}
	return strings.Join(states, ",")
}

// unread is the condition that no unfinished run reads what a run produced: a
// trial that replays it, or a run one of its steps started.
func (s *Items) unread(run string) string {
	return run + ".id NOT IN (SELECT json_extract(u.trial,'$.Replay.RunID') FROM " + s.runs + " u WHERE " + unfinished("u") + " AND json_extract(u.trial,'$.Replay.RunID') IS NOT NULL" +
		" UNION SELECT json_extract(v.value,'$.Source.RunID') FROM " + s.runs + " u,json_each(u.events) v WHERE " + unfinished("u") + " AND json_extract(v.value,'$.Source.RunID') IS NOT NULL)"
}

// RemovedOutputTx checks only successful producers whose outputs the replay reads.
func (s *Items) RemovedOutputTx(ctx context.Context, tx *sql.Tx, run string, selected func(entry int, step, job string) bool) (bool, error) {
	rows, err := tx.QueryContext(ctx, "SELECT j.step_entry,j.step,j.job FROM "+s.jobs+" j WHERE j.run=? AND j.state=? AND EXISTS (SELECT 1 FROM ordos_outputs o WHERE o.job_run=j.id AND o.removed=1 AND o.outcome='retained')", run, workflow.JobRunSucceeded)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var entry int
		var step, job string
		if err := rows.Scan(&entry, &step, &job); err != nil {
			return false, err
		}
		if selected(entry, step, job) {
			return true, nil
		}
	}
	return false, rows.Err()
}

// Counts previews all rules against the same snapshot.
func (s *Items) Counts(ctx context.Context, rules Rules, now time.Time) ([]int, error) {
	if err := rules.Check(); err != nil {
		return nil, err
	}
	counts := make([]int, len(rules))
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		for i, rule := range rules {
			q := s.matching(rule, now)
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM ("+q.sql()+")", q.args...).Scan(&counts[i]); err != nil {
				return err
			}
		}
		return nil
	})
	return counts, err
}

// Page lists up to limit items a rule matches, in order, after the given one.
// Audit records have no page: RemoveAudit deletes them together.
func (s *Items) Page(ctx context.Context, rule Rule, now time.Time, after string, limit int) ([]string, error) {
	return s.page(ctx, s.matching(rule, now), after, limit)
}

func (s *Items) page(ctx context.Context, q selection, after string, limit int) ([]string, error) {
	var items []string
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT item FROM ("+q.sql()+") WHERE item>? ORDER BY item LIMIT ?", append(q.args, after, limit)...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item string
			if err := rows.Scan(&item); err != nil {
				return err
			}
			items = append(items, item)
		}
		return rows.Err()
	})
	return items, err
}

// OutputRunsTx lists the finished runs of an element whose outputs are kept and
// that no unfinished run reads.
func (s *Items) OutputRunsTx(ctx context.Context, tx *sql.Tx, element string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, "SELECT r.id FROM "+s.runs+" r WHERE r.element_type||'/'||r.element_id=? AND "+finished("r")+
		" AND EXISTS(SELECT 1 FROM ordos_outputs p WHERE p.run=r.id AND p.removed=0) AND "+s.unread("r"), element)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var runs []string
	for rows.Next() {
		var run string
		if err := rows.Scan(&run); err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}
	return runs, rows.Err()
}

// CheckTx returns ErrKept unless a rule still matches an item, in the
// transaction that removes it.
func (s *Items) CheckTx(ctx context.Context, tx *sql.Tx, rule Rule, now time.Time, item string) error {
	q := s.matching(rule, now)
	var matches bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM ("+q.sql()+") WHERE item=?)", append(q.args, item)...).Scan(&matches); err != nil {
		return err
	}
	if !matches {
		return ErrKept
	}
	return nil
}

// RemoveAudit deletes up to limit audit records a rule matches, oldest first.
func (s *Items) RemoveAudit(ctx context.Context, rule Rule, now time.Time, limit int) (int, error) {
	q := s.matching(rule, now)
	var removed int64
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, "DELETE FROM ordos_audit WHERE id IN ("+q.sql()+" ORDER BY a.at,a.id LIMIT ?)", append(q.args, limit)...)
		if err != nil {
			return err
		}
		removed, err = result.RowsAffected()
		return err
	})
	return int(removed), err
}

// RemoveUnusedInputs drops the received events that no run has any more.
func (s *Items) RemoveUnusedInputs(ctx context.Context) error {
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		// '0' follows '/', which ends the prefix.
		_, err := tx.ExecContext(ctx, "DELETE FROM ordos_resource_namespaces WHERE name>='input/' AND name<'input0' AND name NOT IN"+
			" (SELECT json_extract(v.value,'$.Key') FROM "+s.runs+" r,json_each(r.events) v WHERE json_extract(v.value,'$.Key') IS NOT NULL)")
		return err
	})
}

// RemoveLogsTx makes the logs unavailable and queues their archives in the
// same transaction. The queue survives the deletion of the run itself.
func (s *Items) RemoveLogsTx(ctx context.Context, tx *sql.Tx, run string) error {
	jobs := "SELECT id FROM " + s.jobs + " WHERE run=?"
	if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO "+s.logDeletions+" SELECT job_run FROM "+s.progress+" WHERE log_removed=0 AND job_run IN ("+jobs+")", run); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "UPDATE "+s.progress+" SET log_removed=1 WHERE job_run IN ("+jobs+")", run)
	return err
}

// CollectLogs retries failed deletions on the next sweep without blocking later attempts.
func (s *Items) CollectLogs(ctx context.Context, limit int, remove func(context.Context, string) error) error {
	q := selection{from: "SELECT job_run AS item FROM " + s.logDeletions}
	var first error
	for after := ""; ; {
		jobs, err := s.page(ctx, q, after, limit)
		if err != nil {
			return errors.Join(first, err)
		}
		var done []string
		for _, job := range jobs {
			if err := remove(ctx, job); err != nil {
				if first == nil {
					first = err
				}
			} else {
				done = append(done, job)
			}
		}
		if len(done) > 0 {
			err = s.db.Write(ctx, func(tx *sql.Tx) error {
				for _, job := range done {
					if _, err := tx.ExecContext(ctx, "DELETE FROM "+s.logDeletions+" WHERE job_run=?", job); err != nil {
						return err
					}
				}
				return nil
			})
			if err != nil {
				return errors.Join(first, err)
			}
		}
		if len(jobs) < limit {
			return first
		}
		after = jobs[len(jobs)-1]
	}
}
