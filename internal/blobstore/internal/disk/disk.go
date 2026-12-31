// Package disk stores each key in a flat file named by its SHA-256 hash. Keys
// never become filesystem paths, and parent and descendant keys can coexist.
// A separate Bolt database indexes keys for listings; reads open hashes directly.
//
// Writes index keys before publishing data, so every published file remains
// discoverable after a crash. Interrupted writes or deletes can leave a stale
// index entry; deleting that key is safe. Temporary uploads are removed on Open.
//
// Open creates the files subdirectory. Later writes do not recreate a missing
// directory, so storage loss is reported. Context parameters match the bucket
// interface; this backend does not cancel filesystem calls itself.
package disk

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"go.etcd.io/bbolt"
)

const (
	// fileMode restricts stored artifacts and logs to the server's owner.
	// Executable permissions belong inside artifact archives, not on store files.
	fileMode = 0o600

	// directoryMode permits only the server's owner to traverse the files directory.
	directoryMode = 0o700

	// filesDirectory separates objects from the key index and other root files.
	filesDirectory = "files"

	// indexFilename stores listing keys beside the objects, never as an object.
	indexFilename = "listing.db"

	// defaultWait bounds startup when another process holds the index lock,
	// while allowing a stopping server time to release it. Five seconds is the
	// application default, not a guarantee about shutdown time.
	defaultWait = 5 * time.Second
)

// keysBucket isolates the listing index from any other Bolt data.
var keysBucket = []byte("keys")

// Store provides concurrent access to a local object directory and key index.
type Store struct {
	// directory is the configured root; objects contains its object files.
	// Neither path is exposed in runtime errors.
	directory, objects string

	// keys indexes object keys for listings and publication bookkeeping.
	keys *bbolt.DB

	// commitMu serializes publication/deletion with index updates so racing
	// writes and deletes cannot leave stale entries. Content transfer is outside it.
	commitMu sync.RWMutex
}

// Open requires an existing root directory, creates its object directory, and
// opens the key index. A zero waiting duration uses defaultWait because Bolt
// interprets zero as waiting indefinitely, not an immediate lock attempt.
func Open(path string, wait time.Duration) (*Store, error) {
	if path == "" {
		return nil, errors.New("field path: storage directory is required")
	}
	if wait < 0 {
		return nil, fmt.Errorf("field wait: index lock timeout must be nonnegative, got %s", wait)
	}
	if wait == 0 {
		wait = defaultWait
	}
	store := &Store{directory: path, objects: filepath.Join(path, filesDirectory)}
	if err := store.checkFolder(); err != nil {
		return nil, fmt.Errorf("opening store at %s: %w", path, err)
	}
	if err := store.prepareDirectory(); err != nil {
		return nil, fmt.Errorf("opening store at %s: %w", path, storeRefusal(err))
	}
	// Apply permissions after creation so a restrictive umask cannot remove
	// owner access needed for subsequent writes and index reopening.
	if err := os.Chmod(store.objects, directoryMode); err != nil {
		return nil, fmt.Errorf("opening store at %s: %w", path, storeRefusal(err))
	}
	keys, err := bbolt.Open(filepath.Join(path, indexFilename), fileMode, &bbolt.Options{Timeout: wait})
	if err != nil {
		return nil, fmt.Errorf("opening storage index at %s: %w", path, storeRefusal(err))
	}
	if err := os.Chmod(filepath.Join(path, indexFilename), fileMode); err != nil {
		keys.Close()
		return nil, fmt.Errorf("opening storage index at %s: %w", path, storeRefusal(err))
	}
	if err := keys.Update(func(tx *bbolt.Tx) error {
		_, err := tx.CreateBucketIfNotExists(keysBucket)
		return err
	}); err != nil {
		keys.Close()
		return nil, fmt.Errorf("opening storage index at %s: %w", path, storeRefusal(err))
	}
	store.keys = keys
	if err := store.removeTemporaryFiles(); err != nil {
		keys.Close()
		return nil, fmt.Errorf("cleaning interrupted storage uploads: %w", storeRefusal(err))
	}
	return store, nil
}

// prepareDirectory creates the object directory of a new store. It refuses a
// store restored without its index or without its objects: file names alone
// cannot give the keys back.
func (s *Store) prepareDirectory() error {
	index, err := os.Stat(filepath.Join(s.directory, indexFilename))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	indexed := err == nil && index.Size() > 0
	objects, err := os.Open(s.objects)
	if errors.Is(err, fs.ErrNotExist) && !indexed {
		return os.Mkdir(s.objects, directoryMode)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return errors.New("listing.db has no files directory beside it")
	}
	if err != nil {
		return err
	}
	defer objects.Close()
	if indexed {
		return nil
	}
	if _, err := objects.Readdirnames(1); err == nil {
		return errors.New("the files directory has objects but no listing.db beside it")
	} else if !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

// Close closes the key index and releases its process lock.
func (s *Store) Close() error {
	return storeRefusal(s.keys.Close())
}

// CheckHealth checks the root, object directory, and index without exposing
// filesystem paths on the public health endpoint.
func (s *Store) CheckHealth(context.Context) error {
	if err := s.checkFolder(); err != nil {
		return fmt.Errorf("the store: %w", err)
	}
	// The root alone can survive loss of the object directory or index access.
	if info, err := os.Stat(s.objects); err != nil {
		return fmt.Errorf("the store: %w", storeRefusal(err))
	} else if !info.IsDir() {
		return errors.New("store: object directory was replaced by a file")
	}
	if err := s.keys.View(func(*bbolt.Tx) error { return nil }); err != nil {
		return fmt.Errorf("store: %w", hiddenRefusal{message: "cannot read key index", cause: err})
	}
	return nil
}

// checkFolder verifies that the configured storage directory still exists.
func (s *Store) checkFolder() error {
	info, err := os.Stat(s.directory)
	if err != nil {
		return storeRefusal(err)
	}
	if !info.IsDir() {
		return errors.New("storage path must be a directory, got a file")
	}
	return nil
}

// Put durably replaces a key with size bytes and records it in the index.
// Short input leaves the existing key unchanged; excess input is ignored.
// Size -1 streams until EOF.
func (s *Store) Put(_ context.Context, key string, content io.Reader, size int64) error {
	temporary, err := os.CreateTemp(s.objects, ".upload-")
	if err != nil {
		return fmt.Errorf("writing %s: %w", key, storeRefusal(err))
	}
	// Remove an unpublished temporary file on any return path.
	defer os.Remove(temporary.Name())
	defer temporary.Close()

	if size == -1 {
		_, err = io.Copy(temporary, content)
	} else {
		_, err = io.CopyN(temporary, content, size)
	}
	if err != nil {
		return fmt.Errorf("writing %s: %w", key, storeRefusal(err))
	}
	if err := temporary.Chmod(fileMode); err != nil {
		return fmt.Errorf("writing %s: %w", key, storeRefusal(err))
	}
	// Sync complete bytes before publication.
	if err := temporary.Sync(); err != nil {
		return fmt.Errorf("writing %s: %w", key, storeRefusal(err))
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("writing %s: %w", key, storeRefusal(err))
	}
	if err := s.placeFile(key, temporary.Name()); err != nil {
		return fmt.Errorf("writing %s: %w", key, storeRefusal(err))
	}
	return nil
}

// placeFile serializes file publication and its index update against deletion.
func (s *Store) placeFile(key, from string) error {
	s.commitMu.Lock()
	defer s.commitMu.Unlock()
	wasIndexed, err := s.hasKey(key)
	if err != nil {
		return err
	}
	if !wasIndexed {
		if err := s.putKey(key); err != nil {
			return err
		}
	}
	if err := os.Rename(from, s.pathOf(key)); err != nil {
		if !wasIndexed {
			_ = s.removeKey(key)
		}
		return err
	}
	return s.syncFolder()
}

// syncFolder persists renames and unlinks. Syncing file contents does not persist
// directory entries; the flat object layout requires only this one directory sync.
func (s *Store) syncFolder() error {
	folder, err := os.Open(s.objects)
	if err != nil {
		return err
	}
	defer folder.Close()
	return folder.Sync()
}

// Move publishes to with the bytes already stored at from, by renaming the
// hashed file rather than copying its content, then removes from's index
// entry. It follows placeFile's index-before-publish ordering: to is indexed
// before the rename, so a crash between indexing and the rename at worst
// leaves a stale to entry pointing at an absent file, the same safe-to-delete
// condition Put already produces for an interrupted write. from's index entry
// is removed only after the rename and folder sync durably publish to; a
// crash before that removal at worst leaves a stale from entry, which Delete
// repairs. A move to the same key only checks that the object exists.
func (s *Store) Move(ctx context.Context, from, to string) error {
	s.commitMu.Lock()
	defer s.commitMu.Unlock()
	if from == to {
		_, _, err := s.Stat(ctx, from)
		return err
	}
	wasIndexed, err := s.hasKey(to)
	if err != nil {
		return fmt.Errorf("moving %s to %s: %w", from, to, err)
	}
	if !wasIndexed {
		if err := s.putKey(to); err != nil {
			return fmt.Errorf("moving %s to %s: %w", from, to, err)
		}
	}
	if err := os.Rename(s.pathOf(from), s.pathOf(to)); err != nil {
		if !wasIndexed {
			_ = s.removeKey(to)
		}
		return fmt.Errorf("moving %s to %s: %w", from, to, storeRefusal(err))
	}
	if err := s.syncFolder(); err != nil {
		return fmt.Errorf("moving %s to %s: %w", from, to, storeRefusal(err))
	}
	if err := s.removeKey(from); err != nil {
		return fmt.Errorf("moving %s to %s: %w", from, to, err)
	}
	return nil
}

// Get opens the hashed filename directly and returns its size. The caller must
// close the reader. Absent objects return an error matching fs.ErrNotExist.
func (s *Store) Get(_ context.Context, key string) (io.ReadCloser, int64, error) {
	file, size, err := s.open(key)
	if err != nil {
		return nil, 0, err
	}
	return hidingReader{file}, size, nil
}

func (s *Store) open(key string) (*os.File, int64, error) {
	// A modified store directory may contain a FIFO or symlink. Nonblocking
	// open avoids waiting on a FIFO; no-follow prevents reading a symlink target
	// that was never stored here.
	file, err := os.OpenFile(s.pathOf(key), os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if errors.Is(err, syscall.ELOOP) {
		// Symlink targets do not count as stored objects.
		return nil, 0, fmt.Errorf("reading %s: %w", key, fs.ErrNotExist)
	}
	if err != nil {
		return nil, 0, fmt.Errorf("reading %s: %w", key, storeRefusal(err))
	}
	// Stat the open descriptor so a concurrent rename cannot pair old content
	// with the replacement file's size.
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, 0, fmt.Errorf("reading %s: %w", key, storeRefusal(err))
	}
	// Only regular files represent objects.
	if !info.Mode().IsRegular() {
		file.Close()
		return nil, 0, fmt.Errorf("reading %s: %w", key, fs.ErrNotExist)
	}
	return file, info.Size(), nil
}

func (s *Store) GetRange(ctx context.Context, key string, offset, length int64) (io.ReadCloser, int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	file, size, err := s.open(key)
	if err != nil {
		return nil, 0, err
	}
	if offset < 0 || offset > size || length < -1 {
		file.Close()
		return nil, 0, fmt.Errorf("reading %s: invalid range", key)
	}
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		file.Close()
		return nil, 0, fmt.Errorf("reading %s: %w", key, storeRefusal(err))
	}
	selected := size - offset
	if length >= 0 {
		selected = min(selected, length)
	}
	return hidingReader{sectionReader{Reader: io.LimitReader(file, selected), Closer: file}}, selected, nil
}

type sectionReader struct {
	io.Reader
	io.Closer
}

// hidingReader removes filesystem paths from errors returned after Get succeeds.
type hidingReader struct{ io.ReadCloser }

func (s hidingReader) Read(buffer []byte) (int, error) {
	read, err := s.ReadCloser.Read(buffer)
	return read, storeRefusal(err)
}

func (s hidingReader) Close() error { return storeRefusal(s.ReadCloser.Close()) }

// Delete removes data before its index entry and succeeds for absent objects.
// A crash may leave a stale listing, repairable by retry, but must not leave
// unlisted readable data that the hashed filename cannot identify.
func (s *Store) Delete(_ context.Context, key string) error {
	s.commitMu.Lock()
	defer s.commitMu.Unlock()
	if err := os.Remove(s.pathOf(key)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("deleting %s: %w", key, storeRefusal(err))
	}
	// Persist the unlink before Bolt's durable commit; otherwise power loss
	// could restore the file after its index entry was permanently removed.
	if err := s.syncFolder(); err != nil {
		return fmt.Errorf("deleting %s: %w", key, storeRefusal(err))
	}
	if err := s.removeKey(key); err != nil {
		// Data is already gone; the remaining stale entry is removed by a retry.
		return fmt.Errorf("deleting %s: %w", key, err)
	}
	return nil
}

// Keys returns the requested key and slash-delimited descendants, sorted.
// Two seeks avoid scanning unrelated names: prefix+"-" sorts between prefix
// and prefix+"/", so the matching objects are not one contiguous prefix range.
func (s *Store) Keys(ctx context.Context, prefix string) ([]string, error) {
	s.commitMu.RLock()
	defer s.commitMu.RUnlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	found := []string{}
	err := s.keys.View(func(tx *bbolt.Tx) error {
		cursor := tx.Bucket(keysBucket).Cursor()
		if key, _ := cursor.Seek([]byte(prefix)); string(key) == prefix {
			found = append(found, prefix)
		}
		descendantPrefix := prefix + "/"
		for key, _ := cursor.Seek([]byte(descendantPrefix)); key != nil; key, _ = cursor.Next() {
			if !strings.HasPrefix(string(key), descendantPrefix) {
				return nil
			}
			found = append(found, string(key))
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("listing prefix %s: %w", prefix, hiddenRefusal{message: "cannot read key index", cause: err})
	}
	return found, nil
}

// pathOf hashes a key into a fixed-length filename within the object directory.
// Untrusted key text never becomes part of the filesystem path.
func (s *Store) pathOf(key string) string {
	digest := sha256.Sum256([]byte(key))
	// Retain the full digest to avoid introducing a truncated-hash collision budget.
	return filepath.Join(s.objects, hex.EncodeToString(digest[:]))
}

// hiddenRefusal hides Bolt errors that embed filesystem paths in plain text,
// such as "file resize error: %s". It preserves errors.Is checks without Unwrap,
// which would allow callers to recover and print the original sensitive message.
type hiddenRefusal struct {
	message string
	cause   error
}

func (s hiddenRefusal) Error() string { return s.message }

func (s hiddenRefusal) Is(target error) bool { return errors.Is(s.cause, target) }

// putKey inserts an index entry and sanitizes any Bolt error.
func (s *Store) putKey(key string) error {
	if err := s.keys.Update(func(tx *bbolt.Tx) error {
		return tx.Bucket(keysBucket).Put([]byte(key), nil)
	}); err != nil {
		return hiddenRefusal{message: "cannot update key index", cause: err}
	}
	return nil
}

// removeKey deletes an index entry.
func (s *Store) removeKey(key string) error {
	if err := s.keys.Update(func(tx *bbolt.Tx) error {
		return tx.Bucket(keysBucket).Delete([]byte(key))
	}); err != nil {
		return hiddenRefusal{message: "cannot update key index", cause: err}
	}
	return nil
}

// hasKey distinguishes absence from an index failure. Publication cleanup uses
// the result to decide whether removing a file would destroy an existing object.
func (s *Store) hasKey(key string) (bool, error) {
	exists := false
	if err := s.keys.View(func(tx *bbolt.Tx) error {
		// Index values are empty; use cursor equality rather than value presence.
		found, _ := tx.Bucket(keysBucket).Cursor().Seek([]byte(key))
		exists = string(found) == key
		return nil
	}); err != nil {
		return false, hiddenRefusal{message: "cannot read key index", cause: err}
	}
	return exists, nil
}

// storeRefusal removes path-bearing wrappers while preserving the underlying
// cause for errors.Is, including fs.ErrNotExist.
func storeRefusal(err error) error {
	var pathError *fs.PathError
	if errors.As(err, &pathError) {
		return pathError.Err
	}
	var linkError *os.LinkError
	if errors.As(err, &linkError) {
		return linkError.Err
	}
	return err
}
