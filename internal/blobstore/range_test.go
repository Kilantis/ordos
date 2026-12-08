//go:build integration

package blobstore_test

import (
	"context"
	"errors"
	"io"
	"testing"

	"code.kilantis.com/ordos/internal/blobstore"
)

func TestReadRange(t *testing.T) {
	for _, fixture := range stores(t) {
		t.Run(fixture.name, func(t *testing.T) {
			files := fixture.store.Files()
			writeObject(t, files, "range/data", "0123456789")
			writeObject(t, files, "range/empty", "")
			for _, test := range []struct {
				offset, length int64
				want           string
			}{
				{0, -1, "0123456789"}, {3, 4, "3456"}, {8, 100, "89"},
				{2, -1, "23456789"}, {4, 0, ""}, {10, 1, ""},
			} {
				body, size, err := files.ReadRange(t.Context(), "range/data", test.offset, test.length)
				if err != nil {
					t.Fatal(err)
				}
				content, err := io.ReadAll(body)
				body.Close()
				if err != nil || string(content) != test.want || size != int64(len(test.want)) {
					t.Fatalf("range %d,%d = %q size %d, %v", test.offset, test.length, content, size, err)
				}
			}
			body, size, err := files.ReadRange(t.Context(), "range/empty", 0, -1)
			if err != nil {
				t.Fatal(err)
			}
			content, err := io.ReadAll(body)
			body.Close()
			if err != nil || len(content) != 0 || size != 0 {
				t.Fatalf("empty: %q %d %v", content, size, err)
			}
			if _, _, err := files.ReadRange(t.Context(), "range/data", 11, 1); err == nil {
				t.Fatal("offset beyond EOF accepted")
			}
			if _, _, err := files.ReadRange(t.Context(), "range/missing", 0, 1); !errors.Is(err, blobstore.ErrNotFound) {
				t.Fatalf("missing: %v", err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			body, _, err = files.ReadRange(ctx, "range/data", 0, 5)
			if err != nil {
				t.Fatal(err)
			}
			cancel()
			_, err = io.ReadAll(body)
			body.Close()
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled read: %v", err)
			}
		})
	}
}
