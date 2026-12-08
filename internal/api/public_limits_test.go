package api

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestLoginSourceIsolationAndExpiry(t *testing.T) {
	now := time.Unix(100, 0)
	limits := newPublicLimits(func() time.Time { return now })
	calls := 0
	handler := limits.middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; w.WriteHeader(204) }))
	request := func(address, forwarded string) int {
		r := httptest.NewRequest(http.MethodPost, userRoutes+"/auth/login", nil)
		r.RemoteAddr = address
		r.Header.Set("X-Forwarded-For", forwarded)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, r)
		return response.Code
	}
	for range 5 {
		if status := request("192.0.2.1:1234", ""); status != 204 {
			t.Fatal(status)
		}
	}
	if status := request("192.0.2.1:5678", "192.0.2.2"); status != 429 {
		t.Fatal(status)
	}
	if status := request("192.0.2.2:5678", "192.0.2.1"); status != 204 {
		t.Fatal(status)
	}
	if calls != 6 {
		t.Fatal(calls)
	}
	now = now.Add(5 * time.Second)
	if status := request("192.0.2.1:5678", ""); status != 204 {
		t.Fatal(status)
	}
	for i := range maxLoginSources {
		limits.login[string(rune(i))+".example"] = loginCredit{updated: now}
	}
	if limits.allowLogin("new-peer") {
		t.Fatal("unbounded source state")
	}
	now = now.Add(25 * time.Second)
	if !limits.allowLogin("new-peer") || len(limits.login) != 1 {
		t.Fatal("expired sources were retained")
	}
}

func TestWorkerDownloadsLimitOnePeerUntilResponseFinishes(t *testing.T) {
	limits := newPublicLimits(time.Now)
	entered := make(chan struct{}, 17)
	release := make(chan struct{})
	handler := limits.middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		<-release
		w.WriteHeader(204)
	}))
	var workers sync.WaitGroup
	request := func(address string) int {
		r := httptest.NewRequest(http.MethodGet, userRoutes+"/workers/amd64", nil)
		r.RemoteAddr = address
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, r)
		return response.Code
	}
	for range 16 {
		workers.Go(func() {
			if status := request("192.0.2.1:1234"); status != 204 {
				t.Errorf("status=%d", status)
			}
		})
		<-entered
	}
	if status := request("192.0.2.1:5678"); status != 429 {
		t.Fatal(status)
	}
	workers.Go(func() {
		if status := request("192.0.2.2:1234"); status != 204 {
			t.Errorf("status=%d", status)
		}
	})
	<-entered
	close(release)
	workers.Wait()
	if len(limits.downloads) != 0 {
		t.Fatal("finished transfers retained source state")
	}
	if status := request("192.0.2.1:1234"); status != 204 {
		t.Fatal(status)
	}
}
