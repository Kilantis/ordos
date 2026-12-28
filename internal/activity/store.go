package activity

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/db"
)

//go:embed schema
var schema embed.FS

func Schema() (string, fs.FS, error) {
	files, err := fs.Sub(schema, "schema")
	return "activity", files, err
}

var ErrInvalid = errors.New("invalid activity request")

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
		if _, err := tx.ExecContext(ctx, "INSERT INTO ordos_activity"+
			" (run_id,job_run_id,api,resource,operation,outcome,element,key,query,item,revision,before_item,before_revision,at)"+
			" VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
			caller.RunID, caller.JobRunID, caller.API, call.Resource, call.Operation, call.Outcome, call.Element, call.Key, call.Query,
			version.Item, version.Revision, before.Item, before.Revision, at); err != nil {
			return fmt.Errorf("recording a job's call: %w", err)
		}
	}
	return nil
}

// Add records calls that changed nothing in the database.
func (s *Store) Add(ctx context.Context, caller Caller, calls ...Call) error {
	if !caller.IsJob() || len(calls) == 0 {
		return nil
	}
	return s.db.Write(ctx, func(tx *sql.Tx) error { return s.Record(ctx, tx, caller, calls...) })
}

// Cited is the SQL condition that a call cites the revision named by two
// column expressions. Stores keep the revisions it holds for.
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
		{"operation", filter.Operation}, {"item", filter.Item}, {"key", filter.Key},
	} {
		if field.value != "" {
			where, args = append(where, field.column+"=?"), append(args, field.value)
		}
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
	if filter.Before > 0 {
		where, args = append(where, "id<?"), append(args, filter.Before)
	}
	args = append(args, filter.Limit+1)
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT id,job_run_id,api,resource,operation,outcome,element,key,query,item,revision,before_item,before_revision,at"+
			" FROM ordos_activity WHERE "+strings.Join(where, " AND ")+" ORDER BY id DESC LIMIT ?", args...)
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
			var at string
			if err := rows.Scan(&call.ID, &call.JobRunID, &call.API, &call.Resource, &call.Operation, &call.Outcome, &call.Element, &call.Key, &call.Query,
				&version.Item, &version.Revision, &before.Item, &before.Revision, &at); err != nil {
				return err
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
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM ordos_activity WHERE run_id=?", runID)
		return err
	})
}
