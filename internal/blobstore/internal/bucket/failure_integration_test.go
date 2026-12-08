//go:build integration

package bucket

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestStreamAbortFailureHidesStorageDetails(t *testing.T) {
	const secret = "private-storage-credential"
	for _, sourceFails := range []bool{false, true} {
		t.Run(fmt.Sprint(sourceFails), func(t *testing.T) {
			var aborted atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodHead:
				case r.Method == http.MethodPost && r.URL.Query().Has("uploads"):
					fmt.Fprint(w, `<InitiateMultipartUploadResult><UploadId>one</UploadId></InitiateMultipartUploadResult>`)
				default:
					if r.Method == http.MethodDelete {
						aborted.Store(true)
					}
					w.WriteHeader(http.StatusForbidden)
					fmt.Fprintf(w, `<Error><Code>AccessDenied</Code><Message>%s</Message></Error>`, secret)
				}
			}))
			defer server.Close()
			store, err := Open(t.Context(), Access{Endpoint: server.URL, Name: "test-bucket", Region: "us-east-1", Key: "key", Secret: "secret"})
			if err != nil {
				t.Fatal(err)
			}
			var source io.Reader = strings.NewReader("payload")
			if sourceFails {
				source = failedPart{}
			}
			err = store.Put(t.Context(), "upload/key", source, -1)
			if err == nil || !aborted.Load() {
				t.Fatalf("expected upload and abort failure: %v, aborted %t", err, aborted.Load())
			}
			if sourceFails && !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Errorf("lost source error: %v", err)
			}
			checkSanitizedError(t, err, secret)
		})
	}
}

func TestPutKeepsContentErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Query().Has("uploads") {
			fmt.Fprint(w, `<InitiateMultipartUploadResult><UploadId>one</UploadId></InitiateMultipartUploadResult>`)
			return
		}
		io.Copy(io.Discard, r.Body)
	}))
	defer server.Close()
	store, err := Open(t.Context(), Access{Endpoint: server.URL, Name: "test-bucket", Region: "us-east-1", Key: "key", Secret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	cause := errors.New("source disk failed")
	for _, size := range []int64{7, -1} {
		err := store.Put(t.Context(), "upload/key", brokenSource{cause}, size)
		if !errors.Is(err, cause) || !strings.Contains(err.Error(), cause.Error()) {
			t.Errorf("size %d: content error replaced: %v", size, err)
		}
	}
}

// brokenSource fails every read, as a failing local file would.
type brokenSource struct{ err error }

func (s brokenSource) Read([]byte) (int, error) { return 0, s.err }

func checkSanitizedError(t *testing.T, err error, secret string) {
	t.Helper()
	if err == nil {
		return
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("storage details in error: %v", err)
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		for _, cause := range joined.Unwrap() {
			checkSanitizedError(t, cause, secret)
		}
	} else {
		checkSanitizedError(t, errors.Unwrap(err), secret)
	}
}

func TestGetRangeRejectsShortSelection(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			return
		}
		// Internally consistent headers still omit bytes from either requested range.
		w.Header().Set("Content-Range", "bytes 2-3/10")
		w.Header().Set("Content-Length", "2")
		w.Header().Set("Last-Modified", "Mon, 02 Jan 2006 15:04:05 GMT")
		w.Header().Set("ETag", `"range"`)
		w.WriteHeader(http.StatusPartialContent)
		fmt.Fprint(w, "23")
	}))
	defer server.Close()
	store, err := Open(t.Context(), Access{Endpoint: server.URL, Name: "test-bucket", Region: "us-east-1", Key: "key", Secret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	for _, length := range []int64{4, -1} {
		body, _, err := store.GetRange(t.Context(), "range/key", 2, length)
		if body != nil {
			body.Close()
		}
		if err == nil || !strings.Contains(err.Error(), "invalid byte range") {
			t.Errorf("length %d accepted incomplete selection: %v", length, err)
		}
	}
}

func TestListingDecodeFailureHidesResponseText(t *testing.T) {
	const secret = "private-storage-credential"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			if r.URL.Path != "/test-bucket/" && r.URL.Path != "/test-bucket" {
				w.WriteHeader(http.StatusNotFound)
			}
			return
		}
		// XML time parsing repeats untrusted response text in a plain Go error.
		w.Header().Set("Content-Type", "application/xml")
		fmt.Fprintf(w, `<ListBucketResult><Contents><Key>assets/key</Key><LastModified>%s</LastModified></Contents></ListBucketResult>`, secret)
	}))
	defer server.Close()
	store, err := Open(t.Context(), Access{Endpoint: server.URL, Name: "test-bucket", Region: "us-east-1", Key: "key", Secret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	for _, paged := range []bool{false, true} {
		if paged {
			_, err = store.KeysPage(t.Context(), "assets", "", 2)
		} else {
			_, err = store.Keys(t.Context(), "assets")
		}
		if err == nil {
			t.Fatal("listing accepted invalid modification time")
		}
		checkSanitizedError(t, err, secret)
	}
}

func TestOpenReportsTheNetworkCause(t *testing.T) {
	untrusted := httptest.NewTLSServer(http.NotFoundHandler())
	defer untrusted.Close()
	plain := httptest.NewServer(http.NotFoundHandler())
	defer plain.Close()
	for _, tc := range []struct{ name, endpoint, cause string }{
		{"untrusted certificate", untrusted.URL, "certificate signed by unknown authority"},
		{"https endpoint answering http", strings.Replace(plain.URL, "http://", "https://", 1), "server gave HTTP response to HTTPS client"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Open(t.Context(), Access{Endpoint: tc.endpoint, Name: "test-bucket", Region: "us-east-1", Key: "key", Secret: "secret"})
			if err == nil || !strings.Contains(err.Error(), tc.cause) {
				t.Fatalf("startup error = %v, want the cause %q", err, tc.cause)
			}
			if strings.Contains(err.Error(), `"https://`) || strings.Contains(err.Error(), `"http://`) {
				t.Errorf("startup error quotes the request URL: %v", err)
			}
		})
	}
}

func TestOpenHidesResponseText(t *testing.T) {
	const secret = "private-startup-detail"
	// The bucket check is a HEAD request, so the server describes the error in a header.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("x-minio-error-desc", secret)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()
	_, err := Open(t.Context(), Access{Endpoint: server.URL, Name: "test-bucket", Region: "us-east-1", Key: "key", Secret: "secret"})
	if err == nil {
		t.Fatal("forbidden bucket accepted")
	}
	checkSanitizedError(t, err, secret)
}

func TestOpenHidesMalformedHTTPResponse(t *testing.T) {
	const secret = "private-startup-detail"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connection, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer connection.Close()
		fmt.Fprintf(connection, "%s\r\n\r\n", secret)
	}))
	defer server.Close()
	_, err := Open(t.Context(), Access{Endpoint: server.URL, Name: "test-bucket", Region: "us-east-1", Key: "key", Secret: "secret"})
	if err == nil {
		t.Fatal("malformed response accepted")
	}
	checkSanitizedError(t, err, secret)
}
