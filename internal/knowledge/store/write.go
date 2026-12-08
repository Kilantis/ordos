package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/knowledge"
	"github.com/google/uuid"
)

func (s *Store) Create(ctx context.Context, id knowledge.Identity, p knowledge.Publication, actor string) (knowledge.Entry, error) {
	if err := id.Validate(); err != nil {
		return knowledge.Entry{}, err
	}
	if err := corpus.ValidateActor(actor); err != nil {
		return knowledge.Entry{}, err
	}
	p, err := knowledge.ValidatePublication(p, *s.limits.Load())
	if err != nil {
		return knowledge.Entry{}, err
	}
	var result knowledge.Entry
	err = s.write(ctx, func(tx *sql.Tx) error {
		_, err := scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM "+s.table+" WHERE scope=? AND key=?", id.Scope.String(), id.Key))
		if err == nil {
			return corpus.ErrExists
		}
		if !errors.Is(err, corpus.ErrNotFound) {
			return err
		}
		var existing string
		err = tx.QueryRowContext(ctx, "SELECT id FROM "+s.table+" WHERE scope=? AND source_name=? AND source_id=?", id.Scope.String(), p.Source.Name, p.Source.ID).Scan(&existing)
		if err == nil {
			return fmt.Errorf("source identity is reserved: %w", corpus.ErrExists)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		now := time.Now().UTC()
		d := knowledge.Entry{ID: uuid.NewString(), Identity: id, Revision: 1, State: corpus.Active,
			Metadata: p.Metadata, CreatedAt: now, UpdatedAt: now, UpdatedBy: actor}
		d.Refs = slices.Clone(d.Refs)
		if err := s.persist(ctx, tx, d, p.Text); err != nil {
			return err
		}
		if err := s.record(ctx, tx, d, knowledge.Create); err != nil {
			return err
		}
		result = d
		return nil
	})
	if err != nil {
		return knowledge.Entry{}, fmt.Errorf("create knowledge entry: %w", err)
	}
	return result, nil
}

// Replace requires the current revision even after reopening. Refreshing an
// excluded source never includes it; an identical publication is a no-op.
func (s *Store) Replace(ctx context.Context, id string, revision int64, p knowledge.Publication, actor string) (knowledge.Result, error) {
	if err := checkID(id); err != nil {
		return knowledge.Result{}, err
	}
	if err := corpus.ValidateActor(actor); err != nil {
		return knowledge.Result{}, err
	}
	// The expensive text validation does not hold the database writer. The
	// source identity is immutable and checked against the row in the transaction.
	p, err := knowledge.ValidatePublication(p, *s.limits.Load())
	if err != nil {
		return knowledge.Result{}, err
	}
	var result knowledge.Result
	err = s.write(ctx, func(tx *sql.Tx) error {
		d, err := s.get(ctx, tx, id)
		if err != nil {
			return err
		}
		if d.Revision != revision {
			return corpus.ErrConflict
		}
		if d.Source.Name != p.Source.Name || d.Source.ID != p.Source.ID {
			return &corpus.ValidationError{Field: "source", Problem: "a knowledge entry's source identity is immutable"}
		}
		if d.State != corpus.Deleted && d.Title == p.Title && d.MediaType == p.MediaType &&
			d.Language == p.Language && d.Source == p.Source && slices.Equal(d.Refs, p.Refs) {
			var same bool
			if err := tx.QueryRowContext(ctx, "SELECT text=? FROM "+s.table+" WHERE id=?", p.Text, id).Scan(&same); err != nil {
				return err
			}
			if same {
				result.Entry = d
				return nil
			}
		}
		if err := s.captureRevision(ctx, tx, id); err != nil {
			return err
		}
		d.Metadata = p.Metadata
		d.Refs = slices.Clone(d.Refs)
		d.Revision++
		d.UpdatedAt, d.UpdatedBy = time.Now().UTC(), actor
		if d.State == corpus.Deleted {
			d.State = corpus.Active
		}
		if err := s.persist(ctx, tx, d, p.Text); err != nil {
			return err
		}
		if err := s.record(ctx, tx, d, knowledge.Replace); err != nil {
			return err
		}
		result = knowledge.Result{Entry: d, Changed: true}
		return nil
	})
	if err != nil {
		return knowledge.Result{}, fmt.Errorf("replace knowledge entry %s: %w", id, err)
	}
	return result, nil
}

func (s *Store) Apply(ctx context.Context, id string, revision int64, action knowledge.Action, actor string) (knowledge.Result, error) {
	if err := checkID(id); err != nil {
		return knowledge.Result{}, err
	}
	if err := corpus.ValidateActor(actor); err != nil {
		return knowledge.Result{}, err
	}
	var result knowledge.Result
	err := s.write(ctx, func(tx *sql.Tx) error {
		d, err := s.get(ctx, tx, id)
		if err != nil {
			return err
		}
		if d.Revision != revision {
			return corpus.ErrConflict
		}
		state := d.State
		switch action {
		case knowledge.Exclude, knowledge.Include:
			if state == corpus.Deleted {
				return corpus.ErrDeleted
			}
			d.State = corpus.Excluded
			if action == knowledge.Include {
				d.State = corpus.Active
			}
		case knowledge.Delete:
			d.State = corpus.Deleted
		case knowledge.Withdraw:
			// Source workflows cannot undo an operator's exclusion or deletion.
			if state == corpus.Excluded && d.MediaType == "" {
				result.Entry = d
				return nil
			}
			if state != corpus.Excluded {
				d.State = corpus.Deleted
			}
		default:
			return fmt.Errorf("state action: %w", corpus.ErrInvalid)
		}
		if state == d.State && !(action == knowledge.Withdraw && state == corpus.Excluded) {
			result.Entry = d
			return nil
		}
		if err := s.captureRevision(ctx, tx, id); err != nil {
			return err
		}
		d.Revision++
		d.UpdatedAt, d.UpdatedBy = time.Now().UTC(), actor
		if action == knowledge.Delete || action == knowledge.Withdraw {
			source := d.Source
			d.Metadata = knowledge.Metadata{}
			// Keep the external identity reserved, but no source URL or version.
			d.Source = knowledge.Source{Name: source.Name, ID: source.ID}
			err = s.persist(ctx, tx, d, "")
		} else {
			_, err = tx.ExecContext(ctx, "UPDATE "+s.table+" SET revision=?,state=?,updated_at=?,updated_by=? WHERE id=?",
				d.Revision, d.State, d.UpdatedAt.UTC().Format(timestampFormat), actor, id)
		}
		if err != nil {
			return err
		}
		if err := s.record(ctx, tx, d, action); err != nil {
			return err
		}
		result = knowledge.Result{Entry: d, Changed: true}
		return nil
	})
	if err != nil {
		return knowledge.Result{}, fmt.Errorf("%s knowledge entry %s: %w", action, id, err)
	}
	return result, nil
}
