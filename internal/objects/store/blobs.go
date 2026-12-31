package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"time"

	"code.kilantis.com/ordos/internal/blobstore"
)

// CheckNewCatalog rejects a new catalog over existing data. The first cleanup
// would otherwise delete files still referenced by the previous database.
func CheckNewCatalog(ctx context.Context, files *blobstore.Files) error {
	keys, _, err := files.ListPage(ctx, "resources/blob", "", 1)
	if err != nil {
		return err
	}
	if len(keys) != 0 {
		return errors.New("cannot initialize a new database with existing blobs: restore the matching database or use an empty object store")
	}
	return nil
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

	// Protect the final key before publishing it.
	finalLease, err := s.protect(ctx, final)
	if err != nil {
		return "", 0, "", nil, err
	}
	if err := s.files.Move(finalLease.ctx, staging, final); err != nil {
		finalLease.close()
		return "", 0, "", nil, err
	}
	return final, counter.count, etag, finalLease, nil
}

// readRange refuses a stored blob shorter than its catalog entry before the
// download starts.
func readRange(ctx context.Context, files *blobstore.Files, key string, offset, length int64) (io.ReadCloser, error) {
	body, received, err := files.ReadRange(ctx, key, offset, length)
	if err != nil {
		return nil, err
	}
	if received != length {
		body.Close()
		return nil, fmt.Errorf("stored blob %s is truncated", key)
	}
	return body, nil
}

// Published blobs and manifests share this content-addressed namespace.
const blobPrefix = "resources/blob/sha256/"

// blobKey names a published blob by its SHA-256 digest.
func blobKey(etag string) string {
	return blobPrefix + etag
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
