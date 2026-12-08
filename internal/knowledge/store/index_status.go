package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/knowledge"
	"github.com/google/uuid"
)

func (s *Store) IndexStatus(ctx context.Context, id string) (corpus.IndexStatus, error) {
	var status corpus.IndexStatus
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var next int64
		err := tx.QueryRowContext(ctx, "SELECT CASE WHEN d.state<>'active' THEN d.state ELSE t.state END,t.indexed_revision,t.error,t.attempts,t.next_attempt FROM "+s.table+" d JOIN "+s.targets+" t ON t.entry=d.id WHERE d.id=?", id).
			Scan(&status.State, &status.IndexedRevision, &status.Error, &status.Attempts, &next)
		if errors.Is(err, sql.ErrNoRows) {
			return corpus.ErrNotFound
		}
		if next != 0 {
			at := time.UnixMilli(next).UTC()
			status.NextAttempt = &at
		}
		return err
	})
	return status, err
}

func (s *Store) IndexPending(ctx context.Context, q knowledge.SearchQuery) (int64, error) {
	where, args, err := selected(q.Filter)
	if err != nil {
		return 0, err
	}
	where, args, err = narrow(where, args, q.Sources, q.Languages, *s.limits.Load())
	if err != nil {
		return 0, err
	}
	var count int64
	err = s.db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT count(*) FROM "+s.targets+" t JOIN "+s.table+" d ON d.id=t.entry WHERE t.state='pending' AND d.state='active' AND "+where, args...).Scan(&count)
	})
	return count, err
}

func (s *Store) FinishRebuild(ctx context.Context) (bool, error) {
	var ready bool
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE "+s.indexState+" SET rebuilding=0 WHERE pending_batch='' AND reset_requested=0 AND NOT EXISTS(SELECT 1 FROM "+s.targets+" WHERE state='pending')"); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, "SELECT rebuilding=0 AND reset_requested=0 FROM "+s.indexState+" WHERE id=1").Scan(&ready)
	})
	return ready, err
}

func (s *Store) Reindex(ctx context.Context, id string, revision int64) (string, error) {
	var request string
	err := s.write(ctx, func(tx *sql.Tx) error {
		if id == "" {
			var pending bool
			if err := tx.QueryRowContext(ctx, "SELECT request,reset_requested OR rebuilding FROM "+s.indexState+" WHERE id=1").Scan(&request, &pending); err != nil {
				return err
			}
			if pending && request != "" {
				return nil
			}
			request = uuid.NewString()
			_, err := tx.ExecContext(ctx, "UPDATE "+s.indexState+" SET request=?,reset_requested=1 WHERE id=1", request)
			return err
		}
		d, err := s.get(ctx, tx, id)
		if err != nil {
			return err
		}
		if d.Revision != revision {
			return corpus.ErrConflict
		}
		if d.State != corpus.Active {
			return corpus.ErrInvalid
		}
		var pending bool
		if err := tx.QueryRowContext(ctx, "SELECT request,state='pending' AND force=1 FROM "+s.targets+" WHERE entry=?", id).Scan(&request, &pending); err != nil {
			return err
		}
		if pending && request != "" {
			return nil
		}
		request = uuid.NewString()
		_, err = tx.ExecContext(ctx, "UPDATE "+s.targets+" SET request=?,state='pending',force=1,attempts=0,next_attempt=0,error='' WHERE entry=?", request, id)
		return err
	})
	return request, err
}

func (s *Store) StorageLimits() corpus.Limits { return *s.limits.Load() }

func (s *Store) IndexOverview(ctx context.Context, request string) (corpus.IndexOverview, error) {
	overview := corpus.IndexOverview{Counts: []corpus.IndexCount{}}
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		state, err := s.indexSnapshot(ctx, tx)
		if err != nil {
			return err
		}
		overview.Rebuilding = state.Rebuilding || state.ResetRequested
		rows, err := tx.QueryContext(ctx, "SELECT CASE WHEN d.state<>'active' THEN d.state ELSE t.state END,count(*),sum((SELECT count(*) FROM "+s.points+" p WHERE p.entry=d.id AND p.input_hash=d.input_hash)) FROM "+s.table+" d JOIN "+s.targets+" t ON t.entry=d.id GROUP BY 1 ORDER BY 1")
		if err != nil {
			return err
		}
		for rows.Next() {
			var count corpus.IndexCount
			if err := rows.Scan(&count.State, &count.Entries, &count.Passages); err != nil {
				rows.Close()
				return err
			}
			overview.Counts = append(overview.Counts, count)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		if request == "" {
			request = state.Request
		}
		if request == "" {
			return nil
		}
		status := corpus.IndexRequest{ID: request, State: "ready"}
		if request == state.Request {
			if overview.Rebuilding {
				status.State = "pending"
			}
		} else {
			err := tx.QueryRowContext(ctx, "SELECT d.id,CASE WHEN d.state<>'active' THEN d.state ELSE t.state END FROM "+s.targets+" t JOIN "+s.table+" d ON d.id=t.entry WHERE t.request=?", request).Scan(&status.Entry, &status.State)
			if errors.Is(err, sql.ErrNoRows) {
				return corpus.ErrNotFound
			}
			if err != nil {
				return err
			}
		}
		overview.Request = &status
		return nil
	})
	return overview, err
}
