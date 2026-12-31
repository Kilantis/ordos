package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/corpus"
	"github.com/google/uuid"
)

// Condition is what must hold for a change to apply. The zero Condition
// accepts any state.
type Condition struct {
	// Create requires a free key.
	Create bool
	// ETag requires the entry the view shows to still have it.
	ETag string
}

func (c Condition) check(current *corpus.Entry) error {
	switch {
	case c.Create && current != nil:
		return corpus.ErrExists
	case c.ETag != "" && (current == nil || current.ETag != c.ETag):
		return corpus.ErrConflict
	}
	return nil
}

// Result is a change's outcome. Changed is false when the entry already was
// what the caller asked for.
type Result struct {
	Entry   corpus.Entry
	Created bool
	Changed bool
}

type PutOptions struct {
	Condition Condition
	// Base records the global revision a layer's entry now accounts for. Nil
	// keeps the base of the layer's entry, or takes the current global
	// revision when the layer has none.
	Base *int64
}

// Put writes an entry in the view's layer. Rewriting an excluded entry does not
// include it.
func (s *Store) Put(ctx context.Context, view View, key string, document corpus.Document, options PutOptions) (Result, error) {
	var result Result
	document, err := s.checkWrite(view, key, document)
	if err != nil {
		return result, err
	}
	err = s.change(ctx, func(tx *sql.Tx) error {
		found, err := s.spot(ctx, tx, view, key)
		if err != nil {
			return err
		}
		current := found.visible(view)
		if err := options.Condition.check(current); err != nil {
			return err
		}
		own := found.own
		if own != nil && own.State == corpus.Excluded && options.Condition.Create {
			// A job does not see that its layer holds an excluded entry.
			return corpus.ErrExists
		}
		next := corpus.Entry{ID: uuid.NewString(), Collection: view.Collection, Element: view.Element, Key: key, State: corpus.Active}
		if own != nil {
			next = *own
			if own.State == corpus.Hidden || own.State == corpus.Deleted {
				next.State = corpus.Active
			}
		}
		if next.Base, err = found.base(view, options.Base); err != nil {
			return err
		}
		next.Metadata = document.Metadata
		if own != nil && own.State == next.State && own.Base == next.Base && reflect.DeepEqual(own.Metadata, next.Metadata) {
			text, err := s.text(ctx, tx, own.ID)
			if err != nil {
				return err
			}
			if text == document.Text {
				result.Entry = *own
				return s.recordChange(ctx, tx, activity.Write, own, own)
			}
		}
		if err := s.checkSourceFree(ctx, tx, next); err != nil {
			return err
		}
		if next, err = s.save(ctx, tx, own, next, corpus.Write, document.Text); err != nil {
			return err
		}
		next.Stale = view.Element != "" && found.globalRevision() != next.Base
		result = Result{Entry: next, Created: current == nil, Changed: true}
		return s.recordChange(ctx, tx, activity.Write, current, &next)
	})
	return result, err
}

func (s *Store) checkWrite(view View, key string, document corpus.Document) (corpus.Document, error) {
	if err := checkTarget(view, key); err != nil {
		return document, err
	}
	limits := s.limits()
	return corpus.CheckDocument(view.Collection, document, limits.EntryBytes[view.Collection], limits.Language)
}

func (f spot) globalRevision() int64 {
	if f.global == nil {
		return 0
	}
	return f.global.Revision
}

// base is the global revision the layer's entry accounts for after a write.
func (f spot) base(view View, requested *int64) (int64, error) {
	switch {
	case view.Element == "" && requested != nil:
		return 0, &corpus.ValidationError{Field: "base", Problem: "belongs to an element's entry"}
	case view.Element == "":
		return 0, nil
	case requested != nil && (*requested < 0 || *requested > f.globalRevision()):
		return 0, &corpus.ValidationError{Field: "base", Problem: "must be a revision of the global entry, or zero"}
	case requested != nil:
		return *requested, nil
	case f.own != nil && f.own.State != corpus.Deleted:
		return f.own.Base, nil
	}
	return f.globalRevision(), nil
}

// Delete removes an entry from the view. An element's job hides the global
// entry from its element; any other caller drops the layer's own entry, so the
// element sees the global one again.
func (s *Store) Delete(ctx context.Context, view View, key string, condition Condition) (corpus.Entry, error) {
	var deleted corpus.Entry
	if err := checkTarget(view, key); err != nil {
		return deleted, err
	}
	err := s.change(ctx, func(tx *sql.Tx) error {
		found, err := s.spot(ctx, tx, view, key)
		if err != nil {
			return err
		}
		current := found.visible(view)
		if current == nil {
			return corpus.ErrNotFound
		}
		if err := condition.check(current); err != nil {
			return err
		}
		next := corpus.Entry{ID: uuid.NewString(), Collection: view.Collection, Element: view.Element, Key: key, Base: found.globalRevision(), Metadata: current.Metadata}
		if found.own != nil {
			next = *found.own
			if next.State == corpus.Deleted {
				next.Base, next.Metadata = found.globalRevision(), current.Metadata
			}
		}
		action := corpus.Delete
		next.State = corpus.Deleted
		if view.Overlay && view.Element != "" && found.global != nil && found.global.State != corpus.Deleted {
			action, next.State = corpus.Hide, corpus.Hidden
		}
		if deleted, err = s.save(ctx, tx, found.own, next, action, ""); err != nil {
			return err
		}
		if view.Collection == corpus.Knowledge && s.removeFiles != nil {
			if err := s.removeFiles(ctx, tx, key); err != nil {
				return err
			}
		}
		return s.recordChange(ctx, tx, activity.Delete, current, &deleted)
	})
	return deleted, err
}

// SetExcluded takes an entry out of searches and job contexts, or puts it back.
func (s *Store) SetExcluded(ctx context.Context, view View, key string, condition Condition, excluded bool) (corpus.Entry, error) {
	var result corpus.Entry
	if err := checkTarget(view, key); err != nil {
		return result, err
	}
	err := s.change(ctx, func(tx *sql.Tx) error {
		found, err := s.spot(ctx, tx, view, key)
		if err != nil {
			return err
		}
		own := found.own
		if own == nil || own.State == corpus.Deleted || own.State == corpus.Hidden {
			return corpus.ErrNotFound
		}
		if err := condition.check(own); err != nil {
			return err
		}
		next, action := *own, corpus.Include
		next.State = corpus.Active
		if excluded {
			next.State, action = corpus.Excluded, corpus.Exclude
		}
		if next.State == own.State {
			result = *own
			return nil
		}
		text, err := s.text(ctx, tx, own.ID)
		if err != nil {
			return err
		}
		if result, err = s.save(ctx, tx, own, next, action, text); err != nil {
			return err
		}
		result.Stale = own.Stale
		return s.recordChange(ctx, tx, string(action), own, &result)
	})
	return result, err
}

// KeepUnretained records a write the job was not granted, so the run's
// activity can show it. No view shows it.
func (s *Store) KeepUnretained(ctx context.Context, view View, key string, document corpus.Document) error {
	document, err := s.checkWrite(view, key, document)
	if err != nil {
		return err
	}
	return s.guardedWrite(ctx, func(tx *sql.Tx) error {
		at := time.Now().UTC()
		entry := corpus.Entry{ID: uuid.NewString(), Collection: view.Collection, Element: view.Element, Key: key, Revision: 1, State: corpus.Active,
			Metadata: document.Metadata, CreatedAt: at, UpdatedAt: at, UpdatedBy: s.actor}
		entry.ETag = etag(entry)
		if err := s.addRevision(ctx, tx, entry, corpus.Write, &document.Text); err != nil {
			return err
		}
		call := s.call(activity.Write, view.Collection)
		call.Outcome, call.Element, call.Key, call.Version = activity.Unretained, view.Element, key, version(entry)
		return s.activity.Record(ctx, tx, s.caller, call)
	})
}

func (s *Store) text(ctx context.Context, tx *sql.Tx, id string) (string, error) {
	var text string
	err := tx.QueryRowContext(ctx, "SELECT text FROM "+table+" WHERE id=?", id).Scan(&text)
	return text, err
}

func (s *Store) recordChange(ctx context.Context, tx *sql.Tx, operation string, before, after *corpus.Entry) error {
	call := s.call(operation, after.Collection)
	call.Element, call.Key, call.Version = after.Element, after.Key, version(*after)
	if before != nil {
		call.Before = version(*before)
	}
	return s.activity.Record(ctx, tx, s.caller, call)
}

// checkSourceFree reports a source another knowledge entry copies.
func (s *Store) checkSourceFree(ctx context.Context, tx *sql.Tx, entry corpus.Entry) error {
	if entry.Source == nil {
		return nil
	}
	var taken bool
	err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+table+" WHERE collection='knowledge' AND state<>'deleted' AND source_name=? AND source_id=? AND id<>?)",
		entry.Source.Name, entry.Source.ID, entry.ID).Scan(&taken)
	if err == nil && taken {
		err = corpus.ErrSourceTaken
	}
	return err
}

// save stores the entry's next revision with its text, moves the replaced text
// to the revision it belongs to, and updates the search index.
func (s *Store) save(ctx context.Context, tx *sql.Tx, previous *corpus.Entry, next corpus.Entry, action corpus.Action, text string) (corpus.Entry, error) {
	next.Revision++
	next.ETag = etag(next)
	next.Stale = false
	next.UpdatedAt, next.UpdatedBy = time.Now().UTC(), s.actor
	if previous == nil {
		next.CreatedAt = next.UpdatedAt
	} else if _, err := tx.ExecContext(ctx, "UPDATE ordos_corpus_revisions SET text=(SELECT d.text FROM "+table+" d WHERE d.id=entry) WHERE entry=? AND revision=?", previous.ID, previous.Revision); err != nil {
		return next, err
	}
	refs, err := json.Marshal(next.Refs)
	if err != nil {
		return next, err
	}
	var source corpus.Source
	if next.Source != nil {
		source = *next.Source
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO "+table+
		" (id,collection,element,key,revision,state,base,summary,media_type,language,source_name,source_id,source_url,source_version,refs,created_at,updated_at,updated_by,text)"+
		" VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)"+
		" ON CONFLICT(id) DO UPDATE SET revision=excluded.revision,state=excluded.state,base=excluded.base,summary=excluded.summary,media_type=excluded.media_type,"+
		"language=excluded.language,source_name=excluded.source_name,source_id=excluded.source_id,source_url=excluded.source_url,source_version=excluded.source_version,"+
		"refs=excluded.refs,updated_at=excluded.updated_at,updated_by=excluded.updated_by,text=excluded.text",
		next.ID, string(next.Collection), next.Element, next.Key, next.Revision, string(next.State), next.Base, next.Summary, next.MediaType, next.Language,
		source.Name, source.ID, source.URL, source.Version, string(refs), timestamp(next.CreatedAt), timestamp(next.UpdatedAt), next.UpdatedBy, text); err != nil {
		return next, err
	}
	if err := s.addRevision(ctx, tx, next, action, nil); err != nil {
		return next, err
	}
	if next.State == corpus.Active || next.State == corpus.Excluded {
		return next, s.index.Track(ctx, tx, next.ID, next.Summary, next.MediaType, next.Language, text)
	}
	return next, s.index.Forget(ctx, tx, next.ID)
}

func (s *Store) addRevision(ctx context.Context, tx *sql.Tx, entry corpus.Entry, action corpus.Action, text *string) error {
	state, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO ordos_corpus_revisions (entry,revision,action,actor,at,entry_state,text) VALUES (?,?,?,?,?,?,?)",
		entry.ID, entry.Revision, string(action), entry.UpdatedBy, timestamp(entry.UpdatedAt), string(state), text)
	return err
}

// CollectUnusedRevisions drops up to limit texts that no recorded call cites
// and that a later change replaced or no view ever showed. It reports how many
// it dropped.
func (s *Store) CollectUnusedRevisions(ctx context.Context, limit int) (int, error) {
	if limit < 1 {
		return 0, errors.New("a cleanup needs a positive limit")
	}
	var dropped int64
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		unused := " WHERE (entry,revision) IN (SELECT r.entry,r.revision FROM ordos_corpus_revisions r" +
			" WHERE r.text IS NOT NULL AND NOT " + activity.Cited("r.entry", "r.revision") + " AND %s EXISTS(SELECT 1 FROM " + table + " d WHERE d.id=r.entry) ORDER BY r.at LIMIT ?)"
		for _, statement := range []string{
			"UPDATE ordos_corpus_revisions SET text=NULL" + fmt.Sprintf(unused, ""),
			"DELETE FROM ordos_corpus_revisions" + fmt.Sprintf(unused, "NOT"),
		} {
			result, err := tx.ExecContext(ctx, statement, int64(limit)-dropped)
			if err != nil {
				return err
			}
			count, err := result.RowsAffected()
			if err != nil {
				return err
			}
			dropped += count
		}
		return nil
	})
	return int(dropped), err
}

// CopyLayerTx gives an element without memory the memories another element
// changed. Each copy keeps the global revision it accounts for.
func (s *Store) CopyLayerTx(ctx context.Context, tx *sql.Tx, from, to string) error {
	for _, element := range []string{from, to} {
		if element == "" {
			return errors.New("copying memory needs two elements")
		}
		if err := corpus.CheckElement(element); err != nil {
			return err
		}
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+columns+",d.text FROM "+table+" d WHERE d.collection='memory' AND d.element=? AND d.state<>'deleted' ORDER BY d.key", from)
	if err != nil {
		return err
	}
	defer rows.Close()
	type copied struct {
		entry corpus.Entry
		text  string
	}
	var layer []copied
	for rows.Next() {
		var memory copied
		if memory.entry, err = scan(rows, &memory.text); err != nil {
			return err
		}
		layer = append(layer, memory)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, memory := range layer {
		next := memory.entry
		next.ID, next.Element, next.Revision = uuid.NewString(), to, 0
		action := corpus.Write
		switch next.State {
		case corpus.Hidden:
			action = corpus.Hide
		case corpus.Excluded:
			action = corpus.Exclude
		}
		if _, err := s.save(ctx, tx, nil, next, action, memory.text); err != nil {
			return err
		}
	}
	return nil
}

// RemoveLayerTx removes one element's changes so its jobs see global memory
// again. Recorded calls keep the revisions they cite.
func (s *Store) RemoveLayerTx(ctx context.Context, tx *sql.Tx, element string) error {
	// The empty element selects global memory.
	if element == "" {
		return errors.New("removing a memory layer requires an element")
	}
	if err := corpus.CheckElement(element); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, "SELECT id FROM "+table+" WHERE collection='memory' AND element=?", element)
	if err != nil {
		return err
	}
	defer rows.Close()
	var entries []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		entries = append(entries, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, id := range entries {
		for _, statement := range []string{
			"UPDATE ordos_corpus_revisions SET text=d.text FROM " + table + " d WHERE d.id=?1 AND entry=d.id AND ordos_corpus_revisions.revision=d.revision",
			// Cleanup already dropped the text of the revisions no call cites.
			"DELETE FROM ordos_corpus_revisions WHERE entry=? AND text IS NULL",
			"DELETE FROM " + table + " WHERE id=?",
		} {
			if _, err := tx.ExecContext(ctx, statement, id); err != nil {
				return err
			}
		}
		if err := s.index.Forget(ctx, tx, id); err != nil {
			return err
		}
	}
	return nil
}
