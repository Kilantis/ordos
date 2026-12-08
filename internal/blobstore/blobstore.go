// Package blobstore stores byte blobs outside ordos database, addressed by keys
// whose meaning belongs to callers. It supports disk and S3-compatible backends.
// Writes replace individual keys; there are no versions, multi-key transactions,
// or background cleanup. Keys such as a, a/b, and a/b/c can coexist independently.
//
// Successful writes are durable. Reads validate the advertised size at EOF so
// incomplete transfers are reported as errors. Callers must impose their own
// content-size and listing limits. Requests already canceled are rejected before
// either backend is called.
//
// Disk removes abandoned temporary uploads when reopened. Keys are indexed
// before data publication so surviving bytes remain discoverable after a crash.
// Interrupted writes or deletes may leave missing-file listings, safe to delete.
//
// Runtime errors expose keys without storage paths, endpoints, buckets, or
// credentials. Open errors may identify the configured location so operators can
// repair it; health errors omit it because the health endpoint is public.
package blobstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/blobstore/internal/bucket"
	"code.kilantis.com/ordos/internal/blobstore/internal/disk"
)

// ErrNotFound indicates that no object exists under the requested key.
var ErrNotFound = errors.New("object not found")

// Store wraps a backend without exposing its connection settings.
type Store struct {
	backend store
}

// Disk configures local storage and the key-database lock timeout.
type Disk struct {
	// Path is an existing storage directory, absolute or relative to the
	// server's working directory.
	Path string

	// Wait bounds acquisition of the key-database lock. Zero defaults to five
	// seconds, allowing a stopping server to release it without waiting forever
	// on a second running server. The database interprets zero as an indefinite
	// wait, so an immediate lock attempt cannot be requested through this field.
	Wait time.Duration
}

// OnDisk opens an existing directory. It does not create one, because a path
// typo must fail startup instead of silently selecting a new empty store.
func OnDisk(settings Disk) (*Store, error) {
	backend, err := disk.Open(settings.Path, settings.Wait)
	if err != nil {
		return nil, err
	}
	return &Store{backend: backend}, nil
}

// S3 configures an existing S3-compatible bucket and its credentials.
type S3 struct {
	// Endpoint is the store's address, including its scheme, such as
	// `https://s3.eu-west-3.amazonaws.com`.
	Endpoint string

	// Bucket names an existing bucket; startup does not create it.
	Bucket string

	// Region is optional for backends that do not require one.
	Region string

	// AccessKey and SecretKey are both required. Missing credentials must not
	// accidentally select anonymous access.
	AccessKey, SecretKey string
}

// InBucket connects to an existing bucket. Open errors identify missing fields
// or the endpoint and bucket when connection or authentication fails.
func InBucket(ctx context.Context, settings S3) (*Store, error) {
	backend, err := bucket.Open(ctx, bucket.Access{
		Endpoint: settings.Endpoint,
		Name:     settings.Bucket,
		Region:   settings.Region,
		Key:      settings.AccessKey,
		Secret:   settings.SecretKey,
	})
	if err != nil {
		return nil, err
	}
	return &Store{backend: backend}, nil
}

// CheckHealth checks backend availability without reading or writing objects.
// Errors omit storage locations because they may appear on the public health page.
func (s *Store) CheckHealth(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.backend.CheckHealth(ctx)
}

// Close releases backend resources, including the disk key-database lock.
// Without Close that lock remains held until the process exits.
func (s *Store) Close() error {
	return s.backend.Close()
}

// Files returns key-based access without exposing storage configuration to jobs.
func (s *Store) Files() *Files {
	return &Files{backend: s.backend}
}

// store is the backend contract. Files validates keys before calling it and
// enforces transfer sizes, cancellation at entry, and filtering of listed keys.
//
// Keys must include the requested key and its slash-delimited descendants:
// element/tea includes element/tea/leaves but not element/teapot. These keys
// are independent objects; replacing or deleting a parent must preserve children.
// Files also filters listings defensively, because S3 prefixes are textual.
// Incorrect prefix boundaries could make caller-composed recursive deletions
// remove another element's artifacts.
//
// Backends provide atomic object replacement, preserve existing data when the
// input reader fails before supplying the declared size, distinguish missing
// objects from read failures, and allow concurrent calls. Backend-specific tests
// cover those properties and durability;
// shared contract tests cover hierarchy semantics across disk and S3.
// Failed Put or Delete calls do not guarantee rollback: the operation may have
// completed before a later persistence step or response failed.
type store interface {
	Put(ctx context.Context, key string, content io.Reader, size int64) error
	Move(ctx context.Context, from, to string) error
	Get(ctx context.Context, key string) (io.ReadCloser, int64, error)
	GetRange(ctx context.Context, key string, offset, length int64) (io.ReadCloser, int64, error)
	Delete(ctx context.Context, key string) error
	Keys(ctx context.Context, prefix string) ([]string, error)
	KeysPage(ctx context.Context, prefix, after string, limit int) ([]string, error)
	// Stat reports an existing key's size and last-write time without
	// transferring its content. It fails the same way Get fails for an
	// absent key.
	Stat(ctx context.Context, key string) (int64, time.Time, error)
	CheckHealth(ctx context.Context) error
	Close() error
}

// ListPage returns at most limit keys in lexical order. Next is the last key
// when another page may exist; concurrent writes before it are not revisited.
func (f *Files) ListPage(ctx context.Context, prefix, after string, limit int) (keys []string, next string, err error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if _, err := Key(prefix); err != nil {
		return nil, "", err
	}
	if after != "" {
		if _, err := Key(after); err != nil {
			return nil, "", err
		}
		if after != prefix && !strings.HasPrefix(after, prefix+"/") {
			return nil, "", fmt.Errorf("cursor is outside prefix %s", prefix)
		}
	}
	if limit < 1 || limit > 1000 {
		return nil, "", fmt.Errorf("listing limit must be from 1 to 1000")
	}
	keys, err = f.backend.KeysPage(ctx, prefix, after, limit)
	if err != nil {
		return nil, "", err
	}
	previous := after
	for _, key := range keys {
		if _, err := Key(key); err != nil {
			return nil, "", fmt.Errorf("storage listing contains an invalid key")
		}
		if key <= previous || (key != prefix && !strings.HasPrefix(key, prefix+"/")) {
			return nil, "", fmt.Errorf("storage listing is unordered or outside prefix %s", prefix)
		}
		previous = key
	}
	if len(keys) == limit {
		next = keys[len(keys)-1]
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	return keys, next, nil
}

// Files provides concurrent key-based access with consistent validation and
// missing-object errors across backends. Concurrent writes to one key use
// last-writer-wins semantics with no ordering guarantee or multi-key transaction.
type Files struct {
	backend store
}

// Write durably replaces a key with size bytes. Readers see the old or new
// object, never a mixture. A short input fails without changing the key; excess
// input is truncated to size. An error accompanying the final declared bytes
// is ignored. Size -1 streams until EOF. Other negative sizes and nil content
// are invalid. Unknown-size S3 writes use multipart uploads.
//
// Other failures may occur after publication and do not restore previous data.
// Disk retains published files and their index entries if directory sync fails.
// S3 may publish the whole object before its response is lost. Attempting
// rollback would require unreliable follow-up reads of the failing backend.
func (f *Files) Write(ctx context.Context, key string, content io.Reader, size int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	validatedKey, err := Key(key)
	if err != nil {
		return err
	}
	if content == nil {
		return fmt.Errorf("key %s: content reader is nil", key)
	}
	if size < -1 {
		return fmt.Errorf("key %s: size must be nonnegative or -1 for a stream, got %d", key, size)
	}
	input := &boundedReader{ctx: ctx, source: content, size: size}
	if err := f.backend.Put(ctx, validatedKey, input, size); err != nil {
		if errors.Is(err, errShortContent) {
			return fmt.Errorf("key %s: expected %d bytes, received %d", key, size, input.read)
		}
		return err
	}
	return nil
}

// Move publishes the bytes already durable at from as the object at to,
// without transferring them through this process, then removes from. Callers
// use it to promote a fully written staging object to its permanent key.
// A reader of to observes it whole or not at all. S3 copies before deleting, so
// failure may leave both keys; disk renames, so failure after publication may
// leave only to and a stale from listing. Callers must reclaim a leftover from
// key. Moving a key to itself checks its existence without changing it. As with
// Write, a concurrent write to to resolves by last-writer-wins.
func (f *Files) Move(ctx context.Context, from, to string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	validatedFrom, err := Key(from)
	if err != nil {
		return err
	}
	validatedTo, err := Key(to)
	if err != nil {
		return err
	}
	return f.backend.Move(ctx, validatedFrom, validatedTo)
}

// Exists reports whether an exact key exists without downloading its content.
func (f *Files) Exists(ctx context.Context, key string) (bool, error) {
	_, _, err := f.Stat(ctx, key)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// Stat reports an existing key's size and last-write time without reading its
// content. Missing keys return ErrNotFound, matching Read.
func (f *Files) Stat(ctx context.Context, key string) (size int64, modified time.Time, err error) {
	if err := ctx.Err(); err != nil {
		return 0, time.Time{}, err
	}
	validatedKey, err := Key(key)
	if err != nil {
		return 0, time.Time{}, err
	}
	size, modified, err = f.backend.Stat(ctx, validatedKey)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, time.Time{}, fmt.Errorf("key %s: %w", key, ErrNotFound)
		}
		return 0, time.Time{}, err
	}
	return size, modified, nil
}

// Entry pairs a key found by StatPage with its size and last-write time.
type Entry struct {
	Key      string
	Size     int64
	Modified time.Time
}

// StatPage pages keys under prefix exactly like ListPage, with each key's
// size and last-write time already resolved. It costs one extra Stat call
// per listed key; callers sweeping a large prefix should keep limit modest.
func (f *Files) StatPage(ctx context.Context, prefix, after string, limit int) (entries []Entry, next string, err error) {
	keys, next, err := f.ListPage(ctx, prefix, after, limit)
	if err != nil {
		return nil, "", err
	}
	entries = make([]Entry, 0, len(keys))
	for _, key := range keys {
		size, modified, err := f.Stat(ctx, key)
		if errors.Is(err, ErrNotFound) {
			continue // A concurrent deletion may remove a listed key.
		}
		if err != nil {
			return nil, "", err
		}
		entries = append(entries, Entry{Key: key, Size: size, Modified: modified})
	}
	return entries, next, nil
}

// Read returns an object's reader and advertised size. The caller must close
// the reader, even without consuming it. Size is verified only when reading to
// EOF, and mismatches return an error; callers allocating from the advertised
// size must impose their own limit. Missing keys return ErrNotFound,
// regardless of whether descendant keys exist.
func (f *Files) Read(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	validatedKey, err := Key(key)
	if err != nil {
		return nil, 0, err
	}
	content, size, err := f.backend.Get(ctx, validatedKey)
	if err != nil {
		// Normalize absence so callers do not need backend-specific checks.
		if errors.Is(err, fs.ErrNotExist) {
			return nil, 0, fmt.Errorf("key %s: %w", key, ErrNotFound)
		}
		return nil, 0, err
	}
	return &sizedReader{source: content, key: key, size: size}, size, nil
}

// Delete removes only the named key and succeeds if it is absent. It does not
// remove descendants; callers composing recursive deletion must handle writes
// concurrent with their listing.
//
// Failure does not imply the object remains. Disk removes data before its index
// entry to avoid unlisted orphan data; an index failure can leave a stale listing
// that retrying Delete repairs. S3 may complete deletion before a response fails.
func (f *Files) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	validatedKey, err := Key(key)
	if err != nil {
		return err
	}
	return f.backend.Delete(ctx, validatedKey)
}

// List returns sorted valid keys equal to prefix or below prefix followed by a
// slash: element/tea includes element/tea/leaves but not element/teapot. Prefix
// must itself be a valid nonempty key. Rejecting an empty prefix prevents a
// caller's malformed address from listing, and potentially deleting, the whole
// store. Invalid backend object names are excluded from results.
func (f *Files) List(ctx context.Context, prefix string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, err := Key(prefix); err != nil {
		return nil, err
	}
	keys, err := f.backend.Keys(ctx, prefix)
	if err != nil {
		return nil, err
	}
	// S3 lists textual prefixes, so filter at slash boundaries and validate
	// returned keys before callers use them in further operations.
	found := keys[:0]
	for _, key := range keys {
		if _, err := Key(key); err != nil {
			continue
		}
		if key != prefix && !strings.HasPrefix(key, prefix+"/") {
			continue
		}
		found = append(found, key)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return found, nil
}

// errShortContent identifies short input before backend-specific errors obscure the
// cause. Write renders it consistently for disk and S3.
var errShortContent = errors.New("content is shorter than the declared size")

// boundedReader limits writes to the declared size and reports short input.
type boundedReader struct {
	// Check cancellation between reads, including repeated (0, nil) results.
	// This cannot interrupt a source blocked inside Read.
	ctx    context.Context
	source io.Reader
	size   int64
	read   int64
}

func (c *boundedReader) Read(buffer []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	if c.size == -1 {
		read, err := c.source.Read(buffer)
		c.read += int64(read)
		return read, err
	}
	if c.read >= c.size {
		return 0, io.EOF
	}
	if left := c.size - c.read; int64(len(buffer)) > left {
		buffer = buffer[:left]
	}
	read, err := c.source.Read(buffer)
	c.read += int64(read)
	if errors.Is(err, io.EOF) && c.read < c.size {
		return read, errShortContent
	}
	return read, err
}

// sizedReader checks transferred bytes against the advertised size at EOF and
// reports mismatches consistently across backends. Other read errors remain
// wrapped so callers can distinguish cancellation from backend failure.
type sizedReader struct {
	source io.ReadCloser
	key    string
	size   int64
	read   int64
}

func (w *sizedReader) Read(buffer []byte) (int, error) {
	read, err := w.source.Read(buffer)
	w.read += int64(read)
	switch {
	case err == nil:
		return read, nil
	case errors.Is(err, io.EOF) && w.read == w.size:
		return read, io.EOF
	case errors.Is(err, io.EOF):
		return read, fmt.Errorf("key %s: expected %d bytes, received %d", w.key, w.size, w.read)
	default:
		return read, fmt.Errorf("key %s: expected %d bytes, received %d: %w", w.key, w.size, w.read, err)
	}
}

func (w *sizedReader) Close() error { return w.source.Close() }
