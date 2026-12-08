//go:build integration

package api_test

import (
	"net/http"
	"testing"
)

func TestLoginAdmissionReturnsRetryAfter(t *testing.T) {
	server, _ := authenticationAPI(t)
	// The fixture clock is fixed: verification time cannot refill admission credit.
	for attempt := range 6 {
		response := authRequest(t, server, http.MethodPost, "/auth/login", `{"id":"missing","password":"incorrect"}`, map[string]string{"Origin": testOrigin})
		want := http.StatusForbidden
		if attempt == 5 {
			want = http.StatusTooManyRequests
		}
		if response.Code != want {
			t.Fatalf("attempt %d: status=%d body=%s", attempt+1, response.Code, response.Body)
		}
		if want == http.StatusTooManyRequests && response.Header().Get("Retry-After") != "5" {
			t.Fatalf("missing retry delay: %v", response.Header())
		}
	}
}
