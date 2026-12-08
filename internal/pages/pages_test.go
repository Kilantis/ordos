package pages

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

// Nested SPA routes receive the entry document.
func TestHandler_RoutedAddressGetsHTML(t *testing.T) {
	handler, err := Handler()
	if err != nil {
		t.Fatalf("Handler(): %v", err)
	}
	for _, address := range []string{"/", "/runs", "/runs/abc/attempts/def", "/statistics"} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, address, nil))
		if recorder.Code != http.StatusOK {
			t.Errorf("GET %s: status %d, want %d", address, recorder.Code, http.StatusOK)
		}
		if body := recorder.Body.String(); !strings.Contains(body, "<") {
			t.Errorf("GET %s: answered %q, want HTML", address, body)
		}
	}
}

// Do not cache the HTML page: it may reference an outdated JavaScript bundle.
func TestHandler_HTMLHasNoStore(t *testing.T) {
	handler, err := Handler()
	if err != nil {
		t.Fatalf("Handler(): %v", err)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/runs", nil))
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control: %q, want %q", got, "no-store")
	}
}

// Vite includes content hashes in asset filenames.
func TestHandler_AssetsAreCacheable(t *testing.T) {
	const asset = "assets/app-123.js"
	handler := handler(fstest.MapFS{
		asset: {Data: []byte("console.log('ordos')")},
	})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/"+asset, nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /%s: status %d, want %d", asset, recorder.Code, http.StatusOK)
	}
	if got := recorder.Header().Get("Cache-Control"); !strings.Contains(got, "immutable") {
		t.Errorf("Cache-Control: %q, want it kept", got)
	}
}

func TestHandler_MissingAssetAndUnsupportedMethod(t *testing.T) {
	handler, err := Handler()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{http.MethodGet, "/assets/missing.js", http.StatusNotFound},
		{http.MethodPost, "/runs", http.StatusMethodNotAllowed},
		{http.MethodGet, "/index.html", http.StatusOK},
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(tc.method, tc.path, nil))
		if response.Code != tc.status {
			t.Errorf("%s %s: status %d, want %d", tc.method, tc.path, response.Code, tc.status)
		}
		if tc.path == "/index.html" && response.Header().Get("Cache-Control") != "no-store" {
			t.Error("index.html must not be cached")
		}
	}
}
