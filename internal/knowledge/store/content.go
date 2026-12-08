package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/knowledge"
)

func (s *Store) ReadContent(ctx context.Context, id string, revision, offset int64, limit int, excluded bool) (knowledge.ContentPage, error) {
	var page knowledge.ContentPage
	if err := checkID(id); err != nil {
		return page, err
	}
	if offset < 0 || limit < 4 || revision < 0 || offset > 0 && revision == 0 {
		return page, &corpus.ValidationError{Field: "page", Problem: "requires a nonnegative offset, at least 4 bytes and a revision after the first page"}
	}
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var body []byte
		var size int64
		d, err := scan(tx.QueryRowContext(ctx, "SELECT "+columns+",substr(CAST(text AS BLOB),?+1,?),length(CAST(text AS BLOB)) FROM "+s.table+" WHERE id=?", offset, limit, id), &body, &size)
		if err != nil {
			return err
		}
		if d.State == corpus.Deleted || d.State == corpus.Excluded && !excluded {
			return corpus.ErrNotFound
		}
		if revision != 0 && d.Revision != revision {
			return corpus.ErrConflict
		}
		if offset > size || len(body) > 0 && !utf8.RuneStart(body[0]) {
			return &corpus.ValidationError{Field: "offset", Problem: "must be a UTF-8 boundary within the content"}
		}
		for n := 0; n < 3 && len(body) > 0 && !utf8.Valid(body); n++ {
			body = body[:len(body)-1]
		}
		if !utf8.Valid(body) {
			return fmt.Errorf("stored knowledge entry content is not UTF-8")
		}
		end := offset + int64(len(body))
		page = knowledge.ContentPage{ID: d.ID, Revision: d.Revision, Offset: offset, Content: string(body), TotalBytes: size}
		if end < size {
			page.NextOffset = &end
		}
		return nil
	})
	return page, err
}

// RecordRead retains a citation, not a copy of the content. Repeated pages do not
// contend for the writer after their first citation has been recorded. An admitted
// read may finish after its attempt ends, so this write bypasses the mutation guard.
func (s *Store) RecordRead(ctx context.Context, attempt, runID, id string, revision int64) error {
	table := s.reads
	var exists bool
	if err := s.db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+table+" WHERE attempt=? AND entry=? AND revision=?)", attempt, id, revision).Scan(&exists)
	}); err != nil {
		return err
	}
	if exists {
		return nil
	}
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "INSERT INTO "+table+" (attempt,run_id,entry,revision,at) VALUES (?,?,?,?,?) ON CONFLICT DO NOTHING", attempt, runID, id, revision, time.Now().UTC().Format(timestampFormat))
		if err != nil {
			return err
		}
		d, err := s.get(ctx, tx, id)
		if err != nil {
			return err
		}
		d.Revision = revision
		return s.recordActivity(ctx, tx, runID, attempt, d, "read", 0)
	})
}

func (s *Store) ReadReferences(ctx context.Context, runID string, limit int, after string) (corpus.Page[knowledge.ReadReference], error) {
	var page corpus.Page[knowledge.ReadReference]
	cursor, err := pageParams(limit, s.limits.Load().PageItems, after)
	if err != nil {
		return page, err
	}
	err = s.db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT r.seq,r.attempt,r.entry,r.revision,r.at,d.key FROM "+s.reads+" r JOIN "+s.table+" d ON d.id=r.entry WHERE r.run_id=? AND r.seq>? ORDER BY r.seq LIMIT ?", runID, cursor, limit+1)
		if err != nil {
			return err
		}
		defer rows.Close()
		var position int64
		for rows.Next() {
			if len(page.Items) == limit {
				page.Next = fmt.Sprint(position)
				break
			}
			var r knowledge.ReadReference
			var at string
			if err = rows.Scan(&position, &r.Attempt, &r.Entry, &r.Revision, &at, &r.Key); err != nil {
				return err
			}
			r.At, err = time.Parse(time.RFC3339Nano, at)
			if err != nil {
				return err
			}
			page.Items = append(page.Items, r)
		}
		return rows.Err()
	})
	return page, err
}

// ForgetReads removes a run’s read references without deleting knowledge entries.
func (s *Store) ForgetReads(ctx context.Context, runID string) error {
	if runID == "" {
		return fmt.Errorf("run ID is required: %w", corpus.ErrInvalid)
	}
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM "+s.reads+" WHERE run_id=?", runID)
		return err
	})
}
