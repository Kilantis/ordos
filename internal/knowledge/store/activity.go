package store

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/knowledge"
)

func (s *Store) WithActor(runID, jobID string) *Store {
	copy := *s
	copy.runID, copy.jobID = runID, jobID
	return &copy
}

func (s *Store) recordActivity(ctx context.Context, tx *sql.Tx, runID, jobID string, d knowledge.Entry, operation string, before int64) error {
	// A concurrent replacement and cleanup may have removed the observed revision.
	// Verify it under the writer lock so the new reference protects existing content.
	var exists bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+s.table+" WHERE id=? AND revision=? UNION ALL SELECT 1 FROM "+s.revisions+" WHERE entry=? AND revision=?)", d.ID, d.Revision, d.ID, d.Revision).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return corpus.ErrConflict
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO "+s.activity+" (run_id,job_id,entry,revision,before_revision,scope,key,operation,at) VALUES (?,?,?,?,?,?,?,?,?) ON CONFLICT DO NOTHING", runID, jobID, d.ID, d.Revision, before, d.Scope.String(), d.Key, operation, time.Now().UTC().Format(timestampFormat))
	return err
}

func (s *Store) Activity(ctx context.Context, q knowledge.ActivityQuery) (corpus.Page[knowledge.Activity], error) {
	page := corpus.Page[knowledge.Activity]{Items: []knowledge.Activity{}}
	cursor, err := pageParams(q.Limit, s.limits.Load().PageItems, q.Cursor)
	if err != nil {
		return page, err
	}
	where := []string{"run_id=?"}
	args := []any{q.RunID}
	if cursor > 0 {
		where = append(where, "seq<?")
		args = append(args, cursor)
	}
	if q.JobID != "" {
		where = append(where, "job_id=?")
		args = append(args, q.JobID)
	}
	if q.JobIDs != nil {
		if len(q.JobIDs) == 0 {
			return page, nil
		}
		where = append(where, "job_id IN ("+strings.TrimSuffix(strings.Repeat("?,", len(q.JobIDs)), ",")+")")
		for _, id := range q.JobIDs {
			args = append(args, id)
		}
	}
	if q.Scope != "" {
		switch q.Scope {
		case corpus.ProjectScope:
			where = append(where, "scope='project'")
		case corpus.ElementScope, corpus.RunScope, corpus.WorkflowScope:
			where = append(where, "scope GLOB ?")
			args = append(args, string(q.Scope)+"/*")
		default:
			return page, corpus.ErrInvalid
		}
	}
	if q.Key != "" {
		where = append(where, "key=?")
		args = append(args, q.Key)
	}
	if q.EntryID != "" {
		where = append(where, "entry=?")
		args = append(args, q.EntryID)
	}
	if q.Text != "" {
		where = append(where, "instr(lower(key),lower(?))>0")
		args = append(args, q.Text)
	}
	switch q.Direction {
	case "read":
		where = append(where, "operation IN ('read','search','list','metadata')")
	case "write":
		where = append(where, "operation NOT IN ('read','search','list','metadata')")
	case "":
	default:
		return page, corpus.ErrInvalid
	}
	args = append(args, q.Limit+1)
	err = s.db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT seq,job_id,entry,revision,before_revision,scope,key,operation,at FROM "+s.activity+" WHERE "+strings.Join(where, " AND ")+" ORDER BY seq DESC LIMIT ?", args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		var last int64
		for rows.Next() {
			if len(page.Items) == q.Limit {
				page.Next = strconv.FormatInt(last, 10)
				break
			}
			var item knowledge.Activity
			var scope, at string
			if err = rows.Scan(&item.ID, &item.JobID, &item.Entry, &item.Revision, &item.BeforeRevision, &scope, &item.Key, &item.Operation, &at); err != nil {
				return err
			}
			if item.Scope, err = corpus.ParseScope(scope); err != nil {
				return err
			}
			if item.At, err = time.Parse(time.RFC3339Nano, at); err != nil {
				return err
			}
			page.Items = append(page.Items, item)
			last = item.ID
		}
		return rows.Err()
	})
	return page, err
}

// Repeated access to the same revision is coalesced within a job and operation.
func (s *Store) RecordAccess(ctx context.Context, runID, jobID, operation string, items []knowledge.Entry) error {
	if len(items) == 0 {
		return nil
	}
	// Check recorded revisions on the reader pool before taking the writer.
	pending := make([]knowledge.Entry, 0, len(items))
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+s.activity+" WHERE job_id=? AND entry=? AND revision=? AND operation=?)")
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, d := range items {
			var exists bool
			if err := stmt.QueryRowContext(ctx, jobID, d.ID, d.Revision, operation).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				pending = append(pending, d)
			}
		}
		return nil
	})
	if err != nil || len(pending) == 0 {
		return err
	}
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		for _, d := range pending {
			if err := s.recordActivity(ctx, tx, runID, jobID, d, operation, 0); err != nil {
				return err
			}
		}
		return nil
	})
}

// ForgetActivity removes a run’s knowledge entry activity without deleting knowledge entries.
func (s *Store) ForgetActivity(ctx context.Context, runID string) error {
	if runID == "" {
		return fmt.Errorf("run ID is required: %w", corpus.ErrInvalid)
	}
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM "+s.activity+" WHERE run_id=?", runID)
		return err
	})
}
