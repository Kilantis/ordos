//go:build integration

package blobstore_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"go.etcd.io/bbolt"

	"code.kilantis.com/ordos/internal/blobstore"
)

// Configure the test region explicitly to avoid a separate region-discovery request.
const (
	theBucket = "ordos-tests"
	theRegion = "us-east-1"

	// Distinctive credentials avoid false positives when checking error redaction:
	// ordinary words such as "who" could also occur in harmless error messages.
	theKey    = "AKIAWHOEVERASKED"
	theSecret = "wJalrXUtnFEMIproofOfIt"
)

// testStore pairs a backend with sensitive location and credential strings that
// must not appear in runtime errors.
type testStore struct {
	name            string
	store           *blobstore.Store
	sensitiveValues []string
}

// stores opens one empty instance of each backend for the test.
func stores(t *testing.T) []testStore {
	t.Helper()
	folder := t.TempDir()
	onDisk, err := blobstore.OnDisk(blobstore.Disk{Path: folder})
	if err != nil {
		t.Fatalf("opening store in %s: %v", folder, err)
	}
	// Release the disk index descriptor and lock after each test.
	t.Cleanup(func() { onDisk.Close() })

	_, server := newTestBucket(theBucket)
	t.Cleanup(server.Close)
	inBucket, err := blobstore.InBucket(t.Context(), blobstore.S3{
		Endpoint: server.URL, Bucket: theBucket, Region: theRegion,
		AccessKey: theKey, SecretKey: theSecret,
	})
	if err != nil {
		t.Fatalf("opening bucket at %s: %v", server.URL, err)
	}
	return []testStore{
		{name: "disk", store: onDisk, sensitiveValues: []string{folder}},
		// Transport errors can expose the host without its URL scheme.
		{name: "bucket", store: inBucket, sensitiveValues: []string{
			server.URL, strings.TrimPrefix(server.URL, "http://"), theBucket, theKey, theSecret,
		}},
	}
}

// writeObject stores test content and requires success.
func writeObject(t *testing.T, files *blobstore.Files, key, content string) {
	t.Helper()
	if err := files.Write(t.Context(), key, strings.NewReader(content), int64(len(content))); err != nil {
		t.Fatalf("writing %s: %v, want it stored", key, err)
	}
}

// readObject reads and size-checks an object, distinguishing absence from failure.
func readObject(t *testing.T, files *blobstore.Files, key string) (string, bool) {
	t.Helper()
	reader, size, err := files.Read(t.Context(), key)
	if errors.Is(err, blobstore.ErrNotFound) {
		return "", false
	}
	if err != nil {
		t.Fatalf("opening %s: %v", key, err)
	}
	defer reader.Close()
	content, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("reading %s: %v", key, err)
	}
	if int64(len(content)) != size {
		t.Errorf("%s: content length = %d, advertised size = %d", key, len(content), size)
	}
	return string(content), true
}

// Rewriting a key replaces its content; the API exposes no prior versions.
func TestFiles_WriteReplacesContent(t *testing.T) {
	for _, backend := range stores(t) {
		t.Run(backend.name, func(t *testing.T) {
			files := backend.store.Files()
			writeObject(t, files, "element/tea/steep", "boil")
			if content, there := readObject(t, files, "element/tea/steep"); !there || content != "boil" {
				t.Errorf("content = %q, exists = %v, want %q and true", content, there, "boil")
			}

			writeObject(t, files, "element/tea/steep", "brew")
			if content, there := readObject(t, files, "element/tea/steep"); !there || content != "brew" {
				t.Errorf("content = %q, exists = %v, want %q and true", content, there, "brew")
			}
		})
	}
}

// Delete is idempotent and affects only the exact key, preserving descendants
// and similarly named objects. A parent need not have an object of its own.
func TestFiles_DeleteAffectsOnlyExactKey(t *testing.T) {
	for _, backend := range stores(t) {
		t.Run(backend.name, func(t *testing.T) {
			files := backend.store.Files()
			writeObject(t, files, "run/kettle/report", "one")
			writeObject(t, files, "run/kettle/reports", "beside")
			writeObject(t, files, "run/kettle/deep/three", "beneath")

			if err := files.Delete(t.Context(), "run/kettle/report"); err != nil {
				t.Fatalf("deleting report: %v", err)
			}
			if _, there := readObject(t, files, "run/kettle/report"); there {
				t.Error("run/kettle/report still exists after deletion")
			}

			for _, key := range []string{"run/kettle/deep", "run/kettle/report", "run/kettle/nothing"} {
				if err := files.Delete(t.Context(), key); err != nil {
					t.Errorf("deleting absent key %s: %v", key, err)
				}
			}
			for _, test := range []struct{ key, want string }{
				{"run/kettle/reports", "beside"},
				{"run/kettle/deep/three", "beneath"},
			} {
				if content, there := readObject(t, files, test.key); !there || content != test.want {
					t.Errorf("key %s: content %q, exists %v; want %q", test.key, content, there, test.want)
				}
			}
		})
	}
}

// Slash boundaries prevent recursive-deletion callers from selecting another
// element merely because its name starts with the same text.
func TestFiles_ListUsesSortedSlashBoundaries(t *testing.T) {
	for _, backend := range stores(t) {
		t.Run(backend.name, func(t *testing.T) {
			files := backend.store.Files()
			for _, key := range []string{
				"element/tea/b",
				"element/tea/a",
				"element/tea",
				"element/teapot/c",
				"element/teapot",
			} {
				writeObject(t, files, key, "payload")
			}

			for _, test := range []struct {
				prefix string
				want   []string
			}{
				{"element/tea", []string{"element/tea", "element/tea/a", "element/tea/b"}},
				{"element/teapot", []string{"element/teapot", "element/teapot/c"}},
				{"element/tea/a", []string{"element/tea/a"}},
				{"element", []string{"element/tea", "element/tea/a", "element/tea/b", "element/teapot", "element/teapot/c"}},
				{"element/nothing", []string{}},
			} {
				got, err := files.List(t.Context(), test.prefix)
				if err != nil {
					t.Fatalf("listing prefix %q: %v", test.prefix, err)
				}
				if !slices.Equal(got, test.want) {
					t.Errorf("listing prefix %q: got %v, want %v", test.prefix, got, test.want)
				}
			}
		})
	}
}

// Disk keeps one flat file per key and removes failed-upload temporary files.
// TestDurability_ExplicitModesOverrideUmask separately checks file permissions.
func TestFiles_DiskUsesFlatFilesAndCleansFailedUploads(t *testing.T) {
	folder := t.TempDir()
	store, err := blobstore.OnDisk(blobstore.Disk{Path: folder})
	if err != nil {
		t.Fatalf("opening the store in %s: %v", folder, err)
	}
	t.Cleanup(func() { store.Close() })
	files := store.Files()
	writeObject(t, files, "run/kettle/deep/report", "payload")

	// Key components must not become filesystem directories.
	if objectFiles, folders := inventoryStoreFiles(t, folder); len(objectFiles) != 1 || len(folders) != 1 {
		t.Errorf("files %v, directories %v; want one of each", objectFiles, folders)
	}

	if err := files.Delete(t.Context(), "run/kettle/deep/report"); err != nil {
		t.Fatalf("deleting report: %v", err)
	}
	if objectFiles, _ := inventoryStoreFiles(t, folder); len(objectFiles) != 0 {
		t.Errorf("files after deletion: got %v, want none", objectFiles)
	}

	stopping, size := io.MultiReader(strings.NewReader("half"), failingReader{}), int64(21)
	if err := files.Write(t.Context(), "run/kettle/report", stopping, size); err == nil {
		t.Fatal("write succeeded despite input reader failure")
	}
	if objectFiles, _ := inventoryStoreFiles(t, folder); len(objectFiles) != 0 {
		t.Errorf("files after failed write: got %v, want none", objectFiles)
	}

	writeObject(t, files, "run/kettle/report", "payload")
	if objectFiles, _ := inventoryStoreFiles(t, folder); len(objectFiles) != 1 {
		t.Errorf("files after successful retry: got %v, want one", objectFiles)
	}
}

// inventoryStoreFiles lists files and directories beneath the store, excluding
// database files. Walking the whole root catches temporary-file residue without
// tying the test to the backend's chosen object subdirectory.
func inventoryStoreFiles(t *testing.T, folder string) (files, folders []string) {
	t.Helper()
	err := filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relativePath, err := filepath.Rel(folder, path)
		switch {
		case err != nil:
			return err
		case relativePath == "." || strings.HasSuffix(relativePath, ".db"):
		case entry.IsDir():
			folders = append(folders, relativePath)
		default:
			files = append(files, relativePath)
		}
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("walking %s: %v", folder, err)
	}
	return files, folders
}

// Empty prefixes must not select the whole store, which a caller-composed
// recursive deletion could then erase after a malformed address was built.
func TestFiles_ListRejectsEmptyPrefix(t *testing.T) {
	for _, backend := range stores(t) {
		t.Run(backend.name, func(t *testing.T) {
			files := backend.store.Files()
			writeObject(t, files, "element/tea/a", "payload")

			// Key tests cover other invalid syntax; this case checks the whole-store
			// selection that would result from accepting an empty prefix.
			if got, err := files.List(t.Context(), ""); err == nil {
				t.Errorf("List with empty prefix = %v, want validation error", got)
			}
			if got, err := files.List(t.Context(), "element"); err != nil || len(got) != 1 {
				t.Errorf("List(element) = %v, %v; want one key", got, err)
			}
		})
	}
}

// Input-reader failures preserve prior content and their original cause. They
// must not be misreported as clean EOF before the declared size.
func TestFiles_InputFailurePreservesContentAndCause(t *testing.T) {
	for _, backend := range stores(t) {
		t.Run(backend.name, func(t *testing.T) {
			files := backend.store.Files()
			writeObject(t, files, "run/kettle/report", "original content")

			stopping, size := io.MultiReader(strings.NewReader("half"), failingReader{}), int64(20)
			err := files.Write(t.Context(), "run/kettle/report", stopping, size)
			if err == nil {
				t.Fatal("write succeeded despite input reader failure")
			}
			// Preserve the input error instead of blaming the store for a short body.
			if !errors.Is(err, errInputFailure) {
				t.Errorf("write error %q does not preserve input failure", err)
			}
			if strings.Contains(err.Error(), "expected") {
				t.Errorf("input error reported as size mismatch: %q", err)
			}
			if content, there := readObject(t, files, "run/kettle/report"); !there || content != "original content" {
				t.Errorf("content after input failure = %q, exists = %v, want %q and true", content, there, "original content")
			}
		})
	}
}

// Concurrent replacement may choose either writer but must never mix their bytes.
func TestFiles_ConcurrentWritesRemainAtomic(t *testing.T) {
	for _, backend := range stores(t) {
		t.Run(backend.name, func(t *testing.T) {
			files := backend.store.Files()
			first, second := strings.Repeat("first\n", 1<<14), strings.Repeat("second\n", 1<<14)

			done := make(chan error, 2)
			for _, content := range []string{first, second} {
				go func() {
					done <- files.Write(t.Context(), "element/tea/cache", strings.NewReader(content), int64(len(content)))
				}()
			}
			for range 2 {
				if err := <-done; err != nil {
					t.Fatalf("concurrent artifact write: %v", err)
				}
			}

			content, there := readObject(t, files, "element/tea/cache")
			if !there {
				t.Fatal("artifact missing after concurrent writes")
			}
			if content != first && content != second {
				t.Errorf("artifact contains %d bytes matching neither complete write", len(content))
			}
		})
	}
}

// Large known-size uploads must keep individual read requests bounded.
// This checks request sizes, not the total memory retained by the backend.
func TestFiles_LargeContentUsesBoundedReads(t *testing.T) {
	for _, backend := range stores(t) {
		t.Run(backend.name, func(t *testing.T) {
			files := backend.store.Files()
			// Exercise a size that would otherwise enable client multipart buffering.
			input := &measuredReader{size: 32 << 20}

			if err := files.Write(t.Context(), "element/tea/large", input, input.size); err != nil {
				t.Fatalf("storing %d bytes: %v", input.size, err)
			}

			if input.maxRead > 1<<20 {
				t.Errorf("largest read = %d bytes, want at most 1 MiB", input.maxRead)
			}
			bytes, _, err := files.Read(t.Context(), "element/tea/large")
			if err != nil {
				t.Fatalf("reading it back: %v", err)
			}
			defer bytes.Close()
			read, err := io.Copy(io.Discard, bytes)
			if err != nil || read != input.size {
				t.Errorf("read %d bytes (%v), want %d", read, err, input.size)
			}
		})
	}
}

// measuredReader supplies size bytes and records the largest read request.
type measuredReader struct {
	size, offset, maxRead int64
}

func (c *measuredReader) Read(buffer []byte) (int, error) {
	if c.offset >= c.size {
		return 0, io.EOF
	}
	read := int64(len(buffer))
	if left := c.size - c.offset; read > left {
		read = left
	}
	c.offset += read
	c.maxRead = max(c.maxRead, read)
	return int(read), nil
}

// Short input must preserve prior content and report the same size mismatch
// across backends, rather than a misleading S3 transport error.
func TestFiles_ShortInputHasConsistentError(t *testing.T) {
	const wantError = "key run/kettle/short: expected 400 bytes, received 4"
	for _, backend := range stores(t) {
		t.Run(backend.name, func(t *testing.T) {
			files := backend.store.Files()
			writeObject(t, files, "run/kettle/short", "original content")

			short, size := strings.NewReader("four"), int64(400)
			err := files.Write(t.Context(), "run/kettle/short", short, size)
			if err == nil {
				t.Fatal("write accepted input shorter than declared size")
			}
			if err.Error() != wantError {
				t.Errorf("error = %q, want %q", err, wantError)
			}
			if content, there := readObject(t, files, "run/kettle/short"); !there || content != "original content" {
				t.Errorf("content after short upload = %q, exists = %v, want %q and true", content, there, "original content")
			}
		})
	}
}

// Both backends must store only the declared byte count.
func TestFiles_TruncatesExcessInput(t *testing.T) {
	for _, backend := range stores(t) {
		t.Run(backend.name, func(t *testing.T) {
			files := backend.store.Files()
			long, size := strings.NewReader("far more than four"), int64(4)
			if err := files.Write(t.Context(), "run/kettle/long", long, size); err != nil {
				t.Fatalf("writing input longer than declared size: %v", err)
			}
			if content, there := readObject(t, files, "run/kettle/long"); !there || content != "far " {
				t.Errorf("content = %q, exists = %v, want %q and true", content, there, "far ")
			}
		})
	}
}

// io.Reader may return final bytes with an error. Once the declared byte count
// arrives, both backends accept that complete content consistently.
func TestFiles_AcceptsErrorAlongsideFinalBytes(t *testing.T) {
	const content = "job output"
	for _, backend := range stores(t) {
		t.Run(backend.name, func(t *testing.T) {
			files := backend.store.Files()
			input := &finalErrorReader{bytes: []byte(content)}

			if err := files.Write(t.Context(), "run/kettle/report", input, int64(len(content))); err != nil {
				t.Fatalf("complete content with final read error: %v, want successful write", err)
			}
			if got, there := readObject(t, files, "run/kettle/report"); !there || got != content {
				t.Errorf("content = %q, exists = %v, want %q and true", got, there, content)
			}
		})
	}
}

// Only -1 denotes an unknown size; smaller values must fail before publication.
func TestFiles_RejectsInvalidSize(t *testing.T) {
	const wantError = "key run/kettle/invalid: size must be nonnegative or -1 for a stream, got -2"
	for _, backend := range stores(t) {
		t.Run(backend.name, func(t *testing.T) {
			files := backend.store.Files()
			content, size := strings.NewReader("four"), int64(-2)
			err := files.Write(t.Context(), "run/kettle/invalid", content, size)
			if err == nil {
				t.Fatal("write accepted invalid content size")
			}
			if err.Error() != wantError {
				t.Errorf("error = %q, want %q", err, wantError)
			}
			if _, there := readObject(t, files, "run/kettle/invalid"); there {
				t.Error("artifact exists after rejected invalid-size upload")
			}
		})
	}
}

// Advertised size remains unverified until EOF. A shorter transfer must fail
// with its actual count instead of appearing to be the complete artifact.
func TestFiles_RejectsAdvertisedSizeMismatch(t *testing.T) {
	backend, server := newTestBucket(theBucket)
	t.Cleanup(server.Close)
	store, err := blobstore.InBucket(t.Context(), blobstore.S3{
		Endpoint: server.URL, Bucket: theBucket, Region: theRegion,
		AccessKey: theKey, SecretKey: theSecret,
	})
	if err != nil {
		t.Fatalf("opening store at %s: %v", server.URL, err)
	}
	files := store.Files()
	writeObject(t, files, "element/tea/report", "job output")

	const announced = 1 << 62
	backend.mu.Lock()
	backend.contentLength = announced
	backend.mu.Unlock()

	bytes, size, err := files.Read(t.Context(), "element/tea/report")
	if err != nil {
		t.Fatalf("opening artifact reader: %v", err)
	}
	defer bytes.Close()
	if size != announced {
		t.Errorf("reported size = %d, want advertised size %d", size, int64(announced))
	}

	read, err := io.Copy(io.Discard, bytes)
	if err == nil {
		t.Fatalf("reading truncated artifact returned no error: advertised %d bytes, received %d", int64(announced), read)
	}
	wantPrefix := fmt.Sprintf("key element/tea/report: expected %d bytes, received %d", int64(announced), read)
	if !strings.HasPrefix(err.Error(), wantPrefix) {
		t.Errorf("error = %q, want prefix %q", err, wantPrefix)
	}
}

// A nil reader is a caller error, not an intentional empty object. Check the
// complete diagnostic and ensure prior data survives.
func TestFiles_RejectsNilContent(t *testing.T) {
	const wantError = "key element/tea/report: content reader is nil"
	for _, backend := range stores(t) {
		t.Run(backend.name, func(t *testing.T) {
			files := backend.store.Files()
			writeObject(t, files, "element/tea/report", "original content")

			err := files.Write(t.Context(), "element/tea/report", nil, 3)
			if err == nil {
				t.Fatal("write accepted nil content reader")
			}
			if err.Error() != wantError {
				t.Errorf("error = %q, want %q", err, wantError)
			}
			if content, there := readObject(t, files, "element/tea/report"); !there || content != "original content" {
				t.Errorf("content after nil-reader upload = %q, exists = %v, want %q and true", content, there, "original content")
			}
		})
	}
}

// Rename errors contain two filesystem paths, so sanitizing only PathError
// would leak the store location through LinkError.
func TestFiles_DiskRenameErrorHidesPaths(t *testing.T) {
	folder := t.TempDir()
	store, err := blobstore.OnDisk(blobstore.Disk{Path: folder})
	if err != nil {
		t.Fatalf("opening the store in %s: %v", folder, err)
	}
	t.Cleanup(func() { store.Close() })
	files := store.Files()
	const key = "element/tea/report"
	writeObject(t, files, key, "one")

	// Replace the destination with a directory to force rename failure.
	objectFiles, _ := inventoryStoreFiles(t, folder)
	if len(objectFiles) != 1 {
		t.Fatalf("object files: got %v, want one file", objectFiles)
	}
	objectPath := filepath.Join(folder, objectFiles[0])
	if err := os.Remove(objectPath); err != nil {
		t.Fatalf("removing object file %s: %v", objectPath, err)
	}
	if err := os.Mkdir(objectPath, 0o755); err != nil {
		t.Fatalf("making a folder at %s: %v", objectPath, err)
	}

	err = files.Write(t.Context(), key, strings.NewReader("two"), 3)
	if err == nil {
		t.Fatal("write with failed rename succeeded")
	}
	if !strings.Contains(err.Error(), key) {
		t.Errorf("write error %q omits key %s", err, key)
	}
	if strings.Contains(err.Error(), folder) {
		t.Errorf("error %q exposes storage directory", err)
	}
}

// Bolt may embed paths in plain-text errors. Replace its message while retaining
// errors.Is matching so callers can distinguish a closed index from other failures.
func TestFiles_DiskIndexErrorsHidePathsAndPreserveCause(t *testing.T) {
	folder := t.TempDir()
	store, err := blobstore.OnDisk(blobstore.Disk{Path: folder})
	if err != nil {
		t.Fatalf("opening the store in %s: %v", folder, err)
	}
	files := store.Files()
	writeObject(t, files, "element/tea/report", "one")

	// Closing the store provides a deterministic index failure for every operation.
	if err := store.Close(); err != nil {
		t.Fatalf("closing the store: %v", err)
	}

	for _, operation := range []struct {
		what string
		run  func() error
	}{
		{"writing", func() error {
			return files.Write(t.Context(), "element/tea/beside", strings.NewReader("two"), 3)
		}},
		{"deleting", func() error { return files.Delete(t.Context(), "element/tea/report") }},
		{"listing", func() error {
			_, err := files.List(t.Context(), "element/tea")
			return err
		}},
	} {
		err := operation.run()
		if err == nil {
			t.Errorf("%s with a closed index succeeded", operation.what)
			continue
		}
		if !strings.Contains(err.Error(), "key index") {
			t.Errorf("%s: got %q, want sanitized index error", operation.what, err)
		}
		if !errors.Is(err, bbolt.ErrDatabaseNotOpen) {
			t.Errorf("%s: got %q, want ErrDatabaseNotOpen cause", operation.what, err)
		}
		if strings.Contains(err.Error(), folder) {
			t.Errorf("%s: error %q exposes storage path", operation.what, err)
		}
	}
}

// A failed prior-existence lookup must stop publication. Treating lookup failure
// as absence could make cleanup delete an existing object's replacement.
func TestFiles_DiskClosedIndexPreservesExistingObject(t *testing.T) {
	folder := t.TempDir()
	store, err := blobstore.OnDisk(blobstore.Disk{Path: folder})
	if err != nil {
		t.Fatalf("opening the store in %s: %v", folder, err)
	}
	const key = "element/tea/report"
	writeObject(t, store.Files(), key, "original content")

	// Simulate shutdown closing the index before a job finishes uploading.
	files := store.Files()
	if err := store.Close(); err != nil {
		t.Fatalf("closing the store: %v", err)
	}
	if err := files.Write(t.Context(), key, strings.NewReader("replacement"), 11); err == nil {
		t.Fatal("write succeeded with a closed key index")
	}

	again, err := blobstore.OnDisk(blobstore.Disk{Path: folder})
	if err != nil {
		t.Fatalf("opening the store in %s again: %v", folder, err)
	}
	defer again.Close()
	named, err := again.Files().List(t.Context(), "element/tea")
	if err != nil {
		t.Fatalf("listing reopened store: %v", err)
	}
	if len(named) != 1 || named[0] != key {
		t.Errorf("indexed keys = %v, want existing key %s", named, key)
	}
	if content, there := readObject(t, again.Files(), key); !there || content != "original content" {
		t.Errorf("content after failed write = %q, exists = %v, want %q and true", content, there, "original content")
	}
}

// A failed directory sync leaves published bytes discoverable. The result is
// ambiguous, so both new and replacement bytes keep their durable index entry.
func TestFiles_DiskPublicationFailureRetainsIndexedBytes(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses the directory permission failure required by this test")
	}
	folder := t.TempDir()
	store, err := blobstore.OnDisk(blobstore.Disk{Path: folder})
	if err != nil {
		t.Fatalf("opening the store in %s: %v", folder, err)
	}
	defer store.Close()
	files := store.Files()
	const first, never = "element/tea/report", "element/tea/new-object"
	writeObject(t, files, first, "original content")

	// Write+execute permits creation and rename, but omitting read permission
	// makes opening the directory for fsync fail after rename.
	objectDirectory := filepath.Join(folder, "files")
	if err := os.Chmod(objectDirectory, 0o300); err != nil {
		t.Fatalf("removing directory read permission from %s: %v", objectDirectory, err)
	}
	t.Cleanup(func() { os.Chmod(objectDirectory, 0o700) })

	const second = "replacement"
	for _, test := range []struct{ name, key, wantContent string }{
		{"existing object", first, second},
		{"new object", never, second},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := files.Write(t.Context(), test.key, strings.NewReader(second), int64(len(second))); err == nil {
				t.Fatal("write succeeded despite directory sync failure")
			}
			content, there := readObject(t, files, test.key)
			if there != (test.wantContent != "") || content != test.wantContent {
				t.Errorf("%s: content %q, exists %v; want %q", test.name, content, there, test.wantContent)
			}
		})
	}

	// Restore directory reads and confirm both files remain indexed.
	if err := os.Chmod(objectDirectory, 0o700); err != nil {
		t.Fatalf("restoring directory permissions on %s: %v", objectDirectory, err)
	}
	if remainingFiles, _ := inventoryStoreFiles(t, folder); len(remainingFiles) != 2 {
		t.Errorf("object files = %v, want both objects", remainingFiles)
	}
	keys, err := files.List(t.Context(), "element/tea")
	if err != nil || len(keys) != 2 {
		t.Fatalf("indexed keys=%v err=%v", keys, err)
	}

}

// Unlink failure must leave the index untouched because data removal precedes
// index deletion. The object must remain both readable and listed.
func TestFiles_DiskUnlinkFailurePreservesObjectAndIndex(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses the unlink permission failure required by this test")
	}
	folder := t.TempDir()
	store, err := blobstore.OnDisk(blobstore.Disk{Path: folder})
	if err != nil {
		t.Fatalf("opening the store in %s: %v", folder, err)
	}
	t.Cleanup(func() { store.Close() })
	files := store.Files()
	const key = "element/tea/report"
	writeObject(t, files, key, "secret")

	// Remove directory write permission to prevent unlink.
	objectDirectory := filepath.Join(folder, "files")
	if err := os.Chmod(objectDirectory, 0o500); err != nil {
		t.Fatalf("removing directory write permission from %s: %v", objectDirectory, err)
	}
	t.Cleanup(func() { os.Chmod(objectDirectory, 0o700) })

	if err := files.Delete(t.Context(), key); err == nil {
		t.Fatal("Delete succeeded despite filesystem removal failure")
	}
	named, err := files.List(t.Context(), "element/tea")
	if err != nil {
		t.Fatalf("listing artifacts after failed unlink: %v", err)
	}
	if len(named) != 1 || named[0] != key {
		t.Errorf("indexed keys after failed deletion = %v, want %s retained", named, key)
	}
	if content, there := readObject(t, files, key); !there || content != "secret" {
		t.Errorf("content after failed deletion = %q, exists = %v, want %q and true", content, there, "secret")
	}
}

// Index failure after deletion leaves a stale listing but no readable data.
// That residue is discoverable and retryable, unlike unlisted hashed files.
func TestFiles_DiskIndexDeleteFailureLeavesOnlyStaleEntry(t *testing.T) {
	folder := t.TempDir()
	store, err := blobstore.OnDisk(blobstore.Disk{Path: folder})
	if err != nil {
		t.Fatalf("opening the store in %s: %v", folder, err)
	}
	files := store.Files()
	const key = "element/tea/report"
	writeObject(t, files, key, "secret")

	// Closing the index simulates shutdown racing with a deletion.
	if err := store.Close(); err != nil {
		t.Fatalf("closing the store: %v", err)
	}
	if err := files.Delete(t.Context(), key); err == nil {
		t.Fatal("Delete succeeded despite index deletion failure")
	}
	if objectFiles, _ := inventoryStoreFiles(t, folder); len(objectFiles) != 0 {
		t.Errorf("files after index deletion failed: got %v, want data removed first", objectFiles)
	}

	again, err := blobstore.OnDisk(blobstore.Disk{Path: folder})
	if err != nil {
		t.Fatalf("opening the store in %s again: %v", folder, err)
	}
	defer again.Close()
	named, err := again.Files().List(t.Context(), "element/tea")
	if err != nil {
		t.Fatalf("listing artifacts after failed index deletion: %v", err)
	}
	if len(named) != 1 || named[0] != key {
		t.Errorf("indexed keys after failed index deletion = %v, want stale entry %s", named, key)
	}
	if content, there := readObject(t, again.Files(), key); there {
		t.Errorf("content after index deletion failure = %q, want object absent because data deletion precedes index deletion", content)
	}
}

// External truncation after open must be detected at EOF rather than returned
// as a complete artifact with fewer bytes than advertised.
func TestFiles_DiskReadDetectsTruncation(t *testing.T) {
	folder := t.TempDir()
	store, err := blobstore.OnDisk(blobstore.Disk{Path: folder})
	if err != nil {
		t.Fatalf("opening the store in %s: %v", folder, err)
	}
	t.Cleanup(func() { store.Close() })
	files := store.Files()
	whole := strings.Repeat("job output", 64)
	writeObject(t, files, "element/tea/report", whole)

	bytes, size, err := files.Read(t.Context(), "element/tea/report")
	if err != nil {
		t.Fatalf("opening artifact reader: %v", err)
	}
	defer bytes.Close()
	if size != int64(len(whole)) {
		t.Fatalf("reported size = %d, want %d", size, len(whole))
	}

	// Truncate the open file to disagree with the size already returned.
	objectFiles, _ := inventoryStoreFiles(t, folder)
	if len(objectFiles) != 1 {
		t.Fatalf("object files: got %v, want one", objectFiles)
	}
	if err := os.Truncate(filepath.Join(folder, objectFiles[0]), int64(len(whole)/2)); err != nil {
		t.Fatalf("truncating object file: %v", err)
	}

	read, err := io.Copy(io.Discard, bytes)
	if err == nil {
		t.Fatalf("truncated object read returned no error after %d of %d bytes", read, len(whole))
	}
	wantError := fmt.Sprintf("key element/tea/report: expected %d bytes, received %d", len(whole), read)
	if err.Error() != wantError {
		t.Errorf("error = %q, want %q", err, wantError)
	}
}

// Concurrent replacement must pair an open file's bytes with that same file's
// size. Stat by path could observe a later version after open.
func TestFiles_DiskConcurrentReadKeepsContentAndSizeTogether(t *testing.T) {
	folder := t.TempDir()
	store, err := blobstore.OnDisk(blobstore.Disk{Path: folder})
	if err != nil {
		t.Fatalf("opening the store in %s: %v", folder, err)
	}
	t.Cleanup(func() { store.Close() })
	files := store.Files()
	const key = "element/tea/report"
	short, long := "one", strings.Repeat("job output", 64)
	writeObject(t, files, key, long)

	stopping := make(chan struct{})
	writing := make(chan struct{})
	go func() {
		defer close(writing)
		for at := 0; ; at++ {
			select {
			case <-stopping:
				return
			default:
			}
			content := long
			if at%2 == 0 {
				content = short
			}
			if err := files.Write(t.Context(), key, strings.NewReader(content), int64(len(content))); err != nil {
				t.Errorf("writing %s concurrently with reads: %v", key, err)
				return
			}
		}
	}()
	defer func() { close(stopping); <-writing }()

	// Repeat to improve the chance of replacement between open and stat. Fewer
	// iterations were unreliable for this narrow race window.
	for range 4000 {
		bytes, size, err := files.Read(t.Context(), key)
		if err != nil {
			t.Fatalf("opening %s concurrently with writes: %v", key, err)
		}
		content, err := io.ReadAll(bytes)
		bytes.Close()
		if err != nil {
			t.Fatalf("reading %s concurrently with writes: %v", key, err)
		}
		if int64(len(content)) != size {
			t.Fatalf("%s: declared size %d, content size %d", key, size, len(content))
		}
		if got := string(content); got != short && got != long {
			t.Fatalf("%s returned %d bytes matching neither complete version", key, len(got))
		}
	}
}

// A substituted FIFO must not block reads or masquerade as a stored object.
func TestFiles_DiskRejectsFIFO(t *testing.T) {
	folder := t.TempDir()
	store, err := blobstore.OnDisk(blobstore.Disk{Path: folder})
	if err != nil {
		t.Fatalf("opening the store in %s: %v", folder, err)
	}
	t.Cleanup(func() { store.Close() })
	files := store.Files()
	writeObject(t, files, "element/tea/report", "one")
	objectFiles, _ := inventoryStoreFiles(t, folder)
	if len(objectFiles) != 1 {
		t.Fatalf("object files: got %v, want one", objectFiles)
	}

	// Replace the hashed object file with a FIFO at the same path.
	objectPath := filepath.Join(folder, objectFiles[0])
	if err := os.Remove(objectPath); err != nil {
		t.Fatalf("removing object file %s: %v", objectPath, err)
	}
	if err := syscall.Mkfifo(objectPath, 0o644); err != nil {
		t.Skipf("cannot create FIFO at %s: %v", objectPath, err)
	}

	bytes, _, err := files.Read(t.Context(), "element/tea/report")
	if err == nil {
		bytes.Close()
		t.Fatal("Read accepted a named pipe as an object")
	}
	if !errors.Is(err, blobstore.ErrNotFound) {
		t.Errorf("reading named pipe = %v, want ErrNotFound", err)
	}
}

// Cancellation must interrupt copying even when the source repeatedly returns
// (0, nil), rather than only being checked before the write starts.
func TestFiles_CancelsWriteWithNonprogressingReader(t *testing.T) {
	for _, backend := range stores(t) {
		t.Run(backend.name, func(t *testing.T) {
			files := backend.store.Files()
			ctx, cancel := context.WithCancel(t.Context())

			// Cancel only after copying has started.
			input := &nonprogressingReader{cancel: cancel}
			refused := make(chan error, 1)
			go func() {
				refused <- files.Write(ctx, "element/tea/report", input, 1<<40)
			}()

			select {
			case err := <-refused:
				if !errors.Is(err, context.Canceled) {
					t.Errorf("canceled write error = %v, want context.Canceled", err)
				}
			case <-time.After(30 * time.Second):
				t.Fatal("canceled write did not stop within 30 seconds")
			}
		})
	}
}

// nonprogressingReader cancels on its first read and keeps returning (0, nil).
type nonprogressingReader struct {
	cancel  func()
	stopped bool
}

func (f *nonprogressingReader) Read([]byte) (int, error) {
	if !f.stopped {
		f.stopped = true
		f.cancel()
	}
	return 0, nil
}

// All key operations must reject traversal before backend access.
func TestFiles_RejectsTraversalForEveryOperation(t *testing.T) {
	const climbing = "element/tea/../../secrets"
	for _, backend := range stores(t) {
		t.Run(backend.name, func(t *testing.T) {
			files := backend.store.Files()
			for _, operation := range []struct {
				what string
				run  func() error
			}{
				{"writing", func() error {
					return files.Write(t.Context(), climbing, strings.NewReader("taken"), 5)
				}},
				{"reading", func() error {
					_, _, err := files.Read(t.Context(), climbing)
					return err
				}},
				{"deleting", func() error { return files.Delete(t.Context(), climbing) }},
				{"listing", func() error {
					_, err := files.List(t.Context(), climbing)
					return err
				}},
			} {
				err := operation.run()
				if err == nil {
					t.Errorf("%s accepted a traversal key", operation.what)
					continue
				}
				// Require the common key-validation error, not a coincidental backend
				// failure that could differ between disk and S3.
				if !strings.Contains(err.Error(), "storage keys require") {
					t.Errorf("%s: got %q, want key validation error", operation.what, err)
				}
				if !strings.Contains(err.Error(), climbing) {
					t.Errorf("%s: error %q omits the rejected key", operation.what, err)
				}
			}

			got, err := files.List(t.Context(), "element")
			if err != nil {
				t.Fatalf("listing artifacts after rejected operations: %v", err)
			}
			if len(got) != 0 {
				t.Errorf("artifact keys = %v, want none after rejected operations", got)
			}
		})
	}
}

// Reader errors after a successful Read must also hide storage locations.
func TestFiles_ReaderErrorsHideStorageDetails(t *testing.T) {
	for _, backend := range stores(t) {
		t.Run(backend.name, func(t *testing.T) {
			files := backend.store.Files()
			writeObject(t, files, "element/tea/report", "job output")

			bytes, _, err := files.Read(t.Context(), "element/tea/report")
			if err != nil {
				t.Fatalf("opening artifact reader: %v", err)
			}
			// Leave unread content so the next read reaches the closed underlying
			// stream rather than returning a previously observed EOF.
			if _, err := bytes.Read(make([]byte, 4)); err != nil {
				t.Fatalf("reading initial artifact bytes: %v", err)
			}
			if err := bytes.Close(); err != nil {
				t.Fatalf("closing artifact reader: %v", err)
			}
			// At least one operation must fail; otherwise redaction assertions below
			// would pass without inspecting an error.
			_, reading := bytes.Read(make([]byte, 4))
			closing := bytes.Close()
			if reading == nil && closing == nil {
				t.Fatal("Read and Close both succeeded on a closed reader")
			}
			for _, operationErr := range []error{reading, closing} {
				if operationErr == nil {
					continue
				}
				for _, where := range backend.sensitiveValues {
					if strings.Contains(operationErr.Error(), where) {
						t.Errorf("closed reader error %q exposes %q",
							operationErr, where)
					}
				}
			}
		})
	}
}

// A reset during streaming must report incomplete content without exposing
// connection details, while retaining the transport cause.
func TestFiles_InterruptedReadPreservesCauseAndHidesDetails(t *testing.T) {
	backend, server := newTestBucket(theBucket)
	t.Cleanup(server.Close)
	store, err := blobstore.InBucket(t.Context(), blobstore.S3{
		Endpoint: server.URL, Bucket: theBucket, Region: theRegion,
		AccessKey: theKey, SecretKey: theSecret,
	})
	if err != nil {
		t.Fatalf("opening store at %s: %v", server.URL, err)
	}
	files := store.Files()
	whole := strings.Repeat("job output", 512)
	writeObject(t, files, "element/tea/report", whole)

	backend.mu.Lock()
	backend.resetRead = true
	backend.mu.Unlock()

	bytes, _, err := files.Read(t.Context(), "element/tea/report")
	if err != nil {
		t.Fatalf("opening artifact reader: %v", err)
	}
	defer bytes.Close()

	read, err := io.Copy(io.Discard, bytes)

	if err == nil {
		t.Fatalf("interrupted artifact read returned no error after %d of %d bytes", read, len(whole))
	}
	wantPrefix := fmt.Sprintf("key element/tea/report: expected %d bytes, received %d", len(whole), read)
	if !strings.HasPrefix(err.Error(), wantPrefix) {
		t.Errorf("error = %q, want prefix %q", err, wantPrefix)
	}
	for _, where := range []string{server.URL, strings.TrimPrefix(server.URL, "http://"), theBucket, theKey, theSecret} {
		if strings.Contains(err.Error(), where) {
			t.Errorf("error %q exposes %q", err, where)
		}
	}
	// Distinguish a reset from a backend that simply returned fewer bytes.
	if !errors.Is(err, syscall.ECONNRESET) {
		t.Errorf("read error = %v, want wrapped connection reset", err)
	}
}

// Every operation may report errors to jobs; none may disclose backend locations
// or credentials.
func TestFiles_OperationErrorsHideStorageDetails(t *testing.T) {
	for _, backend := range stores(t) {
		t.Run(backend.name, func(t *testing.T) {
			files := backend.store.Files()
			writeObject(t, files, "element/tea/report", "one")

			for _, operation := range []struct {
				what string
				run  func() error
			}{
				{what: "reading an absent key", run: func() error {
					_, _, err := files.Read(t.Context(), "element/tea/nothing")
					return err
				}},
				{what: "reading an invalid key", run: func() error {
					_, _, err := files.Read(t.Context(), "element/Tea/report")
					return err
				}},
				{what: "writing short content", run: func() error {
					return files.Write(t.Context(), "element/tea/short", strings.NewReader("four"), 400)
				}},
				{what: "deleting an invalid key", run: func() error {
					return files.Delete(t.Context(), "element/Tea/report")
				}},
				{what: "listing an invalid prefix", run: func() error {
					_, err := files.List(t.Context(), "../")
					return err
				}},
			} {
				err := operation.run()
				// Require an error before testing redaction to avoid vacuous success.
				if err == nil {
					t.Errorf("%s succeeded, want an error to check for sensitive values", operation.what)
					continue
				}
				for _, where := range backend.sensitiveValues {
					if strings.Contains(err.Error(), where) {
						t.Errorf("%s error %q exposes %q",
							operation.what, err, where)
					}
				}
			}
		})
	}
}

// Files must enforce its prefix and key rules even when the backend returns
// unrelated objects or names the application could never write.
func TestFiles_ListFiltersUnexpectedBackendKeys(t *testing.T) {
	backend, server := newTestBucket(theBucket)
	t.Cleanup(server.Close)
	store, err := blobstore.InBucket(t.Context(), blobstore.S3{
		Endpoint: server.URL, Bucket: theBucket, Region: theRegion,
		AccessKey: theKey, SecretKey: theSecret,
	})
	if err != nil {
		t.Fatalf("opening store at %s: %v", server.URL, err)
	}
	writeObject(t, store.Files(), "run/mine/one", "payload")

	// Inject nearby names, unrelated objects, and invalid keys directly into S3.
	backend.mu.Lock()
	for _, key := range []string{"run/mineral/two", "another-tenant/secret", "run/mine/../../etc/passwd", "run/mine/Report.BAK"} {
		backend.objects[key] = object{bytes: []byte("payload")}
	}
	// Force an incorrect listing so Files' own filter is exercised.
	backend.ignorePrefix = true
	backend.mu.Unlock()

	got, err := store.Files().List(t.Context(), "run/mine")
	if err != nil {
		t.Fatalf("listing run/mine: %v", err)
	}
	if !slices.Equal(got, []string{"run/mine/one"}) {
		t.Errorf("listed keys = %v, want only run/mine/one", got)
	}
}

// A failed continuation must not make partial results look complete to callers
// composing recursive deletions.
func TestFiles_ListRejectsFailedContinuation(t *testing.T) {
	backend, server := newTestBucket(theBucket)
	t.Cleanup(server.Close)
	store, err := blobstore.InBucket(t.Context(), blobstore.S3{
		Endpoint: server.URL, Bucket: theBucket, Region: theRegion,
		AccessKey: theKey, SecretKey: theSecret,
	})
	if err != nil {
		t.Fatalf("opening store at %s: %v", server.URL, err)
	}
	files := store.Files()
	for _, key := range []string{"element/tea/a", "element/tea/b", "element/tea/c"} {
		writeObject(t, files, key, "payload")
	}

	backend.mu.Lock()
	backend.failContinuation = true
	backend.mu.Unlock()

	got, err := files.List(t.Context(), "element/tea")
	if err == nil {
		t.Fatalf("listing after continuation failure = %v, want an error", got)
	}
	if !strings.Contains(err.Error(), "element/tea") {
		t.Errorf("listing error = %q, want prefix element/tea included", err)
	}
	for _, sensitiveValue := range []string{server.URL, strings.TrimPrefix(server.URL, "http://"), theBucket, theKey, theSecret} {
		if strings.Contains(err.Error(), sensitiveValue) {
			t.Errorf("error %q exposes %q", err, sensitiveValue)
		}
	}
}

// Failure to stat the prefix object is not evidence that it is absent. Returning
// only descendants would let recursive deletion miss that object silently.
func TestFiles_ListRejectsPrefixStatFailure(t *testing.T) {
	backend, server := newTestBucket(theBucket)
	t.Cleanup(server.Close)
	store, err := blobstore.InBucket(t.Context(), blobstore.S3{
		Endpoint: server.URL, Bucket: theBucket, Region: theRegion,
		AccessKey: theKey, SecretKey: theSecret,
	})
	if err != nil {
		t.Fatalf("opening store at %s: %v", server.URL, err)
	}
	files := store.Files()
	for _, key := range []string{"element/tea", "element/tea/beneath"} {
		writeObject(t, files, key, "payload")
	}

	// Fail object requests while allowing bucket listings, separating the two
	// requests used to list a prefix and its descendants.
	backend.mu.Lock()
	backend.errorCode = "AccessDenied"
	backend.mu.Unlock()

	got, err := files.List(t.Context(), "element/tea")
	if err == nil {
		t.Fatalf("List succeeded after prefix stat failure: %v", got)
	}
	if !strings.Contains(err.Error(), "element/tea") {
		t.Errorf("listing error %q omits prefix element/tea", err)
	}
	for _, sensitiveValue := range []string{server.URL, strings.TrimPrefix(server.URL, "http://"), theBucket, theKey, theSecret} {
		if strings.Contains(err.Error(), sensitiveValue) {
			t.Errorf("error %q exposes %q", err, sensitiveValue)
		}
	}
}

// Cancellation during listing must be reported to the caller.
func TestFiles_ListReportsCancellation(t *testing.T) {
	backend, server := newTestBucket(theBucket)
	t.Cleanup(server.Close)
	store, err := blobstore.InBucket(t.Context(), blobstore.S3{
		Endpoint: server.URL, Bucket: theBucket, Region: theRegion,
		AccessKey: theKey, SecretKey: theSecret,
	})
	if err != nil {
		t.Fatalf("opening store at %s: %v", server.URL, err)
	}
	files := store.Files()
	writeObject(t, files, "element/tea/a", "one")
	writeObject(t, files, "element/tea/b", "two")

	for _, paged := range []bool{false, true} {
		t.Run(fmt.Sprintf("paged=%t", paged), func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			listStarted := make(chan struct{})
			backend.mu.Lock()
			backend.onList = func() {
				close(listStarted)
				cancel()
			}
			backend.mu.Unlock()

			var got []string
			var err error
			if paged {
				got, _, err = files.ListPage(ctx, "element/tea", "", 100)
			} else {
				got, err = files.List(ctx, "element/tea")
			}
			if !errors.Is(err, context.Canceled) || len(got) != 0 {
				t.Errorf("List returned %v, %v; want no keys and context.Canceled", got, err)
			}
			select {
			case <-listStarted:
			default:
				t.Error("List did not reach the backend listing request")
			}
		})
	}
}

// Already canceled requests must fail consistently before backend access and
// preserve context.Canceled without disclosing storage details.
func TestFiles_RejectsCanceledRequestsBeforeValidation(t *testing.T) {
	for _, backend := range stores(t) {
		t.Run(backend.name, func(t *testing.T) {
			files := backend.store.Files()
			ctx, cancel := context.WithCancel(t.Context())
			cancel()

			for _, operation := range []struct {
				what string
				run  func() error
			}{
				{"reading a key", func() error {
					_, _, err := files.Read(ctx, "element/tea/a")
					return err
				}},
				{"writing a key", func() error {
					return files.Write(ctx, "element/tea/a", strings.NewReader("one"), 3)
				}},
				// An invalid key distinguishes cancellation-before-validation from
				// cancellation checked only after validating otherwise valid input.
				{"writing an invalid key", func() error {
					return files.Write(ctx, "element/tea/A", strings.NewReader("one"), 3)
				}},
				{"deleting a key", func() error { return files.Delete(ctx, "element/tea/a") }},
				{"listing", func() error {
					_, err := files.List(ctx, "element/")
					return err
				}},
				{"checking health", func() error { return backend.store.CheckHealth(ctx) }},
			} {
				err := operation.run()
				if err == nil {
					t.Errorf("%s with canceled context succeeded", operation.what)
					continue
				}
				if !errors.Is(err, context.Canceled) {
					t.Errorf("%s: got %v, want context.Canceled", operation.what, err)
				}
				for _, where := range backend.sensitiveValues {
					if strings.Contains(err.Error(), where) {
						t.Errorf("%s error %q exposes %q",
							operation.what, err, where)
					}
				}
			}
		})
	}
}

// Filesystem permission errors must expose the logical key without physical paths.
func TestFiles_DiskPermissionErrorsHidePaths(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses the read/write permission failures required by this test")
	}
	folder := t.TempDir()
	store, err := blobstore.OnDisk(blobstore.Disk{Path: folder})
	if err != nil {
		t.Fatalf("opening the store in %s: %v", folder, err)
	}
	t.Cleanup(func() { store.Close() })
	files := store.Files()
	writeObject(t, files, "element/tea/report", "one")

	// Deny reading the object and creating new objects in its directory.
	objectFiles, _ := inventoryStoreFiles(t, folder)
	if len(objectFiles) != 1 {
		t.Fatalf("object files: got %v, want one", objectFiles)
	}
	for path, mode := range map[string]fs.FileMode{
		filepath.Join(folder, objectFiles[0]): 0o000,
		filepath.Join(folder, "files"):        0o500,
	} {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatalf("setting permissions on %s: %v", path, err)
		}
		t.Cleanup(func() { os.Chmod(path, 0o755) })
	}

	for _, operation := range []struct {
		what string
		run  func() error
	}{
		{"writing", func() error {
			return files.Write(t.Context(), "element/tea/beside", strings.NewReader("two"), 3)
		}},
		{"reading", func() error {
			_, _, err := files.Read(t.Context(), "element/tea/report")
			return err
		}},
	} {
		err := operation.run()
		if err == nil {
			t.Errorf("%s with denied permissions succeeded", operation.what)
			continue
		}
		if strings.Contains(err.Error(), folder) {
			t.Errorf("%s: error %q exposes the storage path", operation.what, err)
		}
		if !strings.Contains(err.Error(), "element/tea/") {
			t.Errorf("%s: error %q omits the key", operation.what, err)
		}
	}
}

// Only bounded identifier-shaped S3 codes may cross the error boundary; arbitrary
// body or header text could include backend locations and credentials.
func TestFiles_BucketErrorsFilterUntrustedText(t *testing.T) {
	backend, server := newTestBucket(theBucket)
	t.Cleanup(server.Close)
	store, err := blobstore.InBucket(t.Context(), blobstore.S3{
		Endpoint: server.URL, Bucket: theBucket, Region: theRegion,
		AccessKey: theKey, SecretKey: theSecret,
	})
	if err != nil {
		t.Fatalf("opening store at %s: %v", server.URL, err)
	}
	backend.mu.Lock()
	backend.errorCode = "AccessDenied"
	backend.mu.Unlock()

	err = store.Files().Write(t.Context(), "element/tea/report", strings.NewReader("one"), 3)
	if err == nil {
		t.Fatal("write succeeded despite backend failure")
	}
	for _, sensitiveValue := range []string{server.URL, theBucket, theKey, theSecret} {
		if strings.Contains(err.Error(), sensitiveValue) {
			t.Errorf("error %q exposes %q", err, sensitiveValue)
		}
	}
	if !strings.Contains(err.Error(), "AccessDenied") {
		t.Errorf("error %q omits backend code AccessDenied", err)
	}
	if !strings.Contains(err.Error(), "element/tea/report") {
		t.Errorf("error %q omits logical key", err)
	}

	// Exercise body messages, header descriptions, and invalid error codes.
	const sensitiveText = "endpoint=https://s3.internal.example/private-bucket credentials=AKIAEXAMPLE/wJalrXUtnFEMI"
	for _, test := range []struct {
		what string
		set  func()
	}{
		{"body message", func() { backend.errorMessage = sensitiveText }},
		{"header description", func() { backend.errorDescription = sensitiveText }},
		{"sensitive error code", func() { backend.errorCode = sensitiveText }},
		{"oversized alphanumeric code", func() { backend.errorCode = strings.Repeat("AKIAEXAMPLE", 40) }},
		// Keep this below the length limit to isolate character-shape validation.
		{"short address-shaped code", func() { backend.errorCode = "s3.internal.example" }},
	} {
		backend.mu.Lock()
		backend.errorMessage, backend.errorDescription, backend.errorCode = "", "", "AccessDenied"
		test.set()
		backend.mu.Unlock()

		err := store.Files().Write(t.Context(), "element/tea/report", strings.NewReader("one"), 3)
		if err == nil {
			t.Errorf("bucket accepted write despite %s", test.what)
			continue
		}
		if strings.Contains(err.Error(), "s3.internal.example") || strings.Contains(err.Error(), "AKIA") {
			t.Errorf("%s: error %q exposes backend text", test.what, err)
		}
		if len(err.Error()) > 256 {
			t.Errorf("%s: error length %d exceeds 256 bytes", test.what, len(err.Error()))
		}
	}

	// Read and Delete must retain the logical key when wrapping sanitized errors.
	if _, _, err := store.Files().Read(t.Context(), "element/tea/report"); err == nil {
		t.Error("read succeeded despite backend failure")
	} else if !strings.Contains(err.Error(), "element/tea/report") {
		t.Errorf("read error %q omits logical key", err)
	}
	if err := store.Files().Delete(t.Context(), "element/tea/report"); err == nil {
		t.Error("delete succeeded despite backend failure")
	} else if !strings.Contains(err.Error(), "element/tea/report") {
		t.Errorf("delete error %q omits logical key", err)
	}
}

// Valid empty error XML leaves only the HTTP status. Unlike an undecodable body,
// it does not make the client synthesize a code and message; still report failure.
func TestFiles_BucketStatusOnlyError(t *testing.T) {
	backend, server := newTestBucket(theBucket)
	t.Cleanup(server.Close)
	store, err := blobstore.InBucket(t.Context(), blobstore.S3{
		Endpoint: server.URL, Bucket: theBucket, Region: theRegion,
		AccessKey: theKey, SecretKey: theSecret,
	})
	if err != nil {
		t.Fatalf("opening store at %s: %v", server.URL, err)
	}
	// Enable object failures but omit the code from the valid XML body.
	backend.mu.Lock()
	backend.errorCode, backend.statusOnly = "AccessDenied", true
	backend.mu.Unlock()

	err = store.Files().Write(t.Context(), "element/tea/report", strings.NewReader("one"), 3)
	if err == nil {
		t.Fatal("write succeeded despite HTTP error status")
	}
	const wantError = "writing element/tea/report: storage request failed with HTTP status 400"
	if err.Error() != wantError {
		t.Errorf("error = %q, want %q", err, wantError)
	}
}

// Race publication against deletion once per key, then inspect the final state.
// Reusing keys could repair stale-index bugs before inspection; inspecting while
// operations run would mistake legitimate deletion between List and Read for a bug.
// The internal disk test holds the publication window open to check Delete's
// lock directly. Crash tests separately allow stale entries after interrupted deletes.
func TestFiles_DiskConcurrentWriteDeleteKeepsIndexConsistent(t *testing.T) {
	folder := t.TempDir()
	store, err := blobstore.OnDisk(blobstore.Disk{Path: folder})
	if err != nil {
		t.Fatalf("opening the store in %s: %v", folder, err)
	}
	t.Cleanup(func() { store.Close() })
	files := store.Files()

	// Release both operations together to encourage interleaving. The sample
	// count balances the chance of hitting the window against durable-commit cost.
	const keys = 120
	starting := make(chan struct{})
	var waiting sync.WaitGroup
	for at := range keys {
		key := fmt.Sprintf("element/tea/report-%03d", at)
		waiting.Add(2)
		go func() {
			defer waiting.Done()
			<-starting
			if err := files.Write(t.Context(), key, strings.NewReader("one"), 3); err != nil {
				t.Errorf("writing %s concurrently with deletion: %v", key, err)
			}
		}()
		go func() {
			defer waiting.Done()
			<-starting
			if err := files.Delete(t.Context(), key); err != nil {
				t.Errorf("deleting %s concurrently with write: %v", key, err)
			}
		}()
	}
	close(starting)
	waiting.Wait()

	named, err := files.List(t.Context(), "element/tea")
	if err != nil {
		t.Fatalf("listing artifacts after concurrent writes and deletes: %v", err)
	}
	for at := range keys {
		key := fmt.Sprintf("element/tea/report-%03d", at)
		_, exists := readObject(t, files, key)
		if listed := slices.Contains(named, key); listed != exists {
			t.Errorf("%s: listed=%v, readable=%v", key, listed, exists)
		}
	}
}

// Public health errors must hide storage details for both missing-bucket and
// connection failures, which originate from different error sources. Disk health
// failure tests cover the corresponding filesystem cases.
func TestFiles_BucketHealthErrorsHideStorageDetails(t *testing.T) {
	backend, server := newTestBucket(theBucket)
	t.Cleanup(server.Close)
	inBucket, err := blobstore.InBucket(t.Context(), blobstore.S3{
		Endpoint: server.URL, Bucket: theBucket, Region: theRegion,
		AccessKey: theKey, SecretKey: theSecret,
	})
	if err != nil {
		t.Fatalf("opening store at %s: %v", server.URL, err)
	}
	where := []string{server.URL, strings.TrimPrefix(server.URL, "http://"), theBucket, theKey, theSecret}

	backend.mu.Lock()
	backend.name = "another"
	backend.mu.Unlock()
	err = inBucket.CheckHealth(t.Context())
	if err == nil {
		t.Fatal("health check succeeded with a missing bucket")
	}
	assertNoStorageDetails(t, "missing bucket", err, where)

	server.Close()
	err = inBucket.CheckHealth(t.Context())
	if err == nil {
		t.Fatal("health check succeeded with an unavailable server")
	}
	assertNoStorageDetails(t, "unavailable server", err, where)
}

// assertNoStorageDetails checks the complete unwrap chain for sensitive location strings.
func assertNoStorageDetails(t *testing.T, what string, err error, where []string) {
	t.Helper()
	for cause := err; cause != nil; cause = errors.Unwrap(cause) {
		for _, sensitiveValue := range where {
			if strings.Contains(cause.Error(), sensitiveValue) {
				t.Errorf("%s: error %q exposes %q", what, cause, sensitiveValue)
			}
		}
	}
}

// Health checks must verify object-directory and index availability, not just
// the root. Replacing a required directory with a file must also fail; existence
// alone does not imply the store remains usable.
func TestFiles_DiskHealthDetectsMissingComponents(t *testing.T) {
	for _, test := range []struct {
		name       string
		breakStore func(t *testing.T, folder string, store *blobstore.Store)
		wantError  string
	}{
		{"missing store directory", func(t *testing.T, folder string, _ *blobstore.Store) {
			if err := os.RemoveAll(folder); err != nil {
				t.Fatalf("removing store directory %s: %v", folder, err)
			}
		}, "no such file"},
		{"missing object directory", func(t *testing.T, folder string, _ *blobstore.Store) {
			if err := os.RemoveAll(filepath.Join(folder, "files")); err != nil {
				t.Fatalf("removing object directory: %v", err)
			}
		}, "no such file"},
		{"object directory replaced by file", func(t *testing.T, folder string, _ *blobstore.Store) {
			objectDirectory := filepath.Join(folder, "files")
			if err := os.RemoveAll(objectDirectory); err != nil {
				t.Fatalf("removing object directory: %v", err)
			}
			if err := os.WriteFile(objectDirectory, []byte("payload"), 0o600); err != nil {
				t.Fatalf("writing %s: %v", objectDirectory, err)
			}
		}, "object directory was replaced by a file"},
		{"store directory replaced by file", func(t *testing.T, folder string, _ *blobstore.Store) {
			if err := os.RemoveAll(folder); err != nil {
				t.Fatalf("removing store directory %s: %v", folder, err)
			}
			if err := os.WriteFile(folder, []byte("payload"), 0o600); err != nil {
				t.Fatalf("writing %s: %v", folder, err)
			}
		}, "storage path must be a directory, got a file"},
		{"closed key index", func(t *testing.T, _ string, store *blobstore.Store) {
			if err := store.Close(); err != nil {
				t.Fatalf("closing the store: %v", err)
			}
		}, "cannot read key index"},
	} {
		t.Run(test.name, func(t *testing.T) {
			folder := t.TempDir()
			store, err := blobstore.OnDisk(blobstore.Disk{Path: folder})
			if err != nil {
				t.Fatalf("opening the store in %s: %v", folder, err)
			}
			t.Cleanup(func() { store.Close() })
			writeObject(t, store.Files(), "element/tea/report", "one")
			test.breakStore(t, folder, store)

			err = store.CheckHealth(t.Context())
			if err == nil {
				t.Fatalf("health check succeeded with %s", test.name)
			}
			if !strings.Contains(err.Error(), test.wantError) {
				t.Errorf("health check with %s: got %q, want %q", test.name, err, test.wantError)
			}
			assertNoStorageDetails(t, test.name, err, []string{folder})
		})
	}
}

// A substituted symlink must not expose files outside the object store.
func TestFiles_DiskRejectsSymlinks(t *testing.T) {
	folder := t.TempDir()
	store, err := blobstore.OnDisk(blobstore.Disk{Path: folder})
	if err != nil {
		t.Fatalf("opening the store in %s: %v", folder, err)
	}
	defer store.Close()
	files := store.Files()
	writeObject(t, files, "element/tea/report", "one")
	objectFiles, _ := inventoryStoreFiles(t, folder)
	if len(objectFiles) != 1 {
		t.Fatalf("object files: got %v, want one", objectFiles)
	}

	// Replace the hashed object file with a link to external content.
	externalPath := filepath.Join(t.TempDir(), "beside")
	if err := os.WriteFile(externalPath, []byte("external content"), 0o600); err != nil {
		t.Fatalf("writing %s: %v", externalPath, err)
	}
	objectPath := filepath.Join(folder, objectFiles[0])
	if err := os.Remove(objectPath); err != nil {
		t.Fatalf("removing object file %s: %v", objectPath, err)
	}
	if err := os.Symlink(externalPath, objectPath); err != nil {
		t.Skipf("cannot create symlink at %s: %v", objectPath, err)
	}

	bytes, _, err := files.Read(t.Context(), "element/tea/report")
	if err == nil {
		bytes.Close()
		t.Fatal("Read accepted a symlink as an object")
	}
	if !errors.Is(err, blobstore.ErrNotFound) {
		t.Errorf("reading symlink = %v, want ErrNotFound", err)
	}
}

// A second opener must time out on the index lock instead of hanging startup.
func TestFiles_DiskLockWaitIsBounded(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	store, err := blobstore.OnDisk(blobstore.Disk{Path: folder})
	if err != nil {
		t.Fatalf("opening the store in %s: %v", folder, err)
	}
	t.Cleanup(func() { store.Close() })

	// Observe from another goroutine to report a focused failure before the
	// overall suite timeout if Open never returns.
	openResult := make(chan error, 1)
	go func() {
		second, err := blobstore.OnDisk(blobstore.Disk{Path: folder})
		if err == nil {
			second.Close()
		}
		openResult <- err
	}()
	select {
	case err := <-openResult:
		if err == nil {
			t.Fatal("second store opened while the first still held the index lock")
		}
	case <-time.After(time.Minute):
		t.Fatal("second store open did not time out within one minute")
	}

	// Close must release the lock so the next server can open the store.
	if err := store.Close(); err != nil {
		t.Fatalf("closing the store: %v", err)
	}
	again, err := blobstore.OnDisk(blobstore.Disk{Path: folder})
	if err != nil {
		t.Fatalf("reopening store in %s after lock release: %v", folder, err)
	}
	again.Close()
}

// An empty artifact is still an existing object and must remain readable and listed.
func TestFiles_EmptyObjectRemainsPresent(t *testing.T) {
	for _, backend := range stores(t) {
		t.Run(backend.name, func(t *testing.T) {
			files := backend.store.Files()
			if err := files.Write(t.Context(), "element/tea/nothing", strings.NewReader(""), 0); err != nil {
				t.Fatalf("writing empty artifact: %v", err)
			}
			if content, there := readObject(t, files, "element/tea/nothing"); !there || content != "" {
				t.Errorf("artifact content = %q, exists = %v, want empty content and an existing object", content, there)
			}
			named, err := files.List(t.Context(), "element/tea")
			if err != nil || len(named) != 1 || named[0] != "element/tea/nothing" {
				t.Errorf("listing = %v, error = %v, want [element/tea/nothing] and no error", named, err)
			}
		})
	}
}

// Check the healthy case as well as failure, so rejecting every store cannot pass.
func TestFiles_DiskHealthTracksRootAvailability(t *testing.T) {
	folder := t.TempDir()
	store, err := blobstore.OnDisk(blobstore.Disk{Path: folder})
	if err != nil {
		t.Fatalf("opening the store in %s: %v", folder, err)
	}
	t.Cleanup(func() { store.Close() })
	if err := store.CheckHealth(t.Context()); err != nil {
		t.Fatalf("checking healthy store: %v", err)
	}
	if err := os.RemoveAll(folder); err != nil {
		t.Fatalf("removing store directory %s: %v", folder, err)
	}
	if err := store.CheckHealth(t.Context()); err == nil {
		t.Error("health check succeeded with a missing store directory")
	}
}

// Reject malformed endpoints during Open with actionable examples. The internal
// address tests verify that the example is accepted and schemes select TLS.
func TestFiles_RejectsInvalidEndpointConfiguration(t *testing.T) {
	for _, test := range []struct {
		what, endpoint, message string
	}{
		{"empty", "", "HTTP(S)"},
		{"invalid port", "https://s3.eu-west-3.amazonaws.com:port", "invalid URL"},
		{"path", "https://s3.eu-west-3.amazonaws.com/ordos-files", "without a path"},
		{"credentials", "https://who:proof@s3.eu-west-3.amazonaws.com", "credentials"},
		{"query", "https://s3.eu-west-3.amazonaws.com?region=eu", "query parameters"},
		{"fragment", "https://s3.eu-west-3.amazonaws.com#section", "fragment"},
	} {
		t.Run(test.what, func(t *testing.T) {
			_, err := blobstore.InBucket(t.Context(), blobstore.S3{
				Endpoint: test.endpoint, Bucket: theBucket, Region: theRegion,
				AccessKey: theKey, SecretKey: theSecret,
			})
			if err == nil {
				t.Fatalf("endpoint %q accepted for %s", test.endpoint, test.what)
			}
			if !strings.Contains(err.Error(), "field endpoint") || !strings.Contains(err.Error(), test.message) || strings.Contains(err.Error(), "proof") {
				t.Errorf("invalid endpoint diagnostic: %v", err)
			}
		})
	}
}

// Invalid locations and backend settings must fail startup before jobs upload data.
func TestFiles_OpenRejectsInvalidBackendSettings(t *testing.T) {
	_, server := newTestBucket(theBucket)
	t.Cleanup(server.Close)
	settings := blobstore.S3{
		Endpoint: server.URL, Bucket: theBucket, Region: theRegion,
		AccessKey: theKey, SecretKey: theSecret,
	}

	for _, test := range []struct {
		what string
		// Assert the intended cause and correction, not merely any Open failure.
		message string
		run     func() error
	}{
		{"missing bucket", "bucket another does not exist", func() error {
			config := settings
			config.Bucket = "another"
			_, err := blobstore.InBucket(t.Context(), config)
			return err
		}},
		{"empty bucket name", "field bucket: bucket name is required", func() error {
			config := settings
			config.Bucket = ""
			_, err := blobstore.InBucket(t.Context(), config)
			return err
		}},
		{"swapped credentials", "storage error: AccessDenied", func() error {
			config := settings
			config.AccessKey, config.SecretKey = theSecret, theKey
			_, err := blobstore.InBucket(t.Context(), config)
			return err
		}},
		{"regular file as directory", "storage path must be a directory, got a file", func() error {
			file := filepath.Join(t.TempDir(), "ordinary")
			if err := os.WriteFile(file, []byte("payload"), 0o644); err != nil {
				t.Fatalf("writing %s: %v", file, err)
			}
			_, err := blobstore.OnDisk(blobstore.Disk{Path: file})
			return err
		}},
		{"empty directory path", "field path: storage directory is required", func() error {
			_, err := blobstore.OnDisk(blobstore.Disk{})
			return err
		}},
		// Reject negative lock timeouts rather than allowing an indefinite wait.
		{"negative index lock timeout",
			"field wait: index lock timeout must be nonnegative, got -1s", func() error {
				_, err := blobstore.OnDisk(blobstore.Disk{Path: t.TempDir(), Wait: -time.Second})
				return err
			}},
	} {
		err := test.run()
		if err == nil {
			t.Errorf("opening store with %s succeeded", test.what)
			continue
		}
		if !strings.Contains(err.Error(), test.message) {
			t.Errorf("opening store with %s: got %q, want %q", test.what, err, test.message)
		}
	}
}

// Incomplete static credentials can select anonymous requests. Use a public
// bucket so backend authentication cannot hide missing client validation.
// Require rejection before any request and exact access-key/secret-key diagnostics
// matching the operator's configuration fields.
func TestFiles_RejectsIncompleteCredentialsBeforeRequest(t *testing.T) {
	backend := &bucket{name: theBucket, accessKey: theKey, objects: map[string]object{}, allowAnonymous: true}
	var requestCount, signedCount atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount.Add(1)
		if r.Header.Get("Authorization") != "" {
			signedCount.Add(1)
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)

	for _, test := range []struct{ what, key, secret, message string }{
		{"no credentials", "", "", "field access-key: credential is required"},
		{"missing secret", theKey, "", "field secret-key: credential is required"},
		{"missing key", "", theSecret, "field access-key: credential is required"},
	} {
		t.Run(test.what, func(t *testing.T) {
			store, err := blobstore.InBucket(t.Context(), blobstore.S3{
				Endpoint: server.URL, Bucket: theBucket, Region: theRegion,
				AccessKey: test.key, SecretKey: test.secret,
			})
			if err == nil {
				defer store.Close()
				wrote := store.Files().Write(t.Context(), "element/tea/report", strings.NewReader("one"), 3)
				t.Fatalf("store accepted %s: write error %v, %d requests (%d signed); want rejection before requests",
					test.what, wrote, requestCount.Load(), signedCount.Load())
			}
			if err.Error() != test.message {
				t.Errorf("error: got %q, want %q", err, test.message)
			}
		})
	}
	if requests := requestCount.Load(); requests != 0 {
		t.Errorf("incomplete credentials made %d requests, want none", requests)
	}
}

// Transport failures preserve errors.Is matching without exposing original
// location-bearing errors anywhere in the unwrap chain.
func TestFiles_TransportErrorPreservesCauseWithoutUnwrapLeak(t *testing.T) {
	_, server := newTestBucket(theBucket)
	store, err := blobstore.InBucket(t.Context(), blobstore.S3{
		Endpoint: server.URL, Bucket: theBucket, Region: theRegion,
		AccessKey: theKey, SecretKey: theSecret,
	})
	if err != nil {
		t.Fatalf("opening the store at %s: %v", server.URL, err)
	}
	server.Close()

	_, _, err = store.Files().Read(t.Context(), "element/tea/a")
	if err == nil {
		t.Fatal("read succeeded with an unavailable server")
	}
	if !strings.Contains(err.Error(), "storage request failed") {
		t.Errorf("error = %q, want storage request failure", err)
	}
	if !errors.Is(err, syscall.ECONNREFUSED) {
		t.Errorf("connection error = %v, want original transport cause", err)
	}
	for cause := err; cause != nil; cause = errors.Unwrap(cause) {
		for _, where := range []string{server.URL, strings.TrimPrefix(server.URL, "http://"), theBucket, theKey, theSecret} {
			if strings.Contains(cause.Error(), where) {
				t.Errorf("error %q exposes %q", cause, where)
			}
		}
	}
}

// A typo must not silently create a new empty store.
func TestFiles_OpenRequiresExistingDirectory(t *testing.T) {
	missingDirectory := filepath.Join(t.TempDir(), "nothing")
	if _, err := blobstore.OnDisk(blobstore.Disk{Path: missingDirectory}); err == nil {
		t.Fatalf("store opened with nonexistent directory %s", missingDirectory)
	}
	if _, err := os.Stat(missingDirectory); err == nil {
		t.Errorf("store created missing directory %s", missingDirectory)
	}
}

// finalErrorReader returns an error alongside its final bytes, as io.Reader permits.
type finalErrorReader struct{ bytes []byte }

// errFinalRead identifies the error accompanying complete content.
var errFinalRead = errors.New("final read failed")

func (e *finalErrorReader) Read(buffer []byte) (int, error) {
	read := copy(buffer, e.bytes)
	e.bytes = e.bytes[read:]
	if len(e.bytes) > 0 {
		return read, nil
	}
	return read, errFinalRead
}

// failingReader simulates an interrupted upload source.
type failingReader struct{}

// errInputFailure checks that writes preserve input-error identity.
var errInputFailure = errors.New("input read failed")

func (failingReader) Read([]byte) (int, error) {
	return 0, errInputFailure
}
