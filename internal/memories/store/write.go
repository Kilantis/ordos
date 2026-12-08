package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/memories"
	"github.com/google/uuid"
)

func (s *Store) Create(ctx context.Context, id memories.Identity, p memories.Publication, actor string) (memories.Memory, error) {
	if err := id.Validate(); err != nil {
		return memories.Memory{}, err
	}
	if err := corpus.ValidateActor(actor); err != nil {
		return memories.Memory{}, err
	}
	p, err := memories.ValidatePublication(p, *s.limits.Load())
	if err != nil {
		return memories.Memory{}, err
	}
	var result memories.Memory
	err = s.write(ctx, func(tx *sql.Tx) error {
		_, err := scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM "+s.table+" WHERE scope=? AND key=?", id.Scope.String(), id.Key))
		if err == nil {
			return corpus.ErrExists
		}
		if !errors.Is(err, corpus.ErrNotFound) {
			return err
		}
		now := time.Now().UTC()
		d := memories.Memory{ID: uuid.NewString(), Identity: id, Revision: 1, State: corpus.Active,
			Metadata: p.Metadata, CreatedAt: now, UpdatedAt: now, UpdatedBy: actor}
		d.Refs = slices.Clone(d.Refs)
		if err := s.persist(ctx, tx, d, p.Text); err != nil {
			return err
		}
		if err := s.record(ctx, tx, d, memories.Create); err != nil {
			return err
		}
		result = d
		return nil
	})
	if err != nil {
		return memories.Memory{}, fmt.Errorf("create memory: %w", err)
	}
	return result, nil
}

// Replace requires the current revision. Rewriting an excluded memory never
// includes it again; an identical publication is a no-op.
func (s *Store) Replace(ctx context.Context, id string, revision int64, p memories.Publication, actor string) (memories.Result, error) {
	if err := checkID(id); err != nil {
		return memories.Result{}, err
	}
	if err := corpus.ValidateActor(actor); err != nil {
		return memories.Result{}, err
	}
	// The expensive text validation does not hold the database writer.
	p, err := memories.ValidatePublication(p, *s.limits.Load())
	if err != nil {
		return memories.Result{}, err
	}
	var result memories.Result
	err = s.write(ctx, func(tx *sql.Tx) error {
		d, err := s.get(ctx, tx, id)
		if err != nil {
			return err
		}
		if d.Revision != revision {
			return corpus.ErrConflict
		}
		if d.State != corpus.Deleted && d.Title == p.Title && d.MediaType == p.MediaType &&
			d.Language == p.Language && slices.Equal(d.Refs, p.Refs) {
			var same bool
			if err := tx.QueryRowContext(ctx, "SELECT text=? FROM "+s.table+" WHERE id=?", p.Text, id).Scan(&same); err != nil {
				return err
			}
			if same {
				result.Memory = d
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
		if err := s.record(ctx, tx, d, memories.Replace); err != nil {
			return err
		}
		result = memories.Result{Memory: d, Changed: true}
		return nil
	})
	if err != nil {
		return memories.Result{}, fmt.Errorf("replace memory %s: %w", id, err)
	}
	return result, nil
}

func (s *Store) Apply(ctx context.Context, id string, revision int64, action memories.Action, actor string) (memories.Result, error) {
	if err := checkID(id); err != nil {
		return memories.Result{}, err
	}
	if err := corpus.ValidateActor(actor); err != nil {
		return memories.Result{}, err
	}
	var result memories.Result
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
		case memories.Exclude, memories.Include:
			if state == corpus.Deleted {
				return corpus.ErrDeleted
			}
			d.State = corpus.Excluded
			if action == memories.Include {
				d.State = corpus.Active
			}
		case memories.Delete:
			d.State = corpus.Deleted
		default:
			return fmt.Errorf("state action: %w", corpus.ErrInvalid)
		}
		if state == d.State {
			result.Memory = d
			return nil
		}
		if err := s.captureRevision(ctx, tx, id); err != nil {
			return err
		}
		d.Revision++
		d.UpdatedAt, d.UpdatedBy = time.Now().UTC(), actor
		if action == memories.Delete {
			// Clear the current text; retained revisions keep their own copies.
			d.Metadata = memories.Metadata{}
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
		result = memories.Result{Memory: d, Changed: true}
		return nil
	})
	if err != nil {
		return memories.Result{}, fmt.Errorf("%s memory %s: %w", action, id, err)
	}
	return result, nil
}
