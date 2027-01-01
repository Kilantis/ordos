package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/corpus/index"
)

// spot is what a key holds in one layer and in the global entries. Either is
// nil when it never existed.
type spot struct{ own, global *corpus.Entry }

func (s *Store) spot(ctx context.Context, tx *sql.Tx, view View, key string) (spot, error) {
	var found spot
	read := func(element string) (*corpus.Entry, error) {
		entry, err := scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM "+table+" d WHERE d.collection=? AND d.element=? AND d.key=?", string(view.Collection), element, key))
		if errors.Is(err, corpus.ErrNotFound) {
			return nil, nil
		}
		return &entry, err
	}
	var err error
	if found.own, err = read(view.Element); err != nil || view.Element == "" {
		return found, err
	}
	found.global, err = read("")
	return found, err
}

// visible is the entry a view shows, or nil. A job's view shows active
// entries, the element's own before the global one; any other view shows what
// its layer holds.
func (f spot) visible(view View) *corpus.Entry {
	own, global := f.own, f.global
	if own != nil && own.State == corpus.Deleted {
		own = nil
	}
	if !view.Overlay {
		return own
	}
	if own == nil {
		own = global
	}
	if own == nil || own.State != corpus.Active {
		return nil
	}
	return own
}

func checkTarget(view View, key string) error {
	if err := corpus.CheckKey(key); err != nil {
		return err
	}
	if view.Layers {
		return errors.New("an entry belongs to one layer")
	}
	return corpus.CheckElement(view.Element)
}

// CheckShown returns ErrNotFound unless the view shows an entry at the key, for
// a transaction that depends on it.
func (s *Store) CheckShown(ctx context.Context, tx *sql.Tx, view View, key string) error {
	if err := checkTarget(view, key); err != nil {
		return err
	}
	found, err := s.spot(ctx, tx, view, key)
	if err == nil && found.visible(view) == nil {
		return corpus.ErrNotFound
	}
	return err
}

// Detail pairs the current text and index state from one snapshot.
type Detail struct {
	corpus.Content
	Index corpus.IndexStatus `json:"index"`
}

// Read returns the entry a view shows at a key.
func (s *Store) Read(ctx context.Context, view View, key string) (Detail, error) {
	var content Detail
	if err := checkTarget(view, key); err != nil {
		return content, err
	}
	err := s.observe(ctx, func(tx *sql.Tx) error {
		found, err := s.spot(ctx, tx, view, key)
		if err != nil {
			return err
		}
		entry := found.visible(view)
		if entry == nil {
			return corpus.ErrNotFound
		}
		content.Entry = *entry
		var status index.StatusRow
		if err := tx.QueryRowContext(ctx, "SELECT d.text,"+index.StatusColumns+" FROM "+table+" d"+index.Join+" WHERE d.id=?", entry.ID).Scan(append([]any{&content.Text}, status.Fields()...)...); err != nil {
			return err
		}
		content.Index = status.Status()
		call := s.call(activity.Read, view.Collection)
		call.Element, call.Key, call.Version = entry.Element, key, version(*entry)
		return s.activity.Record(ctx, tx, s.caller, call)
	})
	if err != nil {
		return Detail{}, err
	}
	return content, nil
}

// Order sorts a list. The default is by key.
type Order string

const (
	ByKey Order = "key"
	// ByUpdated lists the latest change first.
	ByUpdated Order = "updated"
)

type ListQuery struct {
	View   View
	Filter Filter
	Order  Order
	Limit  int
	// Cursor is the Next of the previous page of the same query.
	Cursor string
}

// Item is one listed entry with its place in the search index.
type Item struct {
	corpus.Entry
	Index corpus.IndexStatus `json:"index"`
}

type position struct{ Value, ID string }

func (s *Store) List(ctx context.Context, query ListQuery) (corpus.Page[Item], error) {
	page := corpus.Page[Item]{Items: []Item{}}
	if query.Limit < 1 {
		return page, &corpus.ValidationError{Field: "pageSize", Problem: "must be positive"}
	}
	where, err := s.filtered(query.View, query.Filter)
	if err != nil {
		return page, err
	}
	column, direction, beyond := "d.key", "ASC", ">"
	if query.Order == ByUpdated {
		column, direction, beyond = "d.updated_at", "DESC", "<"
	}
	if query.Cursor != "" {
		var after position
		if err := json.Unmarshal([]byte(query.Cursor), &after); err != nil {
			return page, &corpus.ValidationError{Field: "pageToken", Problem: "is not a page of this list"}
		}
		where.add("("+column+",d.id)"+beyond+"(?,?)", after.Value, after.ID)
	}
	args := append(where.args, query.Limit+1)
	err = s.observe(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT "+columns+","+index.StatusColumns+" FROM "+table+" d"+index.Join+
			" WHERE "+where.sql()+" ORDER BY "+column+" "+direction+",d.id "+direction+" LIMIT ?", args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if len(page.Items) == query.Limit {
				last := page.Items[query.Limit-1]
				after := position{Value: last.Key, ID: last.ID}
				if query.Order == ByUpdated {
					after.Value = timestamp(last.UpdatedAt)
				}
				encoded, err := json.Marshal(after)
				if err != nil {
					return err
				}
				page.Next = string(encoded)
				break
			}
			var status index.StatusRow
			entry, err := scan(rows, status.Fields()...)
			if err != nil {
				return err
			}
			page.Items = append(page.Items, Item{Entry: entry, Index: status.Status()})
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		call := s.call(activity.List, query.View.Collection)
		call.Element, call.Key = query.View.Element, query.Filter.Prefix
		return s.activity.Record(ctx, tx, s.caller, call)
	})
	if err != nil {
		return corpus.Page[Item]{}, err
	}
	return page, nil
}

// Revisions lists an entry's changes, latest first.
func (s *Store) Revisions(ctx context.Context, view View, key string, before int64, limit int) (corpus.Page[corpus.Revision], error) {
	page := corpus.Page[corpus.Revision]{Items: []corpus.Revision{}}
	if limit < 1 {
		return page, &corpus.ValidationError{Field: "pageSize", Problem: "must be positive"}
	}
	if err := checkTarget(view, key); err != nil {
		return page, err
	}
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		found, err := s.spot(ctx, tx, view, key)
		if err != nil {
			return err
		}
		if found.own == nil {
			return corpus.ErrNotFound
		}
		rows, err := tx.QueryContext(ctx, "SELECT revision,action,actor,at,text IS NOT NULL OR revision=? FROM ordos_corpus_revisions"+
			" WHERE entry=? AND (?=0 OR revision<?) ORDER BY revision DESC LIMIT ?", found.own.Revision, found.own.ID, before, before, limit+1)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if len(page.Items) == limit {
				page.Next = fmt.Sprint(page.Items[limit-1].Revision)
				break
			}
			var revision corpus.Revision
			var at string
			if err := rows.Scan(&revision.Revision, &revision.Action, &revision.Actor, &at, &revision.Available); err != nil {
				return err
			}
			if revision.At, err = parseTime(at); err != nil {
				return err
			}
			page.Items = append(page.Items, revision)
		}
		return rows.Err()
	})
	return page, err
}

// Revision reads an entry as one of its changes left it.
func (s *Store) Revision(ctx context.Context, view View, key string, revision int64) (corpus.Content, error) {
	var content corpus.Content
	if err := checkTarget(view, key); err != nil {
		return content, err
	}
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		found, err := s.spot(ctx, tx, view, key)
		if err != nil {
			return err
		}
		if found.own == nil {
			return corpus.ErrNotFound
		}
		content, err = s.version(ctx, tx, activity.Version{Item: found.own.ID, Revision: revision})
		return err
	})
	return content, err
}

// Recorded reads a revision one of the run's calls cites, including a write
// that was not retained.
func (s *Store) Recorded(ctx context.Context, runID string, cited activity.Version) (corpus.Content, error) {
	var content corpus.Content
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		cites, err := s.activity.Cites(ctx, tx, runID, cited)
		if err != nil {
			return err
		}
		if !cites {
			return corpus.ErrNotFound
		}
		content, err = s.version(ctx, tx, cited)
		return err
	})
	return content, err
}

func (s *Store) version(ctx context.Context, tx *sql.Tx, version activity.Version) (corpus.Content, error) {
	var content corpus.Content
	var state string
	var text sql.NullString
	err := tx.QueryRowContext(ctx, "SELECT r.entry_state,coalesce(r.text,(SELECT d.text FROM "+table+" d WHERE d.id=r.entry AND d.revision=r.revision))"+
		" FROM ordos_corpus_revisions r WHERE r.entry=? AND r.revision=?", version.Item, version.Revision).Scan(&state, &text)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !text.Valid {
		return content, corpus.ErrNotFound
	}
	if err != nil {
		return content, err
	}
	content.Text = text.String
	err = json.Unmarshal([]byte(state), &content.Entry)
	return content, err
}
