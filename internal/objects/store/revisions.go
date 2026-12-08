package store

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/objects"
)

func validID(id string) bool {
	if len(id) != 32 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

// retainRevision stores metadata and a blob reference, never a second copy of bytes.
func retainRevision(ctx context.Context, tx *sql.Tx, entry *record) error {
	if entry == nil {
		return nil
	}
	data, err := json.Marshal(entry.Object)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO ordos_resource_object_revisions(id,revision,object,blob) VALUES(?,?,?,?) ON CONFLICT DO NOTHING", entry.ID, entry.Revision, string(data), entry.blob)
	return err
}

// GetByID returns the current object and its metadata.
func (s *Store) GetByID(ctx context.Context, id string) (objects.Object, error) {
	if !validID(id) {
		return objects.Object{}, objects.ErrInvalid
	}
	var entry record
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		var err error
		entry, err = scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM ordos_resource_objects WHERE id=?", id))
		if err != nil {
			return err
		}
		entry.Metadata, err = readMetadata(ctx, tx, objects.Address{Namespace: entry.Namespace, Key: entry.Key})
		return err
	})
	return entry.Object, err
}

func revisionRecord(ctx context.Context, tx *sql.Tx, id string, revision int64) (record, error) {
	var entry record
	var data string
	err := tx.QueryRowContext(ctx, "SELECT object,blob FROM ordos_resource_object_revisions WHERE id=? AND revision=?", id, revision).Scan(&data, &entry.blob)
	if err == nil {
		err = json.Unmarshal([]byte(data), &entry.Object)
		return entry, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return entry, err
	}
	entry, err = scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM ordos_resource_objects WHERE id=? AND revision=?", id, revision))
	if err == nil {
		entry.Metadata, err = readMetadata(ctx, tx, objects.Address{Namespace: entry.Namespace, Key: entry.Key})
	}
	return entry, err
}

func (s *Store) version(ctx context.Context, runID, id string, revision int64) (record, error) {
	var entry record
	if !validID(id) || revision < 1 {
		return entry, objects.ErrInvalid
	}
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		if runID != "" {
			var observed bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM ordos_resource_operations WHERE run_id=? AND object_id=? AND (revision=? OR before_revision=?))", runID, id, revision, revision).Scan(&observed); err != nil {
				return err
			}
			if !observed {
				return objects.ErrNotFound
			}
		}
		var err error
		entry, err = revisionRecord(ctx, tx, id, revision)
		return err
	})
	return entry, err
}

// Revision returns current or retained metadata for an exact object revision.
func (s *Store) Revision(ctx context.Context, id string, revision int64) (objects.Object, error) {
	entry, err := s.version(ctx, "", id, revision)
	return entry.Object, err
}

// ActivityVersion resolves a revision only if the run observed it.
func (s *Store) ActivityVersion(ctx context.Context, runID, id string, revision int64) (objects.Object, error) {
	if runID == "" {
		return objects.Object{}, objects.ErrInvalid
	}
	entry, err := s.version(ctx, runID, id, revision)
	return entry.Object, err
}

// OpenRevision opens retained bytes with a lease that protects them from cleanup.
func (s *Store) OpenRevision(ctx context.Context, id string, revision int64, expectedETag string, part objects.Range) (io.ReadCloser, objects.Object, error) {
	return s.openVersion(ctx, "", id, revision, expectedETag, part)
}

// OpenActivityVersion opens a revision observed by the run.
func (s *Store) OpenActivityVersion(ctx context.Context, runID, id string, revision int64, expectedETag string, part objects.Range) (io.ReadCloser, objects.Object, error) {
	if runID == "" {
		return nil, objects.Object{}, objects.ErrInvalid
	}
	return s.openVersion(ctx, runID, id, revision, expectedETag, part)
}

func (s *Store) openVersion(ctx context.Context, runID, id string, revision int64, expectedETag string, part objects.Range) (io.ReadCloser, objects.Object, error) {
	entry, err := s.version(ctx, runID, id, revision)
	if err != nil {
		return nil, objects.Object{}, err
	}
	return s.openRevisionContent(ctx, entry, expectedETag, part)
}

// CollectUnusedRevisions removes old metadata snapshots without activity references.
func (s *Store) CollectUnusedRevisions(ctx context.Context, limit int) (int, error) {
	if limit < 1 || limit > 1000 {
		return 0, objects.ErrInvalid
	}
	var count int64
	err := s.database.Write(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `DELETE FROM ordos_resource_object_revisions WHERE (id,revision) IN (
   SELECT r.id,r.revision FROM ordos_resource_object_revisions r
   WHERE NOT EXISTS(SELECT 1 FROM ordos_resource_objects o WHERE o.id=r.id AND o.revision=r.revision)
   AND NOT EXISTS(SELECT 1 FROM ordos_resource_operations a WHERE a.object_id=r.id AND a.revision=r.revision)
   AND NOT EXISTS(SELECT 1 FROM ordos_resource_operations a WHERE a.object_id=r.id AND a.before_revision=r.revision)
   ORDER BY r.id,r.revision LIMIT ?)`, limit)
		if err != nil {
			return err
		}
		count, err = result.RowsAffected()
		return err
	})
	return int(count), err
}

// openRevisionContent protects the revision's blob from cleanup until the reader closes.
func (s *Store) openRevisionContent(ctx context.Context, entry record, expectedETag string, part objects.Range) (io.ReadCloser, objects.Object, error) {
	if err := part.Validate(); err != nil {
		return nil, objects.Object{}, err
	}
	object := entry.Object
	if expectedETag != "" && expectedETag != object.ETag {
		return nil, objects.Object{}, objects.ErrConflict
	}
	if part.Offset > object.Size {
		return nil, objects.Object{}, fmt.Errorf("offset exceeds object size: %w", objects.ErrInvalid)
	}
	length := object.Size - part.Offset
	if part.Length >= 0 {
		length = min(length, part.Length)
	}
	if object.Kind == objects.Symlink {
		return io.NopCloser(strings.NewReader(object.Target[part.Offset : part.Offset+length])), object, nil
	}
	blob := entry.blob
	// Protect the blob before reading; the activity may be forgotten concurrently.
	lease, err := s.protect(ctx, blob)
	if err != nil {
		if errors.Is(err, errLeaseExpired) {
			return nil, objects.Object{}, objects.ErrNotFound
		}
		return nil, objects.Object{}, err
	}
	var body io.ReadCloser
	if object.Kind == objects.Chunked {
		body, err = s.openChunked(lease.ctx, blob, part.Offset, length)
	} else {
		body, _, err = s.files.ReadRange(lease.ctx, blob, part.Offset, length)
	}
	if err != nil {
		lease.close()
		if errors.Is(err, blobstore.ErrNotFound) {
			return nil, object, objects.ErrNotFound
		}
		return nil, object, err
	}
	return &pinnedReader{ReadCloser: body, transfer: lease}, object, nil
}
