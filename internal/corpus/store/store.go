// Package store keeps memories and knowledge, their revisions and their search
// index. It does not authorize callers: they select what a caller may read or
// write.
package store

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"time"

	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/corpus/index"
	"code.kilantis.com/ordos/internal/db"
)

//go:embed schema
var schema embed.FS

// Schema requires the activity schema, whose calls cite revisions.
func Schema() (string, fs.FS, error) {
	files, err := fs.Sub(schema, "schema")
	return "corpus", files, err
}

// Limits are the project's settings for entries.
type Limits struct {
	// EntryBytes bounds an entry's text, per collection.
	EntryBytes map[corpus.Collection]int
	// Language is the language of an entry that names none.
	Language string
}

type Store struct {
	db       *db.Database
	activity *activity.Store
	index    *index.Index
	engine   *corpus.Engine
	limits   func() Limits
	// elementState is the SQL condition that an element's status is the bound
	// value, for an element column expression.
	elementState func(element string) string
	removeFiles  func(ctx context.Context, tx *sql.Tx, key string) error

	// caller and guard belong to one request.
	actor  string
	caller activity.Caller
	guard  func(context.Context, *sql.Tx) error
}

type Options struct {
	Database *db.Database
	Activity *activity.Store
	// Limits is read by every write, so changed settings apply at once.
	Limits       func() Limits
	ElementState func(element string) string
	// RemoveFiles removes the files of a deleted knowledge entry.
	RemoveFiles func(ctx context.Context, tx *sql.Tx, key string) error
}

func New(options Options) *Store {
	return &Store{db: options.Database, activity: options.Activity, index: index.New(options.Database), limits: options.Limits,
		elementState: options.ElementState, removeFiles: options.RemoveFiles}
}

// Index is the store the embedding engine fills.
func (s *Store) Index() *index.Index { return s.index }

// UseEngine makes vector search available. It must run before any request.
func (s *Store) UseEngine(engine *corpus.Engine) { s.engine = engine }

// For binds the store to one request: its author, the job its calls are
// recorded for, and a check that runs in the transaction of every change.
func (s *Store) For(actor string, caller activity.Caller, guard func(context.Context, *sql.Tx) error) *Store {
	bound := *s
	bound.actor, bound.caller, bound.guard = actor, caller, guard
	return &bound
}

func (s *Store) change(ctx context.Context, change func(*sql.Tx) error) error {
	err := s.guardedWrite(ctx, change)
	if err == nil {
		s.engine.Wake()
	}
	return err
}

func (s *Store) guardedWrite(ctx context.Context, change func(*sql.Tx) error) error {
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		if s.guard != nil {
			if err := s.guard(ctx, tx); err != nil {
				return err
			}
		}
		return change(tx)
	})
}

// observe reads, in the same transaction as the record of the call when a job
// makes it.
func (s *Store) observe(ctx context.Context, read func(*sql.Tx) error) error {
	if s.caller.IsJob() {
		return s.guardedWrite(ctx, read)
	}
	return s.db.Read(ctx, read)
}

func (s *Store) call(operation string, collection corpus.Collection) activity.Call {
	resource := activity.Memory
	if collection == corpus.Knowledge {
		resource = activity.Knowledge
	}
	return activity.Call{Resource: resource, Operation: operation}
}

// Fixed-width UTC timestamps preserve chronological order in text columns.
const timestampFormat = "2006-01-02T15:04:05.000000000Z"

func timestamp(at time.Time) string { return at.UTC().Format(timestampFormat) }

// stale reports that the global counterpart of a layer's entry, aliased d, is no
// longer the revision the entry started from.
const stale = "(d.element<>'' AND d.base<>coalesce((SELECT g.revision FROM " + table + " g WHERE g.collection=d.collection AND g.element='' AND g.key=d.key),0))"

// columns reads an entry aliased d.
const columns = "d.id,d.collection,d.element,d.key,d.revision,d.state,d.base," + stale +
	",d.summary,d.media_type,d.language,d.source_name,d.source_id,d.source_url,d.source_version,d.refs,d.created_at,d.updated_at,d.updated_by"

const table = "ordos_corpus_entries"

type row interface{ Scan(...any) error }

// scan reads columns, then the extra destinations.
func scan(r row, extra ...any) (corpus.Entry, error) {
	var entry corpus.Entry
	var source corpus.Source
	var refs, created, updated string
	err := r.Scan(append([]any{&entry.ID, &entry.Collection, &entry.Element, &entry.Key, &entry.Revision, &entry.State, &entry.Base, &entry.Stale,
		&entry.Summary, &entry.MediaType, &entry.Language, &source.Name, &source.ID, &source.URL, &source.Version, &refs, &created, &updated, &entry.UpdatedBy}, extra...)...)
	if errors.Is(err, sql.ErrNoRows) {
		return corpus.Entry{}, corpus.ErrNotFound
	}
	if err != nil {
		return corpus.Entry{}, err
	}
	entry.ETag = etag(entry)
	if source != (corpus.Source{}) {
		entry.Source = &source
	}
	if err := json.Unmarshal([]byte(refs), &entry.Refs); err != nil {
		return corpus.Entry{}, fmt.Errorf("decoding the references of entry %s: %w", entry.ID, err)
	}
	if entry.CreatedAt, err = parseTime(created); err != nil {
		return corpus.Entry{}, err
	}
	entry.UpdatedAt, err = parseTime(updated)
	return entry, err
}

func etag(entry corpus.Entry) string {
	return entry.ID + "." + strconv.FormatInt(entry.Revision, 10)
}

func version(entry corpus.Entry) *activity.Version {
	return &activity.Version{Item: entry.ID, Revision: entry.Revision}
}

func parseTime(value string) (time.Time, error) { return time.Parse(time.RFC3339Nano, value) }

// RecordCall records a call of the request's job that reached no entry.
func (s *Store) RecordCall(ctx context.Context, call activity.Call) error {
	return s.guardedWrite(ctx, func(tx *sql.Tx) error { return s.activity.Record(ctx, tx, s.caller, call) })
}
