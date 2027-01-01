//go:build integration

package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/objects/cli"
)

func TestHost_UnknownResourceSize(t *testing.T) {
	type received struct {
		length   int64
		encoding []string
		body     string
		err      error
	}
	requests := make(chan received, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		requests <- received{r.ContentLength, r.TransferEncoding, string(body), err}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	client := &host{client: server.Client(), server: server.URL, token: "token", execution: "job", idleTimeout: time.Second}
	if err := client.finish(client.sendFiles(t.Context(), cli.Request{Method: http.MethodPut, Path: []string{"files", "key"}, Body: strings.NewReader("content"), Size: -1})); err != nil {
		t.Fatal(err)
	}
	got := <-requests
	if got.err != nil {
		t.Fatal(got.err)
	}
	if got.length != -1 || !slices.Equal(got.encoding, []string{"chunked"}) || got.body != "content" {
		t.Errorf("received length=%d encoding=%v body=%q, want unknown chunked content", got.length, got.encoding, got.body)
	}
}
