//go:build integration

package blobstore_test

import (
	"errors"
	"io"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/blobstore"
	// Avoid colliding with the bucket test double in this package.
	s3 "code.kilantis.com/ordos/internal/blobstore/internal/bucket"
	"code.kilantis.com/ordos/internal/blobstore/internal/disk"
)

// Run the shared hierarchy contract against the disk backend.
func TestStore_DiskContract(t *testing.T) {
	storeContract(t, openOnDisk)
}

// S3's flat object namespace must satisfy the same hierarchy contract as disk.
func TestStore_BucketContract(t *testing.T) {
	storeContract(t, openInBucket)
}

// storeContract checks hierarchy semantics through the backend interface only,
// using a fresh empty store from open. It does not inspect implementation files
// or S3 objects directly, so the same scenarios apply to both backends.
// Backend suites separately cover durability, failures, and concurrency; Files
// tests cover validation and size checks. Both openers use I/O, hence the
// integration build tag.
func storeContract(t *testing.T, open func(t *testing.T) blobstore.Backend) {
	t.Helper()

	// Prefix boundaries protect caller-composed recursive deletions from nearby
	// names. Insert out of order to test sorting, then remove the middle and
	// parent keys separately to check that descendants remain independent objects.
	t.Run("independent keys and slash-delimited prefixes", func(t *testing.T) {
		backend := open(t)
		const above, between, beneath = "element/tea", "element/tea/leaves", "element/tea/leaves/two"
		const beside = "element/teapot"
		written := map[string]string{
			above: "the first", between: "the second", beneath: "the third", beside: "the fourth",
		}

		for _, key := range []string{beneath, beside, above, between} {
			putBackendObject(t, backend, key, written[key])
		}
		for _, key := range []string{above, between, beneath, beside} {
			if content, exists := readBackendObject(t, backend, key); !exists || content != written[key] {
				t.Errorf("%s: content = %q, exists = %v; want %q", key, content, exists, written[key])
			}
		}

		wants := []string{above, between, beneath}
		if found := listBackendKeys(t, backend, above); !slices.Equal(found, wants) {
			t.Errorf("Keys(%s) = %v, want %v", above, found, wants)
		}

		if err := backend.Delete(t.Context(), between); err != nil {
			t.Fatalf("deleting %s: %v", between, err)
		}
		for _, key := range []string{above, beneath, beside} {
			if content, exists := readBackendObject(t, backend, key); !exists || content != written[key] {
				t.Errorf("%s changed after deleting another key: content = %q, exists = %v; want %q", key, content, exists, written[key])
			}
		}
		if content, exists := readBackendObject(t, backend, between); exists {
			t.Errorf("deleted key %s remains readable as %q", between, content)
		}

		// Deleting a parent must preserve both descendants and similarly named keys.
		if err := backend.Delete(t.Context(), above); err != nil {
			t.Fatalf("deleting %s: %v", above, err)
		}
		for _, key := range []string{beneath, beside} {
			if content, exists := readBackendObject(t, backend, key); !exists || content != written[key] {
				t.Errorf("%s changed after deleting %s: content = %q, exists = %v; want %q", key, above, content, exists, written[key])
			}
		}
	})

	// Move publishes a staging object under its final key without a
	// caller-visible copy step, then removes the staging key. This is how
	// resources/store promotes a hashed blob once its content is known.
	t.Run("move publishes the source under a new key and removes it", func(t *testing.T) {
		backend := open(t)
		const staging, final = "resources/blob/staging/one", "resources/blob/sha256/final"
		putBackendObject(t, backend, staging, "moved content")

		if err := backend.Move(t.Context(), staging, final); err != nil {
			t.Fatalf("moving %s to %s: %v", staging, final, err)
		}
		if content, exists := readBackendObject(t, backend, final); !exists || content != "moved content" {
			t.Errorf("final content = %q, exists = %v; want %q", content, exists, "moved content")
		}
		if _, exists := readBackendObject(t, backend, staging); exists {
			t.Error("staging key still readable after move")
		}

		// A second, independent upload of identical content racing to the
		// same final key (the concurrent-duplicate case in resources/store)
		// must still leave that key holding one complete object.
		const otherStaging = "resources/blob/staging/two"
		putBackendObject(t, backend, otherStaging, "moved content")
		if err := backend.Move(t.Context(), otherStaging, final); err != nil {
			t.Fatalf("moving %s onto existing %s: %v", otherStaging, final, err)
		}
		if content, exists := readBackendObject(t, backend, final); !exists || content != "moved content" {
			t.Errorf("final content after overwrite = %q, exists = %v; want %q", content, exists, "moved content")
		}
	})
}

// openOnDisk opens an empty temporary disk store.
func openOnDisk(t *testing.T) blobstore.Backend {
	t.Helper()
	folder := t.TempDir()
	backend, err := disk.Open(folder, 0)
	if err != nil {
		t.Fatalf("opening disk store in %s: %v", folder, err)
	}
	// Release the index descriptor and lock after each case.
	t.Cleanup(func() { backend.Close() })
	return backend
}

// openInBucket opens an empty store against the local S3 test server.
func openInBucket(t *testing.T) blobstore.Backend {
	t.Helper()
	_, server := newTestBucket(theBucket)
	t.Cleanup(server.Close)
	backend, err := s3.Open(t.Context(), s3.Access{
		Endpoint: server.URL, Name: theBucket, Region: theRegion, Key: theKey, Secret: theSecret,
	})
	if err != nil {
		t.Fatalf("opening bucket store at %s: %v", server.URL, err)
	}
	return backend
}

// putBackendObject writes test content and requires success.
func putBackendObject(t *testing.T, backend blobstore.Backend, key, content string) {
	t.Helper()
	if err := backend.Put(t.Context(), key, strings.NewReader(content), int64(len(content))); err != nil {
		t.Fatalf("writing %s: %v", key, err)
	}
}

// readBackendObject distinguishes missing objects from backend failures.
func readBackendObject(t *testing.T, backend blobstore.Backend, key string) (string, bool) {
	t.Helper()
	reader, _, err := backend.Get(t.Context(), key)
	if errors.Is(err, fs.ErrNotExist) {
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
	return string(content), true
}

// listBackendKeys lists backend keys and requires success.
func listBackendKeys(t *testing.T, backend blobstore.Backend, prefix string) []string {
	t.Helper()
	keys, err := backend.Keys(t.Context(), prefix)
	if err != nil {
		t.Fatalf("listing prefix %s: %v", prefix, err)
	}
	return keys
}
