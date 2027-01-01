package activity

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"strings"
	"sync/atomic"
	"time"

	"code.kilantis.com/ordos/internal/db"
)

//go:embed schema
var schema embed.FS

func Schema() (string, fs.FS, error) {
	files, err := fs.Sub(schema, "schema")
	return "activity", files, err
}

// Store keeps the calls in the database of the items they cite, so a change
// and its record commit together.
type Store struct{ db *db.Database }

func New(database *db.Database) *Store { return &Store{db: database} }

// Record adds a job's calls within the transaction that made them. It ignores
// the calls of a person.
func (s *Store) Record(ctx context.Context, tx *sql.Tx, caller Caller, calls ...Call) error {
	if !caller.IsJob() {
		return nil
	}
	at := time.Now().UTC().Format(time.RFC3339Nano)
	for _, call := range calls {
		if call.Outcome == "" {
			call.Outcome = Retained
		}
		var version, before Version
		if call.Version != nil {
			version = *call.Version
		}
		if call.Before != nil {
			before = *call.Before
		}
		var group Group
		if caller.Group != nil {
			group = *caller.Group
			// Another job may choose the same ID.
			group.ID = caller.JobRunID + "/" + group.ID
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO ordos_activity"+
			" (run_id,job_run_id,api,resource,operation,outcome,element,key,query,submitted,item,revision,before_item,before_revision,group_id,group_operation,group_root,at)"+
			" VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
			caller.RunID, caller.JobRunID, caller.API, call.Resource, call.Operation, call.Outcome, call.Element, call.Key, call.Query, call.Submitted,
			version.Item, version.Revision, before.Item, before.Revision, group.ID, group.Operation, group.Root, at); err != nil {
			return fmt.Errorf("recording a job's call: %w", err)
		}
	}
	if tracked, found := ctx.Value(trackKey{}).(*Tracked); found {
		for _, call := range calls {
			tracked.recorded.Store(true)
			if call.Outcome == Unretained {
				tracked.unretained.Store(true)
			}
		}
	}
	return nil
}

type trackKey struct{}

// Tracked tells what a request recorded.
type Tracked struct{ recorded, unretained atomic.Bool }

// Recorded reports whether a call was recorded.
func (t *Tracked) Recorded() bool { return t.recorded.Load() }

// Unretained reports whether a recorded call was not retained.
func (t *Tracked) Unretained() bool { return t.unretained.Load() }

// Track returns a context that knows the calls recorded with it.
func Track(ctx context.Context) (context.Context, *Tracked) {
	tracked := new(Tracked)
	return context.WithValue(ctx, trackKey{}, tracked), tracked
}

// Add records calls that changed nothing in the database.
func (s *Store) Add(ctx context.Context, caller Caller, calls ...Call) error {
	if !caller.IsJob() || len(calls) == 0 {
		return nil
	}
	return s.db.Write(ctx, func(tx *sql.Tx) error { return s.Record(ctx, tx, caller, calls...) })
}

// Cited builds a SQL condition that matches revisions referenced by run activity.
// Stores retain matching revisions until those references expire.
func Cited(item, revision string) string {
	return "(EXISTS(SELECT 1 FROM ordos_activity a WHERE a.item=" + item + " AND a.revision=" + revision + ")" +
		" OR EXISTS(SELECT 1 FROM ordos_activity a WHERE a.before_item=" + item + " AND a.before_revision=" + revision + "))"
}

// Cites reports whether one of the run's calls read, wrote or replaced a
// revision.
func (s *Store) Cites(ctx context.Context, tx *sql.Tx, runID string, version Version) (bool, error) {
	var cited bool
	err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM ordos_activity WHERE item=?1 AND revision=?2 AND run_id=?3)"+
		" OR EXISTS(SELECT 1 FROM ordos_activity WHERE before_item=?1 AND before_revision=?2 AND run_id=?3)",
		version.Item, version.Revision, runID).Scan(&cited)
	return cited, err
}

func (s *Store) List(ctx context.Context, filter Filter) (Page, error) {
	page := Page{Calls: []Call{}}
	if filter.RunID == "" || filter.Limit < 1 || filter.Limit > 1000 || filter.Before < 0 {
		return page, fmt.Errorf("a run and a limit of 1 to 1000 are required: %w", ErrInvalid)
	}
	where, args := []string{"run_id=?"}, []any{filter.RunID}
	for _, field := range []struct{ column, value string }{
		{"api", string(filter.API)}, {"resource", string(filter.Resource)}, {"outcome", string(filter.Outcome)},
		{"operation", filter.Operation}, {"key", filter.Key}, {"group_id", filter.GroupID},
	} {
		if field.value != "" {
			where, args = append(where, field.column+"=?"), append(args, field.value)
		}
	}
	if filter.Item != "" {
		where, args = append(where, "(item=? OR before_item=?)"), append(args, filter.Item, filter.Item)
	}
	if filter.JobRunIDs != nil {
		if len(filter.JobRunIDs) == 0 {
			return page, nil
		}
		where = append(where, "job_run_id IN ("+strings.TrimSuffix(strings.Repeat("?,", len(filter.JobRunIDs)), ",")+")")
		for _, id := range filter.JobRunIDs {
			args = append(args, id)
		}
	}
	if filter.Changes != nil {
		not := "NOT "
		if !*filter.Changes {
			not = ""
		}
		where, args = append(where, "operation "+not+"IN (?,?,?)"), append(args, List, Read, Search)
	}
	if filter.Text != "" {
		where, args = append(where, "(instr(lower(key),lower(?))>0 OR instr(lower(query),lower(?))>0)"), append(args, filter.Text, filter.Text)
	}
	if filter.Prefix != "" {
		where, args = append(where, "substr(key,1,length(?))=?"), append(args, filter.Prefix, filter.Prefix)
	}
	// A command counts all its calls the filter selects, whatever the page.
	latest, count, grouping, paged := "id", "1", "", "1"
	if filter.Grouped {
		// SQLite takes the other columns from the row of the maximum.
		latest, count, grouping = "max(id)", "count(*)", " GROUP BY CASE WHEN group_id='' THEN id ELSE group_id END"
	}
	if filter.Before > 0 {
		paged, args = "id<?", append(args, filter.Before)
	}
	args = append(args, filter.Limit+1)
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT * FROM (SELECT "+latest+" AS id,job_run_id,api,resource,operation,outcome,element,key,query,submitted,item,revision,before_item,before_revision,content_removed,"+
			"group_id,group_operation,group_root,"+count+",at FROM ordos_activity WHERE "+strings.Join(where, " AND ")+grouping+") WHERE "+paged+" ORDER BY id DESC LIMIT ?", args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if len(page.Calls) == filter.Limit {
				page.Next = page.Calls[len(page.Calls)-1].ID
				break
			}
			var call Call
			var version, before Version
			var group Group
			var at string
			if err := rows.Scan(&call.ID, &call.JobRunID, &call.API, &call.Resource, &call.Operation, &call.Outcome, &call.Element, &call.Key, &call.Query, &call.Submitted,
				&version.Item, &version.Revision, &before.Item, &before.Revision, &call.ContentRemoved, &group.ID, &group.Operation, &group.Root, &group.Count, &at); err != nil {
				return err
			}
			if group.ID != "" {
				call.Group = &group
			}
			if version.Item != "" {
				call.Version = &version
			}
			if before.Item != "" {
				call.Before = &before
			}
			if call.At, err = time.Parse(time.RFC3339Nano, at); err != nil {
				return err
			}
			page.Calls = append(page.Calls, call)
		}
		return rows.Err()
	})
	return page, err
}

// Forget removes a run's calls. The revisions only they cited become eligible
// for cleanup.
func (s *Store) Forget(ctx context.Context, runID string) error {
	if runID == "" {
		return fmt.Errorf("a run is required: %w", ErrInvalid)
	}
	return s.db.Write(ctx, func(tx *sql.Tx) error { return s.ForgetTx(ctx, tx, runID) })
}

// UnretainedContent is the SQL condition that an activity row still holds what
// an unretained write sent.
func UnretainedContent(row string) string {
	return row + ".outcome='" + string(Unretained) + "' AND (" + row + ".item<>'' OR " + row + ".submitted<>'')"
}

// RemoveUnretainedTx clears the content of unretained writes while preserving
// the run's activity records.
func (s *Store) RemoveUnretainedTx(ctx context.Context, tx *sql.Tx, runID string) error {
	_, err := tx.ExecContext(ctx, "UPDATE ordos_activity AS a SET item='',revision=0,submitted='',content_removed=1 WHERE a.run_id=? AND "+UnretainedContent("a"), runID)
	return err
}

func (s *Store) ForgetTx(ctx context.Context, tx *sql.Tx, runID string) error {
	_, err := tx.ExecContext(ctx, "DELETE FROM ordos_activity WHERE run_id=?", runID)
	return err
}
