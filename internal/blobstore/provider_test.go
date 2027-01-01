//go:build integration && ordosprobe

package blobstore_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/blobstore"
)

// TestS3Provider only touches two synthetic objects under a fresh prefix.
func TestS3Provider(t *testing.T) {
	endpoint := os.Getenv("ORDOS_PROBE_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("set ORDOS_PROBE_S3_ENDPOINT to test an existing bucket")
	}
	store, err := blobstore.Open(t.Context(), blobstore.S3{Endpoint: endpoint, Bucket: os.Getenv("ORDOS_PROBE_S3_BUCKET"), Region: os.Getenv("ORDOS_PROBE_S3_REGION"), AccessKey: os.Getenv("ORDOS_PROBE_S3_KEY"), SecretKey: os.Getenv("ORDOS_PROBE_S3_SECRET")})
	if err != nil {
		t.Fatal(err)
	}
	files := store.Files()
	prefix := "ordos-probe/" + strings.ToLower(rand.Text())
	from, to := prefix+"/upload", prefix+"/final"
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		for _, key := range []string{from, to} {
			if err := files.Delete(ctx, key); err != nil {
				t.Errorf("clean up %s: %v", key, err)
			}
		}
	}()
	ctx := t.Context()
	data := bytes.Repeat([]byte("0123456789abcdef"), 700000)
	if err := files.Write(ctx, from, bytes.NewReader(data), -1); err != nil {
		t.Fatal(err)
	}
	if err := files.Move(ctx, from, to); err != nil {
		t.Fatal(err)
	}
	if keys, err := files.List(ctx, prefix); err != nil || !slices.Equal(keys, []string{to}) {
		t.Fatalf("after move: %v, %v", keys, err)
	}
	if got, _ := readObject(t, files, to); got != string(data) {
		t.Fatal("multipart content changed")
	}
	writeObject(t, files, to, "replacement")
	if got, _ := readObject(t, files, to); got != "replacement" {
		t.Fatal("replacement not readable")
	}
}
