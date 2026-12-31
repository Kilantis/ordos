// Package store catalogs files in SQLite and keeps their immutable bytes
// apart. Pins and catalog references protect bytes during reclamation.
package store

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"time"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/objects"
)

//go:embed schema
var schema embed.FS

// Schema requires the activity schema, whose calls cite revisions.
func Schema() (string, fs.FS, error) {
	files, err := fs.Sub(schema, "schema")
	return "resources", files, err
}

type Store struct {
	database       *db.Database
	files          *blobstore.Files
	activity       *activity.Store
	binding        Binding
	chunkThreshold int64
}

func New(database *db.Database, files *blobstore.Files, calls *activity.Store) *Store {
	return &Store{database: database, files: files, activity: calls}
}

// Binding attaches the store to one request.
type Binding struct {
	// Caller is the job whose activity records the calls, on Resource. A
	// recorded key starts with KeyPrefix.
	Caller    activity.Caller
	Resource  activity.Resource
	KeyPrefix string
	// Outcome is what the recorded calls came to, Retained by default.
	Outcome activity.Outcome
	// Over makes an element's layer show the global files it does not change,
	// and leave out those it hides: it is the view of the element's jobs.
	Over bool
	// MaxTotal bounds the size of all the files of the namespace, when positive.
	MaxTotal int64
	// Guard runs in the transaction of every change, and of every call of a
	// job.
	Guard func(context.Context, *sql.Tx) error
}

func (s *Store) Bind(binding Binding) *Store {
	bound := *s
	bound.binding = binding
	return &bound
}

// WithChunkThreshold sets the activation threshold: objects at or above this
// size are chunked, and putContent buffers up to this many bytes while
// deciding. It does not affect the size of individual chunks once chunking
// is active (see chunkMinSize, chunkMaxSize, chunkAverageBits). Zero selects
// the default; positive values below 64 KiB are raised to 64 KiB.
func (s *Store) WithChunkThreshold(threshold int64) *Store {
	if threshold != 0 && threshold < minChunkThreshold {
		threshold = minChunkThreshold
	}
	copy := *s
	copy.chunkThreshold = threshold
	return &copy
}

// chunkThresholdOrDefault resolves the store's optional override.
func (s *Store) chunkThresholdOrDefault() int64 {
	if s.chunkThreshold > 0 {
		return s.chunkThreshold
	}
	return defaultChunkThreshold
}

func (s *Store) check(ctx context.Context, tx *sql.Tx) error {
	if s.binding.Guard != nil {
		return s.binding.Guard(ctx, tx)
	}
	return nil
}

func (s *Store) change(ctx context.Context, change func(*sql.Tx) error) error {
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		if err := s.check(ctx, tx); err != nil {
			return err
		}
		return change(tx)
	})
}

// observe reads, in the same transaction as the record of the call when a job
// makes it.
func (s *Store) observe(ctx context.Context, read func(*sql.Tx) error) error {
	if s.binding.Caller.IsJob() {
		return s.change(ctx, read)
	}
	return s.database.Read(ctx, read)
}

// record is a stored row, with the place of its bytes.
type record struct {
	objects.Object
	blob string
}

const table = "ordos_resource_objects"

// stale is the condition that the global file changed since a layer's row o
// started from it.
const stale = "o.namespace GLOB 'element/*' AND o.base<>ifnull((SELECT g.etag FROM " + table + " g WHERE g.namespace='" + objects.Files + "' AND g.key=o.key),'')"

const columns = "o.namespace,o.key,o.id,o.revision,o.etag,o.kind,o.size,o.mode,o.target,o.blob,o.base,o.updated_at," + stale

func scan(row interface{ Scan(...any) error }) (record, error) {
	var entry record
	var at string
	err := row.Scan(&entry.Namespace, &entry.Key, &entry.ID, &entry.Revision, &entry.ETag, &entry.Kind, &entry.Size, &entry.Mode, &entry.Target, &entry.blob, &entry.Base, &at, &entry.Stale)
	if errors.Is(err, sql.ErrNoRows) {
		return record{}, objects.ErrNotFound
	}
	if err != nil {
		return record{}, err
	}
	entry.Element = objects.LayerElement(entry.Namespace)
	entry.UpdatedAt, err = time.Parse(time.RFC3339Nano, at)
	return entry, err
}

// timestamp has a fixed width, so stored times sort as text.
func timestamp(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05.000000000Z") }

func lookup(ctx context.Context, tx *sql.Tx, address objects.Address) (*record, error) {
	entry, err := scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM "+table+" o WHERE o.namespace=? AND o.key=?", address.Namespace, address.Key))
	if errors.Is(err, objects.ErrNotFound) {
		return nil, nil
	}
	return &entry, err
}

// spot is what the store holds at an address: the address's own row, and the
// global file under it when the binding looks through the layer.
type spot struct {
	own, global *record
	over        bool
}

func (s *Store) spot(ctx context.Context, tx *sql.Tx, address objects.Address) (spot, error) {
	found := spot{over: s.binding.Over && objects.LayerElement(address.Namespace) != ""}
	var err error
	if found.own, err = lookup(ctx, tx, address); err != nil || objects.LayerElement(address.Namespace) == "" {
		return found, err
	}
	found.global, err = lookup(ctx, tx, objects.Address{Namespace: objects.Files, Key: address.Key})
	return found, err
}

// visible is what the binding shows at the address, nil when it shows nothing.
// The layer itself shows the rows that hide a global file.
func (f spot) visible() *record {
	switch {
	case !f.over:
		return f.own
	case f.own == nil:
		return f.global
	case f.own.Kind == objects.Hidden:
		return nil
	}
	return f.own
}

func (f spot) globalETag() string {
	if f.global == nil {
		return ""
	}
	return f.global.ETag
}

func object(entry *record) *objects.Object {
	if entry == nil {
		return nil
	}
	return &entry.Object
}

func validateAddress(address objects.Address) error {
	if _, err := objects.Key(address.Namespace); err != nil {
		return fmt.Errorf("namespace: %w", err)
	}
	_, err := objects.Key(address.Key)
	return err
}

// Head returns the object at an address, with its labels.
func (s *Store) Head(ctx context.Context, address objects.Address) (objects.Object, error) {
	var seen objects.Object
	if err := validateAddress(address); err != nil {
		return seen, err
	}
	err := s.observe(ctx, func(tx *sql.Tx) error {
		entry, err := s.see(ctx, tx, address)
		if err != nil {
			return err
		}
		seen = entry.Object
		return s.record(ctx, tx, activity.Read, address, entry, nil)
	})
	if err != nil {
		return objects.Object{}, err
	}
	return seen, nil
}

// see returns what the binding shows at an address, with its labels.
func (s *Store) see(ctx context.Context, tx *sql.Tx, address objects.Address) (*record, error) {
	found, err := s.spot(ctx, tx, address)
	if err != nil {
		return nil, err
	}
	entry := found.visible()
	if entry == nil {
		return nil, objects.ErrNotFound
	}
	entry.Labels, err = readLabels(ctx, tx, entry.Object)
	return entry, err
}

// Open reads the bytes of the object at an address. A non-empty etag requires
// that version.
func (s *Store) Open(ctx context.Context, address objects.Address, etag string, part objects.Range) (io.ReadCloser, objects.Object, error) {
	if err := validateAddress(address); err != nil {
		return nil, objects.Object{}, err
	}
	var entry *record
	var lease *transfer
	err := s.change(ctx, func(tx *sql.Tx) error {
		var err error
		if entry, err = s.see(ctx, tx, address); err != nil {
			return err
		}
		if lease, err = s.reserveContent(ctx, tx, *entry, etag, part); err != nil {
			return err
		}
		return s.record(ctx, tx, activity.Read, address, entry, nil)
	})
	if err != nil {
		return nil, objects.Object{}, err
	}
	return s.openContent(ctx, *entry, lease, part)
}

func token() string {
	var bytes [16]byte
	rand.Read(bytes[:])
	return hex.EncodeToString(bytes[:])
}

// staged is content ready to be published. Its leases protect the bytes until
// then.
type staged struct {
	record
	lease  *transfer
	chunks []manifestEntry
}

// stage stores the bytes of a file or checks the target of a link. Files use
// content hashes as ETags; chunked files use the manifest hash. Links use
// random version tokens.
func (s *Store) stage(ctx context.Context, address objects.Address, fields objects.Object, content io.Reader, size int64) (staged, error) {
	ready := staged{record: record{Object: objects.Object{Namespace: address.Namespace, Key: address.Key, Element: objects.LayerElement(address.Namespace), Kind: fields.Kind, Mode: fields.Mode, Target: fields.Target}}}
	if fields.Mode > 0o777 || size < -1 {
		return ready, fmt.Errorf("invalid mode or size: %w", objects.ErrInvalid)
	}
	switch fields.Kind {
	case objects.File, "":
		if content == nil || fields.Target != "" {
			return ready, fmt.Errorf("file requires content and no link target: %w", objects.ErrInvalid)
		}
		var err error
		ready.blob, ready.Size, ready.ETag, ready.Kind, ready.lease, ready.chunks, err = s.putContent(ctx, content, size)
		return ready, err
	case objects.Symlink:
		ready.Size, ready.ETag = int64(len(fields.Target)), token()
		return ready, checkTarget(fields.Target)
	}
	return ready, fmt.Errorf("kind must be file or symlink: %w", objects.ErrInvalid)
}

func checkTarget(target string) error {
	if target == "" || len(target) > 4096 || !utf8.ValidString(target) || strings.ContainsRune(target, 0) {
		return fmt.Errorf("link target must contain 1–4096 UTF-8 bytes without NUL: %w", objects.ErrInvalid)
	}
	return nil
}

func (r staged) release() {
	if r.lease != nil {
		r.lease.close()
	}
	for _, chunk := range r.chunks {
		chunk.lease.close()
	}
}

// context cancels with the protection of the bytes.
func (r staged) context(ctx context.Context) context.Context {
	if r.lease != nil {
		return r.lease.ctx
	}
	return ctx
}

// publish checks that the bytes are still protected and catalogs their chunks.
func (r staged) publish(ctx context.Context, tx *sql.Tx) error {
	if r.lease != nil {
		if err := r.lease.check(ctx, tx); err != nil {
			return err
		}
	}
	for _, chunk := range r.chunks {
		if err := chunk.lease.check(ctx, tx); err != nil {
			return err
		}
	}
	if r.Kind != objects.Chunked {
		return nil
	}
	return publishChunks(ctx, tx, r.blob, r.chunks)
}

type PutOptions struct {
	Condition objects.Condition
	// Base records the ETag of the global file an element's version now
	// accounts for. Nil keeps the base of the element's version, or takes the
	// current global file when the element had none.
	Base *string
}

// StageFile stores the only file of a namespace ahead of a transaction of the
// caller, which publishes it there and releases it after the commit or the
// rollback. Publishing the same content again changes nothing; another content
// is refused.
func (s *Store) StageFile(ctx context.Context, address objects.Address, content io.Reader, size int64) (publish func(context.Context, *sql.Tx) error, release func(), err error) {
	if err := validateAddress(address); err != nil {
		return nil, nil, err
	}
	ready, err := s.stage(ctx, address, objects.Object{Kind: objects.File, Mode: 0644}, content, size)
	if err != nil {
		return nil, nil, err
	}
	return func(ctx context.Context, tx *sql.Tx) error {
		current, err := lookup(ctx, tx, address)
		if err != nil {
			return err
		}
		if current != nil {
			if current.ETag != ready.ETag {
				return objects.ErrConflict
			}
			return nil
		}
		if err := ready.publish(ctx, tx); err != nil {
			return err
		}
		if err := mutable(ctx, tx, address.Namespace); err != nil {
			return err
		}
		if _, err := save(ctx, tx, nil, ready.record); err != nil {
			return err
		}
		return s.Freeze(ctx, tx, address.Namespace)
	}, ready.release, nil
}

// FileChange is one file in a batch protected by a collection-wide version.
type FileChange struct {
	Key    string
	Remove bool
	Mode   uint32
	Data   []byte
}

// StageChanges keeps uploaded blobs leased until the caller commits or rolls
// back the catalog transaction. The caller checks the collection version.
func (s *Store) StageChanges(ctx context.Context, namespace string, changes []FileChange) (func(context.Context, *sql.Tx) error, func(), error) {
	ready := make([]staged, len(changes))
	release := func() {
		for _, file := range ready {
			file.release()
		}
	}
	for i, change := range changes {
		address := objects.Address{Namespace: namespace, Key: change.Key}
		if err := validateAddress(address); err != nil {
			release()
			return nil, nil, err
		}
		if change.Remove {
			continue
		}
		var err error
		ready[i], err = s.stage(ctx, address, objects.Object{Kind: objects.File, Mode: change.Mode}, bytes.NewReader(change.Data), int64(len(change.Data)))
		if err != nil {
			release()
			return nil, nil, err
		}
	}
	return func(ctx context.Context, tx *sql.Tx) error {
		if err := s.check(ctx, tx); err != nil {
			return err
		}
		if err := mutable(ctx, tx, namespace); err != nil {
			return err
		}
		for i, change := range changes {
			address := objects.Address{Namespace: namespace, Key: change.Key}
			old, err := lookup(ctx, tx, address)
			if err != nil {
				return err
			}
			if err := cite(ctx, tx, old); err != nil {
				return err
			}
			if change.Remove {
				if err := remove(ctx, tx, address); err != nil {
					return err
				}
				if err := s.record(ctx, tx, activity.Delete, address, nil, old); err != nil {
					return err
				}
				continue
			}
			if err := ready[i].publish(ctx, tx); err != nil {
				return err
			}
			next, err := save(ctx, tx, old, ready[i].record)
			if err != nil {
				return err
			}
			if err := s.record(ctx, tx, activity.Write, address, &next, old); err != nil {
				return err
			}
		}
		return s.checkTotal(ctx, tx, namespace)
	}, release, nil
}

// Put creates or replaces an object. An element's first version of a global
// file takes its labels.
func (s *Store) Put(ctx context.Context, address objects.Address, fields objects.Object, content io.Reader, size int64, options PutOptions) (objects.Object, error) {
	if err := validateAddress(address); err != nil {
		return objects.Object{}, err
	}
	// Refuse what the publication would refuse before storing the content.
	if err := s.change(ctx, func(tx *sql.Tx) error {
		_, err := s.changeable(ctx, tx, address, options.Condition)
		return err
	}); err != nil {
		return objects.Object{}, err
	}
	ready, err := s.stage(ctx, address, fields, content, size)
	defer ready.release()
	if err != nil {
		return objects.Object{}, err
	}
	ctx = ready.context(ctx)
	next := ready.record
	err = s.change(ctx, func(tx *sql.Tx) error {
		if err := ready.publish(ctx, tx); err != nil {
			return err
		}
		found, err := s.changeable(ctx, tx, address, options.Condition)
		if err != nil {
			return err
		}
		replaced := found.visible()
		if err := cite(ctx, tx, replaced); err != nil {
			return err
		}
		switch {
		case options.Base != nil:
			if next.Element == "" || len(*options.Base) > 64 {
				return fmt.Errorf("base must be the ETag of a global file, for an element's version: %w", objects.ErrInvalid)
			}
			next.Base = *options.Base
		case found.own != nil:
			next.Base = found.own.Base
		default:
			next.Base = found.globalETag()
		}
		next.Stale = next.Element != "" && next.Base != found.globalETag()
		if next, err = save(ctx, tx, found.own, next); err != nil {
			return err
		}
		if err := s.checkTotal(ctx, tx, address.Namespace); err != nil {
			return err
		}
		if found.over && found.own == nil && replaced != nil {
			next.Labels = replaced.Labels
			if err := writeLabels(ctx, tx, next.Object, next.Labels); err != nil {
				return err
			}
		} else if next.Labels, err = readLabels(ctx, tx, next.Object); err != nil {
			return err
		}
		next.Created = replaced == nil
		return s.record(ctx, tx, activity.Write, address, &next, replaced)
	})
	// Shared blobs are reclaimed only by CollectUnused.
	if err != nil {
		return objects.Object{}, err
	}
	return next.Object, nil
}

func (s *Store) checkTotal(ctx context.Context, tx *sql.Tx, namespace string) error {
	if s.binding.MaxTotal <= 0 {
		return nil
	}
	var total int64
	if err := tx.QueryRowContext(ctx, "SELECT coalesce(sum(size),0) FROM "+table+" WHERE namespace=?", namespace).Scan(&total); err != nil {
		return err
	}
	if total > s.binding.MaxTotal {
		return fmt.Errorf("these files hold at most %d MiB in total: %w", s.binding.MaxTotal>>20, objects.ErrTooLarge)
	}
	return nil
}

// changeable finds what a change replaces, and checks that it applies.
func (s *Store) changeable(ctx context.Context, tx *sql.Tx, address objects.Address, condition objects.Condition) (spot, error) {
	if err := mutable(ctx, tx, address.Namespace); err != nil {
		return spot{}, err
	}
	found, err := s.spot(ctx, tx, address)
	if err != nil {
		return found, err
	}
	return found, condition.Check(object(found.visible()))
}

// save stores the next revision of own, or the first one of a new object.
func save(ctx context.Context, tx *sql.Tx, own *record, next record) (record, error) {
	next.ID, next.Revision, next.UpdatedAt = token(), 1, time.Now().UTC()
	if own != nil {
		next.ID, next.Revision = own.ID, own.Revision+1
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO "+table+" (namespace,key,id,revision,etag,kind,size,mode,target,blob,base,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)"+
		" ON CONFLICT(namespace,key) DO UPDATE SET revision=excluded.revision,etag=excluded.etag,kind=excluded.kind,size=excluded.size,mode=excluded.mode,"+
		"target=excluded.target,blob=excluded.blob,base=excluded.base,updated_at=excluded.updated_at",
		next.Namespace, next.Key, next.ID, next.Revision, next.ETag, next.Kind, next.Size, next.Mode, next.Target, next.blob, next.Base, timestamp(next.UpdatedAt))
	return next, err
}

// KeepUnretained records a write the job was not granted, so the run's
// activity can show it. No namespace holds it.
func (s *Store) KeepUnretained(ctx context.Context, address objects.Address, fields objects.Object, content io.Reader, size int64) error {
	if err := validateAddress(address); err != nil {
		return err
	}
	ready, err := s.stage(ctx, address, fields, content, size)
	defer ready.release()
	if err != nil {
		return err
	}
	ctx = ready.context(ctx)
	return s.change(ctx, func(tx *sql.Tx) error {
		if err := ready.publish(ctx, tx); err != nil {
			return err
		}
		kept := ready.record
		kept.ID, kept.Revision, kept.UpdatedAt = token(), 1, time.Now().UTC()
		return s.recordOutcome(ctx, tx, activity.Write, activity.Unretained, address, &kept, nil)
	})
}

// RecordCall records a call of the job that reached no object.
func (s *Store) RecordCall(ctx context.Context, operation string, outcome activity.Outcome, address objects.Address, submitted string) error {
	return s.change(ctx, func(tx *sql.Tx) error {
		call := s.call(operation, outcome, address)
		call.Submitted = submitted
		return s.activity.Record(ctx, tx, s.binding.Caller, call)
	})
}

func (s *Store) call(operation string, outcome activity.Outcome, address objects.Address) activity.Call {
	return activity.Call{Resource: s.binding.Resource, Operation: operation, Outcome: outcome,
		Element: objects.LayerElement(address.Namespace), Key: s.binding.KeyPrefix + address.Key}
}

func (s *Store) record(ctx context.Context, tx *sql.Tx, operation string, address objects.Address, after, before *record) error {
	return s.recordOutcome(ctx, tx, operation, s.binding.Outcome, address, after, before)
}

// recordOutcome records a job's call, and keeps the revisions it cites.
func (s *Store) recordOutcome(ctx context.Context, tx *sql.Tx, operation string, outcome activity.Outcome, address objects.Address, after, before *record) error {
	if !s.binding.Caller.IsJob() {
		return nil
	}
	call := s.call(operation, outcome, address)
	if operation == activity.Read {
		// The view may have shown the global file.
		call.Element = after.Element
	}
	for _, cited := range []struct {
		entry   *record
		version **activity.Version
	}{{before, &call.Before}, {after, &call.Version}} {
		if cited.entry == nil {
			continue
		}
		if err := retain(ctx, tx, *cited.entry); err != nil {
			return err
		}
		*cited.version = &activity.Version{Item: cited.entry.ID, Revision: cited.entry.Revision}
	}
	return s.activity.Record(ctx, tx, s.binding.Caller, call)
}

func mutable(ctx context.Context, tx *sql.Tx, namespace string) error {
	if _, err := tx.ExecContext(ctx, "INSERT INTO ordos_resource_namespaces(name) VALUES (?) ON CONFLICT DO NOTHING", namespace); err != nil {
		return err
	}
	var immutable bool
	if err := tx.QueryRowContext(ctx, "SELECT immutable FROM ordos_resource_namespaces WHERE name = ?", namespace).Scan(&immutable); err != nil {
		return err
	}
	if immutable {
		return objects.ErrReadOnly
	}
	return nil
}

// Delete removes an object. Through an element's view, it hides the global
// file from the element; on the layer itself, it drops the element's version,
// so the element sees the global file again.
func (s *Store) Delete(ctx context.Context, address objects.Address, condition objects.Condition) error {
	if err := validateAddress(address); err != nil {
		return err
	}
	return s.change(ctx, func(tx *sql.Tx) error {
		found, err := s.changeable(ctx, tx, address, condition)
		if err != nil {
			return err
		}
		replaced := found.visible()
		if replaced == nil {
			return objects.ErrNotFound
		}
		if err := cite(ctx, tx, replaced); err != nil {
			return err
		}
		if !found.over || found.global == nil {
			if err := remove(ctx, tx, address); err != nil {
				return err
			}
			return s.record(ctx, tx, activity.Delete, address, nil, replaced)
		}
		hidden := record{Object: objects.Object{Namespace: address.Namespace, Key: address.Key, Element: objects.LayerElement(address.Namespace), Kind: objects.Hidden, ETag: token(), Base: found.globalETag()}}
		if hidden, err = save(ctx, tx, found.own, hidden); err != nil {
			return err
		}
		if err := writeLabels(ctx, tx, hidden.Object, nil); err != nil {
			return err
		}
		return s.record(ctx, tx, activity.Delete, address, nil, replaced)
	})
}

func remove(ctx context.Context, tx *sql.Tx, address objects.Address) error {
	_, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE namespace=? AND key=?", address.Namespace, address.Key)
	return err
}

// Rename moves an object to a free key of its namespace, in one transaction.
// Readers and recorded calls keep their content. The ID and the ETag stay; the
// new revision has the new key.
func (s *Store) Rename(ctx context.Context, address objects.Address, key string, condition objects.Condition) (objects.Object, error) {
	destination := objects.Address{Namespace: address.Namespace, Key: key}
	for _, checked := range []objects.Address{address, destination} {
		if err := validateAddress(checked); err != nil {
			return objects.Object{}, err
		}
	}
	var renamed objects.Object
	err := s.change(ctx, func(tx *sql.Tx) error {
		found, err := s.changeable(ctx, tx, address, condition)
		if err != nil {
			return err
		}
		switch {
		case found.over:
			return fmt.Errorf("an element's view cannot rename a file: %w", objects.ErrInvalid)
		case found.own == nil || found.own.Kind == objects.Hidden:
			return objects.ErrNotFound
		}
		if address.Key != key {
			taken, err := lookup(ctx, tx, destination)
			if err != nil {
				return err
			}
			if taken != nil {
				return fmt.Errorf("the destination key is in use: %w", objects.ErrConflict)
			}
			if _, err := tx.ExecContext(ctx, "UPDATE "+table+" SET key=?,revision=revision+1,updated_at=? WHERE namespace=? AND key=?", key, timestamp(time.Now()), address.Namespace, address.Key); err != nil {
				return err
			}
		}
		entry, err := s.see(ctx, tx, destination)
		if err != nil {
			return err
		}
		renamed = entry.Object
		return nil
	})
	return renamed, err
}
