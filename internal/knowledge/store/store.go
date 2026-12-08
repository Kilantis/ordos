// Package store persists current knowledge entries and recorded operations.
package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync/atomic"
	"time"

	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/knowledge"
)

//go:embed schema/*.sql
var migrations embed.FS

type schemaFS struct {
	fs.FS
	prefix string
}

func (f schemaFS) ReadFile(name string) ([]byte, error) {
	b, err := fs.ReadFile(f.FS, name)
	if err != nil {
		return nil, err
	}
	return []byte(strings.ReplaceAll(string(b), "{{prefix}}", f.prefix)), nil
}

func checkPrefix(prefix string) error {
	for i, c := range prefix {
		if !(c >= 'a' && c <= 'z' || c == '_' || i > 0 && c >= '0' && c <= '9') {
			return fmt.Errorf("invalid knowledge table prefix")
		}
	}
	return nil
}

func Schema(prefix string) (string, fs.FS, error) {
	if err := checkPrefix(prefix); err != nil {
		return "", nil, err
	}
	dir, err := fs.Sub(migrations, "schema")
	if err != nil {
		return "", nil, err
	}
	return "knowledge-store:" + prefix, schemaFS{FS: dir, prefix: prefix}, nil
}

// Store shares the database's serialized writer and concurrent reader pool.
// Callers apply Schema before New and own the database lifetime.
// This layer does not authorize access: callers must check rights before reading
// by ID, reading excluded content, or accessing the mutation journal.
type Store struct {
	db         *db.Database
	table      string
	index      string
	journal    string
	reads      string
	activity   string
	runID      string
	jobID      string
	revisions  string
	targets    string
	points     string
	indexState string
	limits     *atomic.Pointer[corpus.Limits]
	guard      func(context.Context, *sql.Tx) error
}

func New(database *db.Database, prefix string, limits corpus.Limits) (*Store, error) {
	if database == nil {
		return nil, errors.New("knowledge store requires a database")
	}
	if err := checkPrefix(prefix); err != nil {
		return nil, err
	}
	s := &Store{db: database, table: prefix + "entries", index: prefix + "search", journal: prefix + "mutations", reads: prefix + "reads", activity: prefix + "activity", revisions: prefix + "revisions", targets: prefix + "targets", points: prefix + "points", indexState: prefix + "index", limits: new(atomic.Pointer[corpus.Limits])}
	if err := s.SetLimits(limits); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) SetLimits(limits corpus.Limits) error {
	if err := limits.Validate(); err != nil {
		return err
	}
	s.limits.Store(&limits)
	return nil
}

// Fixed-width UTC timestamps preserve chronological order in text columns.
const timestampFormat = "2006-01-02T15:04:05.000000000Z"

const columns = "id,scope,key,revision,state,title,media_type,language,source_name,source_id,source_url,source_version,refs,created_at,updated_at,updated_by"

type row interface{ Scan(...any) error }

// Extra destinations follow metadata columns, for content and pagination.
func scan(r row, extra ...any) (knowledge.Entry, error) {
	var d knowledge.Entry
	var scope, refs, created, updated string
	args := []any{&d.ID, &scope, &d.Identity.Key, &d.Revision, &d.State,
		&d.Title, &d.MediaType, &d.Language, &d.Source.Name, &d.Source.ID, &d.Source.URL, &d.Source.Version,
		&refs, &created, &updated, &d.UpdatedBy}
	if err := r.Scan(append(args, extra...)...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return d, corpus.ErrNotFound
		}
		return d, err
	}
	var err error
	if d.Identity.Scope, err = corpus.ParseScope(scope); err != nil {
		return d, fmt.Errorf("decode stored knowledge entry scope: %v", err)
	}
	if err = json.Unmarshal([]byte(refs), &d.Refs); err != nil {
		return d, err
	}
	if d.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
		return d, err
	}
	d.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated)
	return d, err
}

func (s *Store) get(ctx context.Context, tx *sql.Tx, id string) (knowledge.Entry, error) {
	return scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM "+s.table+" WHERE id=?", id))
}

func (s *Store) persist(ctx context.Context, tx *sql.Tx, d knowledge.Entry, body string) error {
	refs, err := json.Marshal(d.Refs)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO "+s.table+" ("+columns+",text,input_hash) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)"+
		" ON CONFLICT(id) DO UPDATE SET revision=excluded.revision,state=excluded.state,"+
		"title=excluded.title,media_type=excluded.media_type,language=excluded.language,source_name=excluded.source_name,"+
		"source_id=excluded.source_id,source_url=excluded.source_url,source_version=excluded.source_version,"+
		"refs=excluded.refs,updated_at=excluded.updated_at,updated_by=excluded.updated_by,text=excluded.text,input_hash=excluded.input_hash",
		d.ID, d.Identity.Scope.String(), d.Identity.Key, d.Revision, d.State,
		d.Title, d.MediaType, d.Language, d.Source.Name, d.Source.ID, d.Source.URL, d.Source.Version, string(refs),
		d.CreatedAt.UTC().Format(timestampFormat), d.UpdatedAt.UTC().Format(timestampFormat), d.UpdatedBy, body, inputHash(d.Title, d.MediaType, body))
	return err
}

func (s *Store) record(ctx context.Context, tx *sql.Tx, d knowledge.Entry, action knowledge.Action) error {
	if s.runID != "" {
		if err := s.recordActivity(ctx, tx, s.runID, s.jobID, d, string(action), max(0, d.Revision-1)); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO "+s.journal+
		" (entry,scope,key,revision,action,actor,at) VALUES (?,?,?,?,?,?,?)",
		d.ID, d.Identity.Scope.String(), d.Identity.Key, d.Revision, action, d.UpdatedBy, d.UpdatedAt.UTC().Format(timestampFormat))
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO "+s.targets+" (entry,revision,input_hash) SELECT id,revision,input_hash FROM "+s.table+" WHERE id=?"+
		" ON CONFLICT(entry) DO UPDATE SET revision=excluded.revision,input_hash=excluded.input_hash,state='pending',attempts=0,next_attempt=0,error=''", d.ID)
	return err
}

func inputHash(title, mediaType, body string) string {
	h := sha256.New()
	for _, value := range []string{title, mediaType, body} {
		var length [8]byte
		binary.BigEndian.PutUint64(length[:], uint64(len(value)))
		h.Write(length[:])
		h.Write([]byte(value))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func checkID(id string) error {
	if len(id) == 0 || len(id) > 64 {
		return corpus.ErrNotFound
	}
	return nil
}

// ForRequest fixes limits and the mutation guard for one request. Cross-store
// guards require both stores to share this Database instance.
func (s *Store) ForRequest(limits corpus.Limits, check func(context.Context, *sql.Tx) error) (*Store, error) {
	request := &Store{db: s.db, table: s.table, index: s.index, journal: s.journal, reads: s.reads, activity: s.activity, runID: s.runID, jobID: s.jobID, revisions: s.revisions, targets: s.targets, points: s.points, indexState: s.indexState, limits: new(atomic.Pointer[corpus.Limits]), guard: check}
	if err := request.SetLimits(limits); err != nil {
		return nil, err
	}
	return request, nil
}

func (s *Store) write(ctx context.Context, change func(*sql.Tx) error) error {
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		if s.guard != nil {
			if err := s.guard(ctx, tx); err != nil {
				return err
			}
		}
		return change(tx)
	})
}
