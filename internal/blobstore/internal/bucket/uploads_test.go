//go:build integration

package bucket

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/minio/minio-go/v7"
)

func TestUploads_ListAndAbort(t *testing.T) {
	var aborted atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Query().Has("uploads"):
			prefix := r.URL.Query().Get("prefix")
			if prefix != "assets-content/" && prefix != "assets-content/orphan" {
				t.Errorf("unexpected listing prefix %q", prefix)
			}
			w.Header().Set("Content-Type", "application/xml")
			fmt.Fprint(w, `<ListMultipartUploadsResult><Bucket>test-bucket</Bucket><IsTruncated>false</IsTruncated><Upload><Key>assets-content/orphan</Key><UploadId>upload-one</UploadId><Initiated>2026-01-01T00:00:00Z</Initiated></Upload></ListMultipartUploadsResult>`)
		case r.Method == http.MethodDelete && r.URL.Path == "/test-bucket/assets-content/orphan" && r.URL.Query().Get("uploadId") == "upload-one":
			aborted.Store(true)
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected storage request %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	client, err := minio.New(strings.TrimPrefix(server.URL, "http://"), &minio.Options{Region: "us-east-1"})
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{client: client, name: "test-bucket"}
	keys, err := s.IncompleteUploads(t.Context(), "assets-content")
	if err != nil || len(keys) != 1 || keys[0] != "assets-content/orphan" {
		t.Fatalf("incomplete uploads = %v, %v", keys, err)
	}
	if err := s.RemoveIncompleteUploads(t.Context(), keys[0]); err != nil {
		t.Fatal(err)
	}
	if !aborted.Load() {
		t.Fatal("multipart upload was not aborted")
	}
}
