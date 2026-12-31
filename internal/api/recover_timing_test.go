package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRecoveringReplacesUncommittedRepresentationHeaders(t *testing.T) {
	var logged strings.Builder
	handler := recovering(slog.New(slog.NewTextHandler(&logged, nil)))(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Set-Cookie", "session=private")
		w.Header().Set("Content-Length", "10000")
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Content-Disposition", `attachment; filename="archive.gz"`)
		w.Header().Set("Content-Range", "bytes 0-99/10000")
		w.Header().Set("ETag", `"old-representation"`)
		w.Header().Set("Last-Modified", "Wed, 21 Oct 2015 07:28:00 GMT")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		panic("private backend failure")
	}))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if !strings.Contains(logged.String(), "private backend failure") {
		t.Errorf("server log %q omits the panic", logged.String())
	}
	for _, name := range []string{"Set-Cookie", "Content-Length", "Content-Encoding", "Content-Disposition", "Content-Range", "ETag", "Last-Modified"} {
		if value := response.Header().Get(name); value != "" {
			t.Errorf("panic response retained %s: %s", name, value)
		}
	}
	var failure Failure
	if err := json.Unmarshal(response.Body.Bytes(), &failure); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusInternalServerError || failure.ErrorCode != Internal || strings.Contains(failure.Message, "private") || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("panic response: %d %v %s", response.Code, response.Header(), response.Body)
	}
}

func TestRecoveringStampsServerTiming(t *testing.T) {
	handler := recovering(slog.New(slog.NewTextHandler(io.Discard, nil)))(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	if timing := recorder.Header().Get("Server-Timing"); !strings.HasPrefix(timing, "app;dur=") {
		t.Fatalf("Server-Timing = %q, want app;dur=…", timing)
	}
}
