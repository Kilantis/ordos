//go:build integration && ordosprobe

package blobstore_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"os"
	"slices"
	"testing"
	"time"

	s3 "code.kilantis.com/ordos/internal/blobstore/internal/bucket"
)

// TestS3Provider only touches two synthetic objects under a fresh prefix.
func TestS3Provider(t *testing.T) {
	endpoint := os.Getenv("ORDOS_PROBE_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("set ORDOS_PROBE_S3_ENDPOINT to test an existing bucket")
	}
	s, err := s3.Open(t.Context(), s3.Access{Endpoint: endpoint, Name: os.Getenv("ORDOS_PROBE_S3_BUCKET"), Region: os.Getenv("ORDOS_PROBE_S3_REGION"), Key: os.Getenv("ORDOS_PROBE_S3_KEY"), Secret: os.Getenv("ORDOS_PROBE_S3_SECRET")})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	prefix := "ordos-probe/" + rand.Text()
	from, to := prefix+"/upload", prefix+"/final"
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		for _, key := range []string{from, to} {
			if err := s.Delete(ctx, key); err != nil {
				t.Errorf("clean up %s: %v", key, err)
			}
		}
	}()
	ctx := t.Context()
	data := bytes.Repeat([]byte("0123456789abcdef"), 700000)
	if err := s.Put(ctx, from, bytes.NewReader(data), -1); err != nil {
		t.Fatal(err)
	}
	if err := s.Move(ctx, from, to); err != nil {
		t.Fatal(err)
	}
	if keys, err := s.Keys(ctx, prefix); err != nil || !slices.Equal(keys, []string{to}) {
		t.Fatalf("after move: %v, %v", keys, err)
	}
	if got, _ := readBackendObject(t, s, to); got != string(data) {
		t.Fatal("multipart content changed")
	}
	putBackendObject(t, s, to, "replacement")
	if got, _ := readBackendObject(t, s, to); got != "replacement" {
		t.Fatal("replacement not readable")
	}
}
