package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/knowledge"
)

// captureRevision saves the current body before a mutation changes its revision.
func (s *Store) captureRevision(ctx context.Context, tx *sql.Tx, id string) error {
	value, err := s.get(ctx, tx, id)
	if err != nil {
		return err
	}
	metadata, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO "+s.revisions+" (entry,revision,title,text,metadata) SELECT id,revision,title,text,? FROM "+s.table+" WHERE id=?", string(metadata), id)
	return err
}

// Revision reads a knowledge entry's retained title and text.
func (s *Store) Revision(ctx context.Context, id string, revision int64) (knowledge.Revision, error) {
	if err := checkID(id); err != nil {
		return knowledge.Revision{}, err
	}
	if revision < 1 {
		return knowledge.Revision{}, &corpus.ValidationError{Field: "revision", Problem: "must be positive"}
	}
	r := knowledge.Revision{Entry: id, Revision: revision}
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT title,text FROM "+s.revisions+" WHERE entry=? AND revision=? UNION ALL SELECT title,text FROM "+s.table+" WHERE id=? AND revision=? LIMIT 1", id, revision, id, revision).Scan(&r.Title, &r.Text)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return knowledge.Revision{}, corpus.ErrNotFound
	}
	return r, err
}

// CollectUnusedRevisions deletes up to limit old bodies with no recorded reads
// or run activity. The current body remains in the entries table.
func (s *Store) CollectUnusedRevisions(ctx context.Context, limit int) (int, error) {
	if limit < 1 || limit > 1000 {
		return 0, fmt.Errorf("cleanup limit must be 1–1000: %w", corpus.ErrInvalid)
	}
	var removed int64
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, "DELETE FROM "+s.revisions+" WHERE (entry,revision) IN ("+
			"SELECT r.entry,r.revision FROM "+s.revisions+" r JOIN "+s.table+" d ON d.id=r.entry "+
			"WHERE r.revision<>d.revision "+
			"AND NOT EXISTS(SELECT 1 FROM "+s.reads+" x WHERE x.entry=r.entry AND x.revision=r.revision) "+
			"AND NOT EXISTS(SELECT 1 FROM "+s.activity+" a WHERE a.entry=r.entry AND a.revision=r.revision) "+
			"AND NOT EXISTS(SELECT 1 FROM "+s.activity+" a WHERE a.entry=r.entry AND a.before_revision=r.revision) "+
			"ORDER BY r.entry,r.revision LIMIT ?)", limit)
		if err != nil {
			return err
		}
		removed, err = result.RowsAffected()
		return err
	})
	return int(removed), err
}

// ActivityVersion reads a revision only when this run observed it.
func (s *Store) ActivityVersion(ctx context.Context, runID, id string, revision int64) (knowledge.Content, error) {
	var result knowledge.Content
	if runID == "" || revision < 1 {
		return result, corpus.ErrInvalid
	}
	if err := checkID(id); err != nil {
		return result, err
	}
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var found int
		err := tx.QueryRowContext(ctx, "SELECT 1 FROM "+s.activity+" WHERE run_id=? AND entry=? AND (revision=? OR before_revision=?) LIMIT 1", runID, id, revision, revision).Scan(&found)
		if err != nil {
			return err
		}
		return s.readVersion(ctx, tx, id, revision, &result)
	})
	if errors.Is(err, sql.ErrNoRows) {
		err = corpus.ErrNotFound
	}
	return result, err
}

func (s *Store) readVersion(ctx context.Context, tx *sql.Tx, id string, revision int64, result *knowledge.Content) error {
	var err error
	result.Entry, err = scan(tx.QueryRowContext(ctx, "SELECT "+columns+",text FROM "+s.table+" WHERE id=? AND revision=?", id, revision), &result.Text)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) && !errors.Is(err, corpus.ErrNotFound) {
		return err
	}
	var metadata, title string
	if err = tx.QueryRowContext(ctx, "SELECT title,text,metadata FROM "+s.revisions+" WHERE entry=? AND revision=?", id, revision).Scan(&title, &result.Text, &metadata); err != nil {
		return err
	}
	if metadata != "" {
		return json.Unmarshal([]byte(metadata), &result.Entry)
	}
	// Older revisions retained only their title and text.
	current, err := s.get(ctx, tx, id)
	if err != nil {
		return err
	}
	result.Entry = knowledge.Entry{ID: id, Revision: revision, Identity: current.Identity}
	result.Title = title
	return nil
}

func (s *Store) Version(ctx context.Context, id string, revision int64) (knowledge.Content, error) {
	var result knowledge.Content
	if err := checkID(id); err != nil {
		return result, err
	}
	if revision < 1 {
		return result, &corpus.ValidationError{Field: "revision", Problem: "must be positive"}
	}
	err := s.db.Read(ctx, func(tx *sql.Tx) error { return s.readVersion(ctx, tx, id, revision, &result) })
	if errors.Is(err, sql.ErrNoRows) {
		err = corpus.ErrNotFound
	}
	return result, err
}
