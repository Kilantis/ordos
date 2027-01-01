//go:build integration

package blobstore_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/blobstore/storetest"
)

// The source spans two S3 parts, so success proves completion rather than just
// acceptance of a single buffered body.
func TestFiles_UnknownSize(t *testing.T) {
	files := storetest.Open(t).Files()
	for _, content := range []string{"", strings.Repeat("payload", 900000)} {
		if err := files.Write(t.Context(), "run/build/result", strings.NewReader(content), -1); err != nil {
			t.Fatal(err)
		}
		if got, exists := readObject(t, files, "run/build/result"); !exists || got != content {
			t.Fatalf("streamed object has %d bytes, exists %t; want %d bytes", len(got), exists, len(content))
		}
	}
}

// UnexpectedEOF is a source failure, not the SDK's internal signal for a
// normal final multipart chunk. Existing data must remain untouched.
func TestFiles_UnknownSizeSourceFailure(t *testing.T) {
	files := storetest.Open(t).Files()
	const key = "run/build/result"
	writeObject(t, files, key, "previous object")
	source := io.MultiReader(strings.NewReader(strings.Repeat("x", 6<<20)), streamError{err: io.ErrUnexpectedEOF})
	if err := files.Write(t.Context(), key, source, -1); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("stream source failure = %v, want UnexpectedEOF", err)
	}
	if got, exists := readObject(t, files, key); !exists || got != "previous object" {
		t.Fatalf("source failure replaced object: %q, %t", got, exists)
	}
}

type streamError struct{ err error }

func (r streamError) Read([]byte) (int, error) { return 0, r.err }

type cancelStream struct{ cancel context.CancelFunc }

func (r cancelStream) Read([]byte) (int, error) { r.cancel(); return 0, context.Canceled }

func TestFiles_UnknownSizeMultipart(t *testing.T) {
	for _, failure := range []string{"success", "source error", "cancellation"} {
		t.Run(failure, func(t *testing.T) {
			bucket := storetest.Start(t)
			store := bucket.Open(t)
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
			uploads := bucket.Uploads()
			if uploads.Parts < 1 {
				t.Fatal("test did not reach a successful multipart part upload")
			}
			if failure == "success" {
				if want := (storetest.Uploads{Parts: 2, Completed: 1}); uploads != want {
					t.Fatalf("multipart requests: %+v, want %+v", uploads, want)
				}
				return
			}
			if uploads.Completed != 0 || uploads.Aborted != 1 || uploads.Pending != 0 {
				t.Fatalf("multipart requests: %+v, want one abort and nothing else", uploads)
			}
			if got, exists := readObject(t, files, key); !exists || got != "previous object" {
				t.Fatalf("aborted upload replaced object: %q, %t", got, exists)
			}
		})
	}

}
