// Package store catalogs objects in SQLite and stores immutable bytes
// separately. Pins and catalog references protect bytes during reclamation.
package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/objects"
)

//go:embed schema
var schema embed.FS

func Schema() (string, fs.FS, error) {
	files, err := fs.Sub(schema, "schema")
	return "resources", files, err
}

type Store struct {
	database       *db.Database
	files          *blobstore.Files
	guard          func(context.Context, *sql.Tx) error
	runID          string
	jobRunID       string
	group          objects.TransferGroup
	chunkThreshold int64
}

func New(database *db.Database, files *blobstore.Files) *Store {
	return &Store{database: database, files: files}
}

// WithGuard binds a lifecycle check to the transaction that publishes a change.
func (s *Store) WithGuard(guard func(context.Context, *sql.Tx) error) *Store {
	copy := *s
	copy.guard = guard
	return &copy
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

// chunkThresholdOrDefault resolves the store’s optional override.
func (s *Store) chunkThresholdOrDefault() int64 {
	if s.chunkThreshold > 0 {
		return s.chunkThreshold
	}
	return defaultChunkThreshold
}

func (s *Store) check(ctx context.Context, tx *sql.Tx) error {
	if s.guard != nil {
		return s.guard(ctx, tx)
	}
	return nil
}

const columns = "namespace, key, etag, kind, size, mode, target, updated_at, blob, id, revision"

type record struct {
	objects.Object
	blob string
}

func scan(row interface{ Scan(...any) error }) (record, error) {
	var entry record
	var at string
	err := row.Scan(&entry.Namespace, &entry.Key, &entry.ETag, &entry.Kind, &entry.Size, &entry.Mode, &entry.Target, &at, &entry.blob, &entry.ID, &entry.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return record{}, objects.ErrNotFound
	}
	if err != nil {
		return record{}, err
	}
	entry.UpdatedAt, err = time.Parse(time.RFC3339Nano, at)
	return entry, err
}

func lookup(ctx context.Context, tx *sql.Tx, address objects.Address) (record, error) {
	return scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM ordos_resource_objects WHERE namespace = ? AND key = ?", address.Namespace, address.Key))
}

func validateAddress(address objects.Address) error {
	if _, err := objects.Key(address.Namespace); err != nil {
		return fmt.Errorf("namespace: %w", err)
	}
	_, err := objects.Key(address.Key)
	return err
}

func (s *Store) read(ctx context.Context, address objects.Address) (record, error) {
	if err := validateAddress(address); err != nil {
		return record{}, err
	}
	var entry record
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		var err error
		entry, err = lookup(ctx, tx, address)
		return err
	})
	return entry, err
}

func (s *Store) Head(ctx context.Context, address objects.Address) (objects.Object, error) {
	if s.runID == "" {
		entry, err := s.read(ctx, address)
		return entry.Object, err
	}
	if err := validateAddress(address); err != nil {
		return objects.Object{}, err
	}
	var entry record
	err := s.database.Write(ctx, func(tx *sql.Tx) error {
		var err error
		entry, err = lookup(ctx, tx, address)
		if err != nil {
			return err
		}
		return s.audit(ctx, tx, journal{operation: "head", address: address, entry: &entry})
	})
	return entry.Object, err
}

func (s *Store) Open(ctx context.Context, address objects.Address, expectedETag string, part objects.Range) (io.ReadCloser, objects.Object, error) {
	if err := validateAddress(address); err != nil {
		return nil, objects.Object{}, err
	}
	if err := part.Validate(); err != nil {
		return nil, objects.Object{}, err
	}
	var entry record
	var lease *transfer
	err := s.database.Write(ctx, func(tx *sql.Tx) error {
		var err error
		entry, err = lookup(ctx, tx, address)
		if err != nil {
			return err
		}
		if expectedETag != "" && expectedETag != entry.ETag {
			return objects.ErrConflict
		}
		if part.Offset > entry.Size {
			return fmt.Errorf("offset exceeds object size: %w", objects.ErrInvalid)
		}
		if entry.Kind == objects.File || entry.Kind == objects.Chunked {
			// Pinning the manifest also protects its chunks during the read.
			lease, err = s.reserve(ctx, tx, entry.blob)
		}
		if err != nil {
			return err
		}
		return s.audit(ctx, tx, journal{operation: "read", address: address, entry: &entry})
	})
	if err != nil {
		return nil, objects.Object{}, err
	}
	length := entry.Size - part.Offset
	if part.Length >= 0 {
		length = min(length, part.Length)
	}
	if entry.Kind == objects.Symlink {
		return io.NopCloser(strings.NewReader(entry.Target[part.Offset : part.Offset+length])), entry.Object, nil
	}
	lease.start(ctx)
	var body io.ReadCloser
	if entry.Kind == objects.Chunked {
		body, err = s.openChunked(lease.ctx, entry.blob, part.Offset, length)
	} else {
		body, _, err = s.files.ReadRange(lease.ctx, entry.blob, part.Offset, length)
	}
	if err != nil {
		lease.close()
		return nil, entry.Object, err
	}
	return &pinnedReader{ReadCloser: body, transfer: lease}, entry.Object, nil
}

func token() string {
	var bytes [16]byte
	rand.Read(bytes[:])
	return hex.EncodeToString(bytes[:])
}

// Put conditionally replaces an object. Files use content hashes as ETags;
// chunked files use the manifest hash. Symlinks use random version tokens.
func (s *Store) Put(ctx context.Context, address objects.Address, object objects.Object, content io.Reader, size int64, condition objects.Condition) (objects.Object, error) {
	if err := validateAddress(address); err != nil {
		return objects.Object{}, err
	}
	if err := condition.Validate(); err != nil {
		return objects.Object{}, err
	}
	if err := ctx.Err(); err != nil {
		return objects.Object{}, err
	}
	if object.Kind == "" {
		object.Kind = objects.File
	}
	if object.Mode > 0o777 || size < -1 {
		return objects.Object{}, fmt.Errorf("invalid mode or size: %w", objects.ErrInvalid)
	}
	object.Key, object.Namespace, object.UpdatedAt = address.Key, address.Namespace, time.Now().UTC()
	var blob string
	var lease *transfer
	var chunks []manifestEntry
	switch object.Kind {
	case objects.File:
		if content == nil || object.Target != "" {
			return objects.Object{}, fmt.Errorf("file requires content and no link target: %w", objects.ErrInvalid)
		}
		var err error
		blob, object.Size, object.ETag, object.Kind, lease, chunks, err = s.putContent(ctx, content, size)
		if err != nil {
			return objects.Object{}, err
		}
		defer func() {
			lease.close()
			for _, entry := range chunks {
				entry.lease.close()
			}
		}()
		ctx = lease.ctx
	case objects.Symlink:
		if err := validateTarget(object.Target); err != nil {
			return objects.Object{}, err
		}
		object.Size = int64(len(object.Target))
		object.ETag = token()
	default:
		return objects.Object{}, fmt.Errorf("kind must be file or symlink: %w", objects.ErrInvalid)
	}
	err := s.database.Write(ctx, func(tx *sql.Tx) error {
		if lease != nil {
			if err := lease.check(ctx, tx); err != nil {
				return err
			}
		}
		// Check every chunk lease before committing the manifest.
		for _, entry := range chunks {
			if err := entry.lease.check(ctx, tx); err != nil {
				return err
			}
		}
		if err := s.check(ctx, tx); err != nil {
			return err
		}
		if err := mutable(ctx, tx, address.Namespace); err != nil {
			return err
		}
		if err := matches(ctx, tx, address, condition); err != nil {
			return err
		}
		var previous *record
		old, err := lookup(ctx, tx, address)
		object.ID, object.Revision = token(), 1
		if err == nil {
			previous = &old
			object.ID, object.Revision = old.ID, old.Revision+1
		} else if !errors.Is(err, objects.ErrNotFound) {
			return err
		}
		if object.Kind == objects.Chunked {
			if err := publishChunks(ctx, tx, blob, chunks); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO ordos_resource_objects (`+columns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(namespace, key) DO UPDATE SET etag=excluded.etag, kind=excluded.kind, size=excluded.size, mode=excluded.mode, target=excluded.target, updated_at=excluded.updated_at, blob=excluded.blob, revision=excluded.revision`,
			address.Namespace, object.Key, object.ETag, object.Kind, object.Size, object.Mode, object.Target, object.UpdatedAt.Format(time.RFC3339Nano), blob, object.ID, object.Revision)
		if err != nil {
			return err
		}
		return s.audit(ctx, tx, journal{operation: "write", address: address, entry: &record{Object: object, blob: blob}, previous: previous})
	})
	// Shared blobs are reclaimed only by CollectUnused.
	if err != nil {
		return objects.Object{}, err
	}
	return object, nil
}

// putBlob hashes a staged upload and promotes it to a content-addressed key.
// Its returned lease protects the blob until the caller commits a reference.
func (s *Store) putBlob(ctx context.Context, content io.Reader, size int64) (blob string, blobSize int64, etag string, lease *transfer, err error) {
	staging := "resources/blob/staging/" + token()
	stagingLease, err := s.protect(ctx, staging)
	if err != nil {
		return "", 0, "", nil, err
	}
	defer stagingLease.close()

	hash := sha256.New()
	counter := &countReader{Reader: io.TeeReader(content, hash)}
	if err := s.files.Write(stagingLease.ctx, staging, counter, size); err != nil {
		return "", 0, "", nil, errors.Join(err, s.discard(stagingLease.ctx, []string{staging}))
	}
	// A stale lease may already have let cleanup remove the staged bytes.
	if err := s.database.Read(ctx, func(tx *sql.Tx) error { return stagingLease.check(ctx, tx) }); err != nil {
		return "", 0, "", nil, errors.Join(err, s.discard(stagingLease.ctx, []string{staging}))
	}
	etag = hex.EncodeToString(hash.Sum(nil))
	final := blobKey(etag)

	// Protect the final key before checking or publishing it.
	finalLease, err := s.protect(ctx, final)
	if err != nil {
		return "", 0, "", nil, err
	}
	exists, err := s.files.Exists(finalLease.ctx, final)
	if err != nil {
		finalLease.close()
		return "", 0, "", nil, err
	}
	if exists {
		// Cleanup can reclaim the staging upload if this discard fails.
		_ = s.discard(stagingLease.ctx, []string{staging})
	} else if err := s.files.Move(finalLease.ctx, staging, final); err != nil {
		finalLease.close()
		return "", 0, "", nil, err
	}
	return final, counter.count, etag, finalLease, nil
}

// Published blobs and manifests share this content-addressed namespace.
const blobPrefix = "resources/blob/sha256/"

// blobKey names a published blob by its SHA-256 digest.
func blobKey(etag string) string {
	return blobPrefix + etag
}

// blobHashPattern validates SHA-256 digests.
var blobHashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// OpenBlob reads raw blob bytes by hash, protected from cleanup until closed.
func (s *Store) OpenBlob(ctx context.Context, hash string) (io.ReadCloser, int64, error) {
	if !blobHashPattern.MatchString(hash) {
		return nil, 0, fmt.Errorf("hash must be 64 lowercase hex characters: %w", objects.ErrInvalid)
	}
	blob := blobKey(hash)
	lease, err := s.protect(ctx, blob)
	if err != nil {
		return nil, 0, err
	}
	body, size, err := s.files.Read(lease.ctx, blob)
	if err != nil {
		lease.close()
		if errors.Is(err, blobstore.ErrNotFound) {
			return nil, 0, objects.ErrNotFound
		}
		return nil, 0, err
	}
	return &pinnedReader{ReadCloser: body, transfer: lease}, size, nil
}

func validateTarget(target string) error {
	if target == "" || len(target) > 4096 || !utf8.ValidString(target) || strings.ContainsRune(target, 0) {
		return fmt.Errorf("link target must contain 1–4096 UTF-8 bytes without NUL: %w", objects.ErrInvalid)
	}
	return nil
}

// discard is only for new blobs that have never reached a catalog publication.
func (s *Store) discard(ctx context.Context, blobs []string) error {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	for _, blob := range blobs {
		if err := s.files.Delete(cleanup, blob); err != nil {
			return err
		}
	}
	return nil
}

type countReader struct {
	io.Reader
	count int64
}

func (r *countReader) Read(data []byte) (int, error) {
	n, err := r.Reader.Read(data)
	r.count += int64(n)
	return n, err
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

func matches(ctx context.Context, tx *sql.Tx, address objects.Address, condition objects.Condition) error {
	if condition.Force && !condition.RequireExisting {
		return nil
	}
	entry, err := lookup(ctx, tx, address)
	if errors.Is(err, objects.ErrNotFound) {
		if condition.RequireExisting {
			return objects.ErrNotFound
		}
		if condition.ETag == "" {
			return nil
		}
		return objects.ErrConflict
	}
	if err != nil {
		return err
	}
	if !condition.Force && (condition.ETag == "" || entry.ETag != condition.ETag) {
		return objects.ErrConflict
	}
	return nil
}

func (s *Store) Delete(ctx context.Context, address objects.Address, condition objects.Condition) error {
	if err := validateAddress(address); err != nil {
		return err
	}
	if err := condition.Validate(); err != nil {
		return err
	}
	if condition.ETag == "" && !condition.Force {
		return fmt.Errorf("delete requires an ETag or force: %w", objects.ErrInvalid)
	}
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		if err := s.check(ctx, tx); err != nil {
			return err
		}
		if err := mutable(ctx, tx, address.Namespace); err != nil {
			return err
		}
		if err := matches(ctx, tx, address, condition); err != nil {
			return err
		}
		old, err := lookup(ctx, tx, address)
		if err == nil {
			if err = s.audit(ctx, tx, journal{operation: "delete", address: address, previous: &old}); err != nil {
				return err
			}
		} else if !errors.Is(err, objects.ErrNotFound) {
			return err
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM ordos_resource_objects WHERE namespace = ? AND key = ?", address.Namespace, address.Key)
		return err
	})
}

func (s *Store) Snapshot(ctx context.Context, sourceNamespace, destinationNamespace string) error {
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		return s.SnapshotTx(ctx, tx, sourceNamespace, destinationNamespace)
	})
}

// SnapshotTx lets settlement publish its result and immutable file references together.
func (s *Store) SnapshotTx(ctx context.Context, tx *sql.Tx, sourceNamespace, destinationNamespace string) error {
	return s.SnapshotSourcesTx(ctx, tx, []SnapshotSource{{Namespace: sourceNamespace}}, destinationNamespace)
}

type SnapshotSource struct {
	Namespace string
	Prefix    string
}

// SnapshotSourcesTx captures disjoint collections together; overlapping keys fail.
func (s *Store) SnapshotSourcesTx(ctx context.Context, tx *sql.Tx, sources []SnapshotSource, destinationNamespace string) error {
	if _, err := objects.Key(destinationNamespace); err != nil {
		return err
	}
	for _, source := range sources {
		if _, err := objects.Key(source.Namespace); err != nil {
			return err
		}
		if source.Prefix != "" {
			if _, err := objects.Key(source.Prefix); err != nil {
				return err
			}
		}
		if source.Namespace == destinationNamespace {
			return fmt.Errorf("snapshot destination must be new: %w", objects.ErrInvalid)
		}
	}
	if err := s.check(ctx, tx); err != nil {
		return err
	}
	if err := createSnapshot(ctx, tx, destinationNamespace); err != nil {
		return err
	}
	for _, source := range sources {
		if err := copyRows(ctx, tx, source, destinationNamespace); err != nil {
			return err
		}
	}
	return nil
}

// copyRows catalogues the source keys under the destination, labels included:
// the bytes are shared, never copied.
func copyRows(ctx context.Context, tx *sql.Tx, source SnapshotSource, destinationNamespace string) error {
	var tooLong bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM ordos_resource_objects WHERE namespace=? AND length(CAST(? || key AS BLOB))>1024)", source.Namespace, source.Prefix).Scan(&tooLong); err != nil {
		return err
	}
	if tooLong {
		return fmt.Errorf("prefixed key exceeds 1024 bytes: %w", objects.ErrInvalid)
	}
	var overlap bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM ordos_resource_objects a JOIN ordos_resource_objects b ON ? || a.key=b.key WHERE a.namespace=? AND b.namespace=?)`, source.Prefix, source.Namespace, destinationNamespace).Scan(&overlap); err != nil {
		return err
	}
	if overlap {
		return fmt.Errorf("snapshot sources contain overlapping keys: %w", objects.ErrConflict)
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO ordos_resource_objects ("+columns+") SELECT ?, ? || key, etag, kind, size, mode, target, updated_at, blob, lower(hex(randomblob(16))), 1 FROM ordos_resource_objects WHERE namespace = ?", destinationNamespace, source.Prefix, source.Namespace); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO ordos_resource_object_metadata (namespace, key, name, value) SELECT ?, ? || key, name, value FROM ordos_resource_object_metadata WHERE namespace = ?", destinationNamespace, source.Prefix, source.Namespace); err != nil {
		return err
	}
	return nil
}

// ReplaceNamespaceTx makes the mutable destination a copy of the source
// collection, which may be absent: an absent source leaves it empty.
func (s *Store) ReplaceNamespaceTx(ctx context.Context, tx *sql.Tx, source, destination string) error {
	for _, namespace := range []string{source, destination} {
		if _, err := objects.Key(namespace); err != nil {
			return err
		}
	}
	if source == destination {
		return fmt.Errorf("copy destination must differ from its source: %w", objects.ErrInvalid)
	}
	if err := s.RemoveNamespaceTx(ctx, tx, destination); err != nil {
		return err
	}
	if err := mutable(ctx, tx, destination); err != nil {
		return err
	}
	return copyRows(ctx, tx, SnapshotSource{Namespace: source}, destination)
}

func createSnapshot(ctx context.Context, tx *sql.Tx, destinationNamespace string) error {
	result, err := tx.ExecContext(ctx, "INSERT INTO ordos_resource_namespaces(name, immutable) VALUES (?, 1) ON CONFLICT DO NOTHING", destinationNamespace)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("snapshot destination already exists: %w", objects.ErrConflict)
	}
	return nil
}

// KeyTake names a destination key TakeKeysTx makes equal to the source's.
// Expect and Mode identify the destination file; an empty Expect means absent.
type KeyTake struct {
	Key, Expect string
	Mode        uint32
}

// TakeKeysTx gives each listed key of the mutable destination the content,
// metadata included, that the source holds under it, or removes it where the
// source has none. A key whose destination content does not match its
// Expect ETag or Mode is refused with ErrConflict, leaving the transaction to the
// caller.
func (s *Store) TakeKeysTx(ctx context.Context, tx *sql.Tx, source, destination string, takes []KeyTake) error {
	for _, namespace := range []string{source, destination} {
		if _, err := objects.Key(namespace); err != nil {
			return err
		}
	}
	if err := s.check(ctx, tx); err != nil {
		return err
	}
	if err := mutable(ctx, tx, destination); err != nil {
		return err
	}
	for _, take := range takes {
		address := objects.Address{Namespace: destination, Key: take.Key}
		if err := validateAddress(address); err != nil {
			return err
		}
		current, err := lookup(ctx, tx, address)
		switch {
		case errors.Is(err, objects.ErrNotFound):
			if take.Expect != "" {
				return fmt.Errorf("%s changed meanwhile: %w", take.Key, objects.ErrConflict)
			}
		case err != nil:
			return err
		case current.ETag != take.Expect || current.Mode != take.Mode:
			return fmt.Errorf("%s changed meanwhile: %w", take.Key, objects.ErrConflict)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM ordos_resource_objects WHERE namespace = ? AND key = ?", destination, take.Key); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO ordos_resource_objects ("+columns+") SELECT ?, key, etag, kind, size, mode, target, updated_at, blob, lower(hex(randomblob(16))), 1 FROM ordos_resource_objects WHERE namespace = ? AND key = ?", destination, source, take.Key); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO ordos_resource_object_metadata (namespace, key, name, value) SELECT ?, key, name, value FROM ordos_resource_object_metadata WHERE namespace = ? AND key = ?", destination, source, take.Key); err != nil {
			return err
		}
	}
	return nil
}
