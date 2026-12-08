//go:build integration

package blobstore_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/blobstore"
)

func TestListPageContinuesAfterDeletingLastKey(t *testing.T) {
	for _, backend := range []string{"disk", "s3"} {
		t.Run(backend, func(t *testing.T) {
			var store *blobstore.Store
			var err error
			if backend == "disk" {
				store, err = blobstore.OnDisk(blobstore.Disk{Path: t.TempDir()})
			} else {
				_, server := newTestBucket("artifacts")
				defer server.Close()
				store, err = blobstore.InBucket(t.Context(), blobstore.S3{Endpoint: server.URL, Bucket: "artifacts", Region: "us-east-1", AccessKey: theKey, SecretKey: "secret"})
			}
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			files := store.Files()
			for _, key := range []string{"assets", "assets/a", "assets/b", "assets/c", "assets-other/a"} {
				if err := files.Write(t.Context(), key, strings.NewReader("x"), 1); err != nil {
					t.Fatal(err)
				}
			}
			first, next, err := files.ListPage(t.Context(), "assets", "", 2)
			if err != nil || !reflect.DeepEqual(first, []string{"assets", "assets/a"}) || next != "assets/a" {
				t.Fatalf("%v %q %v", first, next, err)
			}
			if err := files.Delete(t.Context(), next); err != nil {
				t.Fatal(err)
			}
			second, next, err := files.ListPage(t.Context(), "assets", next, 2)
			if err != nil || !reflect.DeepEqual(second, []string{"assets/b", "assets/c"}) {
				t.Fatalf("%v %q %v", second, next, err)
			}
			last, next, err := files.ListPage(t.Context(), "assets", next, 2)
			if err != nil || len(last) != 0 || next != "" {
				t.Fatalf("%v %q %v", last, next, err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if _, _, err := files.ListPage(ctx, "assets", "", 2); !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			if _, _, err := files.ListPage(t.Context(), "assets", "assets-other/a", 2); err == nil {
				t.Fatal("accepted cursor outside prefix")
			}
		})
	}
}
