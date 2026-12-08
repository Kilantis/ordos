package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/corpus"
	"github.com/google/uuid"
)

func (s *Store) indexSnapshot(ctx context.Context, tx *sql.Tx) (corpus.IndexSnapshot, error) {
	var state corpus.IndexSnapshot
	err := tx.QueryRowContext(ctx, "SELECT epoch,fingerprint,checkpoint,last_batch,pending_batch,rebuilding,reset_requested,request FROM "+s.indexState+" WHERE id=1").
		Scan(&state.Epoch, &state.Fingerprint, &state.Checkpoint, &state.LastBatch, &state.PendingBatch, &state.Rebuilding, &state.ResetRequested, &state.Request)
	return state, err
}

func (s *Store) IndexSnapshot(ctx context.Context) (corpus.IndexSnapshot, error) {
	var state corpus.IndexSnapshot
	err := s.db.Read(ctx, func(tx *sql.Tx) (err error) {
		state, err = s.indexSnapshot(ctx, tx)
		return err
	})
	return state, err
}

// ResetIndex runs only after the previous native index has been removed.
func (s *Store) ResetIndex(ctx context.Context, epoch, fingerprint string) (corpus.IndexSnapshot, error) {
	var state corpus.IndexSnapshot
	if epoch == "" || fingerprint == "" {
		return state, corpus.ErrInvalid
	}
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+s.points); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE "+s.targets+" SET state='pending',indexed_revision=0,indexed_hash='',attempts=0,next_attempt=0,error=''"); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE "+s.indexState+" SET epoch=?,fingerprint=?,checkpoint=0,last_batch='',pending_batch='',rebuilding=1,reset_requested=0 WHERE id=1", epoch, fingerprint); err != nil {
			return err
		}
		var err error
		state, err = s.indexSnapshot(ctx, tx)
		return err
	})
	return state, err
}

func (s *Store) IndexWork(ctx context.Context, limit int) ([]corpus.IndexWork, error) {
	if limit < 1 || limit > 256 {
		return nil, corpus.ErrInvalid
	}
	var work []corpus.IndexWork
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		query := "SELECT d.id,d.scope,d.key,d.revision,d.state,d.title,d.media_type,d.language,d.source_name," +
			"CASE WHEN d.state='active' THEN d.text ELSE '' END," +
			"t.input_hash,t.indexed_hash,t.indexed_revision,t.force,t.request FROM " + s.table + " d JOIN " + s.targets + " t ON t.entry=d.id" +
			" WHERE t.state='pending' AND t.next_attempt<=? ORDER BY t.next_attempt,t.entry LIMIT ?"
		rows, err := tx.QueryContext(ctx, query, time.Now().UnixMilli(), limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item corpus.IndexWork
			var scope string
			if err := rows.Scan(&item.ID, &scope, &item.Key, &item.Revision, &item.State, &item.Title, &item.MediaType,
				&item.Language, &item.SourceName, &item.Text, &item.Hash, &item.IndexedHash, &item.IndexedRevision,
				&item.Force, &item.Request); err != nil {
				return err
			}
			if item.Scope, err = corpus.ParseScope(scope); err != nil {
				return fmt.Errorf("decode stored knowledge entry scope: %v", err)
			}
			work = append(work, item)
		}
		return rows.Err()
	})
	return work, err
}

func (s *Store) PrepareIndex(ctx context.Context, plans []corpus.IndexPlan) (corpus.IndexBatch, error) {
	var batch corpus.IndexBatch
	if len(plans) < 1 || len(plans) > 256 {
		return batch, corpus.ErrInvalid
	}
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		var err error
		batch.Snapshot, err = s.indexSnapshot(ctx, tx)
		if err != nil {
			return err
		}
		if batch.Snapshot.Epoch == "" || batch.Snapshot.PendingBatch != "" {
			return corpus.ErrConflict
		}
		insert, err := tx.PrepareContext(ctx, "INSERT INTO "+s.points+" (entry,input_hash,ordinal,start,end,section,generation,pending_batch) VALUES(?,?,?,?,?,?,?,?)")
		if err != nil {
			return err
		}
		defer insert.Close()
		batch.ID = uuid.NewString()
		seen := map[string]bool{}
		for _, plan := range plans {
			work := plan.Work
			if seen[work.ID] {
				return corpus.ErrInvalid
			}
			seen[work.ID] = true
			var current bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+s.targets+" WHERE entry=? AND revision=? AND input_hash=? AND request=? AND state='pending')", work.ID, work.Revision, work.Hash, work.Request).Scan(&current); err != nil {
				return err
			}
			if !current {
				continue
			}
			item := corpus.IndexEntry{IndexPlan: plan}
			rows, err := tx.QueryContext(ctx, "SELECT id,start,end,section FROM "+s.points+" WHERE entry=? ORDER BY ordinal,id", work.ID)
			if err != nil {
				return err
			}
			for rows.Next() {
				var point corpus.StoredPoint
				if err := rows.Scan(&point.ID, &point.Start, &point.End, &point.Section); err != nil {
					rows.Close()
					return err
				}
				item.OldIDs = append(item.OldIDs, point.ID)
				if plan.Reuse {
					item.Points = append(item.Points, point)
				}
			}
			err = errors.Join(rows.Err(), rows.Close())
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE "+s.points+" SET pending_batch=? WHERE entry=?", batch.ID, work.ID); err != nil {
				return err
			}
			if !plan.Reuse {
				for ordinal, chunk := range plan.Chunks {
					if chunk.Start < 0 || chunk.End < chunk.Start || chunk.End > int64(len(work.Text)) || !utf8.ValidString(work.Text[chunk.Start:chunk.End]) {
						return corpus.ErrInvalid
					}
					result, err := insert.ExecContext(ctx,
						work.ID, work.Hash, ordinal, chunk.Start, chunk.End, chunk.Section, batch.ID, batch.ID)
					if err != nil {
						return err
					}
					id, err := result.LastInsertId()
					if err != nil {
						return err
					}
					item.Points = append(item.Points, corpus.StoredPoint{ID: uint64(id), Chunk: chunk})
				}
			}
			batch.Entries = append(batch.Entries, item)
		}
		if len(batch.Entries) == 0 {
			batch.ID = ""
			return nil
		}
		_, err = tx.ExecContext(ctx, "UPDATE "+s.indexState+" SET pending_batch=? WHERE id=1", batch.ID)
		return err
	})
	return batch, err
}

// CompleteIndex follows native cleanup and flush. A newer publication remains
// pending, but the recorded hash describes the points that were actually written.
func (s *Store) CompleteIndex(ctx context.Context, batch corpus.IndexBatch, failures []corpus.IndexFailure) error {
	failed := map[string]corpus.IndexFailure{}
	for _, failure := range failures {
		failed[failure.Entry] = failure
	}
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		for _, item := range batch.Entries {
			work := item.Work
			failure, bad := failed[work.ID]
			if bad || work.State != corpus.Active {
				if _, err := tx.ExecContext(ctx, "DELETE FROM "+s.points+" WHERE entry=? AND pending_batch=?", work.ID, batch.ID); err != nil {
					return err
				}
			} else if !item.Reuse {
				if _, err := tx.ExecContext(ctx, "DELETE FROM "+s.points+" WHERE entry=? AND pending_batch=? AND generation<>?", work.ID, batch.ID, batch.ID); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, "UPDATE "+s.points+" SET pending_batch='' WHERE entry=? AND pending_batch=?", work.ID, batch.ID); err != nil {
				return err
			}
			indexedRevision, indexedHash := work.Revision, work.Hash
			if bad || work.State != corpus.Active {
				indexedRevision, indexedHash = 0, ""
			}
			if _, err := tx.ExecContext(ctx, "UPDATE "+s.targets+" SET indexed_revision=?,indexed_hash=? WHERE entry=?", indexedRevision, indexedHash, work.ID); err != nil {
				return err
			}
			if !bad {
				if _, err := tx.ExecContext(ctx, "UPDATE "+s.targets+" SET state='ready',force=0,attempts=0,next_attempt=0,error='' WHERE entry=? AND revision=? AND request=?", work.ID, work.Revision, work.Request); err != nil {
					return err
				}
				continue
			}
			var attempts int
			if err := tx.QueryRowContext(ctx, "SELECT attempts FROM "+s.targets+" WHERE entry=?", work.ID).Scan(&attempts); err != nil {
				return err
			}
			attempts++
			state := "pending"
			next := time.Now().Add(time.Second * time.Duration(1<<min(attempts, 8))).UnixMilli()
			if failure.Permanent || attempts >= 5 {
				state, next = "failed", 0
			}
			if len(failure.Reason) > 1024 {
				return fmt.Errorf("index error message exceeds limit")
			}
			if _, err := tx.ExecContext(ctx, "UPDATE "+s.targets+" SET state=?,attempts=?,next_attempt=?,error=? WHERE entry=? AND revision=? AND request=?", state, attempts, next, failure.Reason, work.ID, work.Revision, work.Request); err != nil {
				return err
			}
		}
		return s.finishIndex(ctx, tx, batch.Snapshot, batch.ID)
	})
}

func (s *Store) finishIndex(ctx context.Context, tx *sql.Tx, snapshot corpus.IndexSnapshot, batch string) error {
	result, err := tx.ExecContext(ctx, "UPDATE "+s.indexState+" SET checkpoint=checkpoint+1,last_batch=?,pending_batch='' WHERE id=1 AND epoch=? AND checkpoint=? AND pending_batch=?", batch, snapshot.Epoch, snapshot.Checkpoint, batch)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return corpus.ErrConflict
	}
	return nil
}

func (s *Store) PendingPoints(ctx context.Context, batch string) ([]uint64, error) {
	if batch == "" {
		return nil, corpus.ErrInvalid
	}
	var ids []uint64
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		state, err := s.indexSnapshot(ctx, tx)
		if err != nil {
			return err
		}
		if state.PendingBatch != batch {
			return corpus.ErrConflict
		}
		rows, err := tx.QueryContext(ctx, "SELECT id FROM "+s.points+" WHERE pending_batch=? ORDER BY id", batch)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id uint64
			if err := rows.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return rows.Err()
	})
	return ids, err
}

// RecoverIndex follows idempotent deletion and flush of every registered ID.
func (s *Store) RecoverIndex(ctx context.Context, batch string) error {
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		state, err := s.indexSnapshot(ctx, tx)
		if err != nil {
			return err
		}
		if batch == "" || state.PendingBatch != batch {
			return corpus.ErrConflict
		}
		if _, err := tx.ExecContext(ctx, "UPDATE "+s.targets+" SET state='pending',indexed_revision=0,indexed_hash='',attempts=0,next_attempt=0,error='' WHERE entry IN (SELECT entry FROM "+s.points+" WHERE pending_batch=?)", batch); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+s.points+" WHERE pending_batch=?", batch); err != nil {
			return err
		}
		return s.finishIndex(ctx, tx, state, batch)
	})
}

var _ corpus.IndexStore = (*Store)(nil)
