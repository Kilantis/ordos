package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/objects"
)

// retain keeps an object's revision for the calls that cite it: its
// description and where its bytes are, never a second copy of them.
func retain(ctx context.Context, tx *sql.Tx, entry record) error {
	entry.Base, entry.Stale = "", false
	data, err := json.Marshal(entry.Object)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO ordos_resource_revisions(id,revision,object,blob) VALUES(?,?,?,?) ON CONFLICT DO NOTHING", entry.ID, entry.Revision, string(data), entry.blob)
	return err
}

// recorded returns a revision one of the run's calls cites.
func (s *Store) recorded(ctx context.Context, tx *sql.Tx, runID string, version activity.Version) (record, error) {
	var entry record
	cited, err := s.activity.Cites(ctx, tx, runID, version)
	if err != nil {
		return entry, err
	}
	if !cited {
		return entry, objects.ErrNotFound
	}
	var data string
	err = tx.QueryRowContext(ctx, "SELECT object,blob FROM ordos_resource_revisions WHERE id=? AND revision=?", version.Item, version.Revision).Scan(&data, &entry.blob)
	if errors.Is(err, sql.ErrNoRows) {
		return entry, objects.ErrNotFound
	}
	if err != nil {
		return entry, err
	}
	err = json.Unmarshal([]byte(data), &entry.Object)
	return entry, err
}

// Recorded describes a revision one of the run's calls read or changed.
func (s *Store) Recorded(ctx context.Context, runID string, version activity.Version) (objects.Object, error) {
	var entry record
	err := s.database.Read(ctx, func(tx *sql.Tx) (err error) {
		entry, err = s.recorded(ctx, tx, runID, version)
		return err
	})
	return entry.Object, err
}

// OpenRecorded opens the bytes of a revision one of the run's calls read or
// changed.
func (s *Store) OpenRecorded(ctx context.Context, runID string, version activity.Version, etag string, part objects.Range) (io.ReadCloser, objects.Object, error) {
	var entry record
	var lease *transfer
	err := s.database.Write(ctx, func(tx *sql.Tx) (err error) {
		if entry, err = s.recorded(ctx, tx, runID, version); err != nil {
			return err
		}
		lease, err = s.reserveContent(ctx, tx, entry, etag, part)
		return err
	})
	if err != nil {
		return nil, objects.Object{}, err
	}
	return s.openContent(ctx, entry, lease, part)
}

// reserveContent protects the bytes of an object about to be read. Only a link
// has none to protect. A non-empty etag requires that version.
func (s *Store) reserveContent(ctx context.Context, tx *sql.Tx, entry record, etag string, part objects.Range) (*transfer, error) {
	if err := part.Validate(); err != nil {
		return nil, err
	}
	switch {
	case entry.Kind == objects.Hidden:
		return nil, objects.ErrNotFound
	case etag != "" && etag != entry.ETag:
		return nil, objects.ErrConflict
	case part.Offset > entry.Size:
		return nil, fmt.Errorf("offset exceeds object size: %w", objects.ErrInvalid)
	case entry.Kind == objects.Symlink:
		return nil, nil
	}
	// Pinning a manifest also protects its chunks during the read.
	lease, err := s.reserve(ctx, tx, entry.blob)
	if errors.Is(err, errLeaseExpired) {
		return nil, objects.ErrNotFound
	}
	return lease, err
}

func (s *Store) openContent(ctx context.Context, entry record, lease *transfer, part objects.Range) (io.ReadCloser, objects.Object, error) {
	length := entry.Size - part.Offset
	if part.Length >= 0 {
		length = min(length, part.Length)
	}
	if entry.Kind == objects.Symlink {
		return io.NopCloser(strings.NewReader(entry.Target[part.Offset : part.Offset+length])), entry.Object, nil
	}
	lease.start(ctx)
	var body io.ReadCloser
	var err error
	if entry.Kind == objects.Chunked {
		body, err = s.openChunked(lease.ctx, entry.blob, part.Offset, length)
	} else {
		body, err = readRange(lease.ctx, s.files, entry.blob, part.Offset, length)
	}
	if err != nil {
		lease.close()
		if errors.Is(err, blobstore.ErrNotFound) {
			err = objects.ErrNotFound
		}
		return nil, entry.Object, err
	}
	return &pinnedReader{ReadCloser: body, transfer: lease}, entry.Object, nil
}

// CollectUnusedRevisions drops up to limit revisions no recorded call cites.
func (s *Store) CollectUnusedRevisions(ctx context.Context, limit int) (int, error) {
	if limit < 1 || limit > 1000 {
		return 0, objects.ErrInvalid
	}
	var count int64
	err := s.database.Write(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, "DELETE FROM ordos_resource_revisions WHERE (id,revision) IN ("+
			"SELECT r.id,r.revision FROM ordos_resource_revisions r WHERE NOT "+activity.Cited("r.id", "r.revision")+" LIMIT ?)", limit)
		if err != nil {
			return err
		}
		count, err = result.RowsAffected()
		return err
	})
	return int(count), err
}
