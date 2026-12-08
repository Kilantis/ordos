package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/execution/protocol"
)

// accessToken refreshes before sending any request, including standalone ordosw
// subcommands. The initial environment token remains unchanged for log masking.
func (h *host) accessToken(ctx context.Context) (string, error) {
	if h.refreshToken == "" {
		return h.token, nil
	}
	h.credentialMu.Lock()
	defer h.credentialMu.Unlock()
	if h.renewedToken != "" && time.Now().Add(time.Minute).Before(h.tokenExpiry) {
		return h.renewedToken, nil
	}
	body, err := json.Marshal(struct {
		RefreshToken string `json:"refreshToken"`
	}{h.refreshToken})
	if err != nil {
		return "", err
	}
	address := h.server + "/api/v1/jobRuns/" + url.PathEscape(h.execution) + "/token"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("building credential renewal request")
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := h.send(request)
	if err != nil {
		return "", fmt.Errorf("renewing job credentials: %w", maskCredentialError(err, h.refreshToken))
	}
	defer response.Body.Close()
	var issued protocol.JobToken
	if err := json.NewDecoder(io.LimitReader(response.Body, 128<<10)).Decode(&issued); err != nil {
		return "", fmt.Errorf("invalid credential renewal response")
	}
	if issued.Token == "" || !time.Now().Before(issued.ExpiresAt) {
		return "", fmt.Errorf("credential renewal returned an expired or empty token")
	}
	h.renewedToken, h.tokenExpiry = issued.Token, issued.ExpiresAt
	return h.renewedToken, nil
}

type credentialError struct {
	message string
	cause   error
}

func (e credentialError) Error() string { return e.message }
func (e credentialError) Unwrap() error { return e.cause }

// A proxy may echo request credentials in an error page before the worker has
// loaded its log redactor. Keep retry classification without exposing the value.
func maskCredentialError(err error, secret string) error {
	if err == nil || secret == "" || !strings.Contains(err.Error(), secret) {
		return err
	}
	return credentialError{message: strings.ReplaceAll(err.Error(), secret, "[redacted]"), cause: err}
}

// keepCredentialsActive also covers commands which produce no output for days.
// Renewal failures do not change command outcomes; later requests can retry.
func (h *host) keepCredentialsActive(ctx context.Context) func() {
	if h.refreshToken == "" {
		return func() {}
	}
	renewal, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-renewal.Done():
				return
			case <-ticker.C:
				_, _ = h.accessToken(renewal)
			}
		}
	}()
	return func() { cancel(); <-done }
}
