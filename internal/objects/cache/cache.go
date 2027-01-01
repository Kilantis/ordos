// Package cache stores replaceable job archives without retaining history.
package cache

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"sort"
	"time"

	"code.kilantis.com/ordos/internal/blobstore"
)

// Cache keys are separate from object blobs.
const prefix = "cache"

// Cache provides key-based archive access over one store's Files.
type Cache struct {
	files *blobstore.Files
}

// New uses ordos’s configured object store.
func New(files *blobstore.Files) *Cache {
	return &Cache{files: files}
}

// keyOf validates a cache key and returns its blob key. Jobs choose cache keys,
// so one may extend another, as go and go/mod do. Hashing keeps every archive at
// the same level: S3 services backed by a file system refuse an object whose key
// is also the parent of another.
func keyOf(key string) (string, error) {
	validated, err := blobstore.Key(key)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s/%x", prefix, sha256.Sum256([]byte(validated))), nil
}

// Get returns found=false when the archive is absent or evicted.
func (c *Cache) Get(ctx context.Context, key string) (content io.ReadCloser, size int64, found bool, err error) {
	full, err := keyOf(key)
	if err != nil {
		return nil, 0, false, err
	}
	content, size, err = c.files.Read(ctx, full)
	if err != nil {
		if errors.Is(err, blobstore.ErrNotFound) {
			return nil, 0, false, nil
		}
		return nil, 0, false, err
	}
	return content, size, true, nil
}

// Put replaces an archive atomically. Concurrent writes use the last complete
// upload. Fails with blobstore.ErrNotFound unless the key already exists, or
// allowMissing is set to create it.
func (c *Cache) Put(ctx context.Context, key string, content io.Reader, size int64, allowMissing bool) error {
	full, err := keyOf(key)
	if err != nil {
		return err
	}
	if !allowMissing {
		exists, err := c.files.Exists(ctx, full)
		if err != nil {
			return err
		}
		if !exists {
			return blobstore.ErrNotFound
		}
	}
	return c.files.Write(ctx, full, content, size)
}

// CollectUnused removes expired entries, then the oldest entries until the total
// size fits maxTotalSize. Equal modification times are ordered by blob key.
// limit is the listing page size, not a total entry limit.
// Concurrent uploads may change the total during collection; a later sweep catches them.
func (c *Cache) CollectUnused(ctx context.Context, maxTotalSize int64, maxAge time.Duration, limit int) (removed int, err error) {
	if maxTotalSize < 0 {
		return 0, fmt.Errorf("cache size cap must be nonnegative, got %d", maxTotalSize)
	}
	if maxAge < 0 {
		return 0, fmt.Errorf("cache age cutoff must be nonnegative, got %s", maxAge)
	}
	if limit < 1 || limit > 1000 {
		return 0, fmt.Errorf("cache cleanup limit must be 1-1000, got %d", limit)
	}
	var entries []blobstore.Entry
	for after := ""; ; {
		page, next, err := c.files.StatPage(ctx, prefix, after, limit)
		if err != nil {
			return 0, err
		}
		entries = append(entries, page...)
		if next == "" {
			break
		}
		after = next
	}
	cutoff := time.Now().Add(-maxAge)
	var total int64
	kept := entries[:0]
	for _, current := range entries {
		if current.Modified.Before(cutoff) {
			if err := c.files.Delete(ctx, current.Key); err != nil {
				return removed, err
			}
			removed++
			continue
		}
		kept = append(kept, current)
		total += current.Size
	}
	sort.Slice(kept, func(i, j int) bool {
		if kept[i].Modified.Equal(kept[j].Modified) {
			return kept[i].Key < kept[j].Key
		}
		return kept[i].Modified.Before(kept[j].Modified)
	})
	for _, current := range kept {
		if total <= maxTotalSize {
			break
		}
		if err := c.files.Delete(ctx, current.Key); err != nil {
			return removed, err
		}
		total -= current.Size
		removed++
	}
	return removed, nil
}
