//go:build integration

package blobstore_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/blobstore"
)

// The source spans two S3 parts, so success proves completion rather than just
// acceptance of a single buffered body. Disk must expose the same content.
func TestFiles_UnknownSize(t *testing.T) {
	for _, backend := range stores(t) {
		t.Run(backend.name, func(t *testing.T) {
			files := backend.store.Files()
			for _, content := range []string{"", strings.Repeat("payload", 900000)} {
				if err := files.Write(t.Context(), "run/build/result", strings.NewReader(content), -1); err != nil {
					t.Fatal(err)
				}
				if got, exists := readObject(t, files, "run/build/result"); !exists || got != content {
					t.Fatalf("streamed object has %d bytes, exists %t; want %d bytes", len(got), exists, len(content))
				}
			}
		})
	}
}

// UnexpectedEOF is a source failure, not the SDK's internal signal for a
// normal final multipart chunk. Existing data must remain untouched.
func TestFiles_UnknownSizeSourceFailure(t *testing.T) {
	for _, backend := range stores(t) {
		t.Run(backend.name, func(t *testing.T) {
			files := backend.store.Files()
			const key = "run/build/result"
			writeObject(t, files, key, "previous object")
			source := io.MultiReader(strings.NewReader(strings.Repeat("x", 6<<20)), streamError{err: io.ErrUnexpectedEOF})
			if err := files.Write(t.Context(), key, source, -1); !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("stream source failure = %v, want UnexpectedEOF", err)
			}
			if got, exists := readObject(t, files, key); !exists || got != "previous object" {
				t.Fatalf("source failure replaced object: %q, %t", got, exists)
			}
		})
	}
}

type streamError struct{ err error }

func (r streamError) Read([]byte) (int, error) { return 0, r.err }

type cancelStream struct{ cancel context.CancelFunc }

func (r cancelStream) Read([]byte) (int, error) { r.cancel(); return 0, context.Canceled }

func TestFiles_UnknownSizeMultipart(t *testing.T) {
	for _, failure := range []string{"success", "source error", "cancellation"} {
		t.Run(failure, func(t *testing.T) {
			bucket, server := newTestBucket(theBucket)
			t.Cleanup(server.Close)
			store, err := blobstore.InBucket(t.Context(), blobstore.S3{Endpoint: server.URL, Bucket: theBucket, Region: theRegion, AccessKey: theKey, SecretKey: theSecret})
			if err != nil {
				t.Fatal(err)
			}
			files := store.Files()
			const key = "run/build/result"
			writeObject(t, files, key, "previous object")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var end io.Reader = streamError{err: io.ErrUnexpectedEOF}
			want := io.ErrUnexpectedEOF
			if failure == "cancellation" {
				end, want = cancelStream{cancel}, context.Canceled
			}
			if failure == "success" {
				end, want = strings.NewReader(""), nil
			}
			source := io.MultiReader(strings.NewReader(strings.Repeat("x", 6<<20)), end)
			if err := files.Write(ctx, key, source, -1); !errors.Is(err, want) {
				t.Fatalf("stream failure = %v, want %v", err, want)
			}
			bucket.mu.Lock()
			parts, complete, aborted, pending := bucket.uploadedParts, bucket.completedUploads, bucket.abortedUploads, len(bucket.uploads)
			bucket.mu.Unlock()
			if parts < 1 {
				t.Fatal("test did not reach a successful multipart part upload")
			}
			if failure == "success" {
				if parts != 2 || complete != 1 || aborted != 0 || pending != 0 {
					t.Fatalf("multipart state: %d parts, %d completions, %d aborts, %d pending; want 2, 1, 0, 0", parts, complete, aborted, pending)
				}
				return
			}
			if complete != 0 || aborted != 1 || pending != 0 {
				t.Fatalf("multipart state: %d completions, %d aborts, %d pending; want 0, 1, 0", complete, aborted, pending)
			}
			if got, exists := readObject(t, files, key); !exists || got != "previous object" {
				t.Fatalf("aborted upload replaced object: %q, %t", got, exists)
			}
		})
	}

}
