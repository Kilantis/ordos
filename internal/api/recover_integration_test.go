//go:build integration

package api_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRecover_AbortsStartedResponse(t *testing.T) {
	for _, prefix := range []string{"", "partial content"} {
		t.Run(prefix, func(t *testing.T) {
			server, _ := newTestServer(t, &testProject{})
			server.Mount("/stream", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if prefix != "" {
					_, _ = io.WriteString(w, prefix)
				}
				if err := http.NewResponseController(w).Flush(); err != nil {
					panic(err)
				}
				panic("private backend error")
			}))
			httpServer := httptest.NewServer(server)
			defer httpServer.Close()
			response, err := httpServer.Client().Get(httpServer.URL + "/stream")
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			body, err := io.ReadAll(response.Body)
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("body read = %v, want incomplete HTTP response", err)
			}
			if string(body) != prefix {
				t.Errorf("body = %q, want only %q without appended error", body, prefix)
			}
		})
	}
}
