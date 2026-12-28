package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"code.kilantis.com/ordos/internal/conversations"
	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/worker"
)

// This client authenticates each worker API request with the job token and
// execution ID. It makes one attempt per call; execution or the subcommand owns
// retries so job progress can pause along with unavailable log delivery.
// Permanent HTTP refusals wrap worker.ErrPermanentRejection, allowing callers
// to distinguish them from transient outages without interpreting HTTP details.

// maxRefusalBytes bounds error-body diagnostics. The 4 KiB policy retains short
// API messages while limiting unexpected proxy pages copied into job logs.
const maxRefusalBytes = 4 << 10

// Bound connection setup and response inactivity, not total transfer duration.
// Final reporting uses contexts without cancellation, so stalled calls need
// their own bounds to return and allow retry after a server restart.
const (
	// connectionTimeout limits connection and TLS setup to 30 seconds, allowing
	// failed connections to return to the retry loop.
	connectionTimeout = 30 * time.Second
	// responseIdleTimeout allows one minute for headers or between body reads.
	// This policy balances slow/busy servers against detecting stalled responses.
	responseIdleTimeout = time.Minute
)

// host is an authenticated worker API client for one execution.
type host struct {
	credentialMu sync.Mutex
	refreshToken string
	renewedToken string
	tokenExpiry  time.Time
	client       *http.Client
	server       string
	token        string
	execution    string
	// idleTimeout bounds response-body inactivity, configurable in tests.
	idleTimeout time.Duration
}

// newHost clones the default transport to preserve environment proxy support,
// HTTP/2, idle-connection expiry and Expect-Continue handling, then applies worker
// timeouts. A zero-value custom transport would omit those defaults.
// The launcher's CA and verification override apply to all worker requests.
func newHost(config environment) (*host, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// Keep the dialer's default TCP keep-alive behavior.
	dialer := &net.Dialer{Timeout: connectionTimeout}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		connection, err := dialer.DialContext(ctx, network, address)
		if err != nil {
			return nil, err
		}
		return &writeTimeoutConn{Conn: connection, timeout: responseIdleTimeout}, nil
	}
	transport.TLSHandshakeTimeout = connectionTimeout
	transport.ResponseHeaderTimeout = responseIdleTimeout
	tlsConfig, err := verification(config)
	if err != nil {
		return nil, err
	}
	transport.TLSClientConfig = tlsConfig
	return &host{
		client:       &http.Client{Transport: transport},
		server:       config.server,
		token:        config.token,
		refreshToken: config.refreshToken,
		execution:    config.execution,
		idleTimeout:  responseIdleTimeout,
	}, nil
}

// verification adds the supplied CA to system trust unless verification is
// explicitly disabled. Without either setting, Go uses system trust.
func verification(config environment) (*tls.Config, error) {
	if config.insecure {
		return &tls.Config{InsecureSkipVerify: true}, nil
	}
	if config.caPEM == "" {
		return nil, nil
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM([]byte(config.caPEM)) {
		return nil, fmt.Errorf("%s contains no usable certificate", caPEMVariable)
	}
	return &tls.Config{RootCAs: pool}, nil
}

// Each write gets a fresh deadline. A progressing upload can take arbitrarily
// long, but a peer that stops reading cannot retain the request indefinitely.
type writeTimeoutConn struct {
	net.Conn
	timeout time.Duration
}

func (c *writeTimeoutConn) Write(data []byte) (int, error) {
	if err := c.Conn.SetWriteDeadline(time.Now().Add(c.timeout)); err != nil {
		return 0, err
	}
	return c.Conn.Write(data)
}

// Manifest fetches the job specification.
func (h *host) Manifest(ctx context.Context) (protocol.Job, error) {
	request, err := h.newRequest(ctx, http.MethodGet, "manifest", nil, nil)
	if err != nil {
		return protocol.Job{}, err
	}
	response, err := h.send(request)
	if err != nil {
		return protocol.Job{}, err
	}
	defer response.Body.Close()
	var job protocol.Job
	if err := json.NewDecoder(response.Body).Decode(&job); err != nil {
		return protocol.Job{}, fmt.Errorf("decoding job manifest: %w", err)
	}
	return job, nil
}

// Resources opens the archive of the job's resources.
func (h *host) Resources(ctx context.Context) (io.ReadCloser, error) {
	request, err := h.newRequest(ctx, http.MethodGet, "manifest/resources", nil, nil)
	if err != nil {
		return nil, err
	}
	response, err := h.send(request)
	if err != nil {
		return nil, err
	}
	return response.Body, nil
}

// Log uploads a batch of job output.
func (h *host) Log(ctx context.Context, batch protocol.Batch) error {
	return h.finish(h.sendJSON(ctx, "records", batch))
}

// Converse uploads messages of an agent's conversation.
func (h *host) Converse(ctx context.Context, batch conversations.Batch) error {
	return h.finish(h.sendJSON(ctx, "conversations", batch))
}

// ReportOutcome sends the job outcome.
func (h *host) ReportOutcome(ctx context.Context, outcome protocol.Outcome) error {
	return h.finish(h.sendJSON(ctx, "outcome", outcome))
}

// Act reports an action from the `ordosw output action` subcommand.
func (h *host) Act(ctx context.Context, action protocol.Action) error {
	return h.finish(h.sendJSON(ctx, "output/action", action))
}

// newRequest binds the request path and token to this execution.
func (h *host) newRequest(ctx context.Context, method, call string, query url.Values, body io.Reader) (*http.Request, error) {
	at := h.server + "/api/v1/jobRuns/" + url.PathEscape(h.execution) + "/" + call
	if len(query) > 0 {
		at += "?" + query.Encode()
	}
	request, err := http.NewRequestWithContext(ctx, method, at, body)
	if err != nil {
		return nil, fmt.Errorf("building %s %s request: %w", method, at, err)
	}
	token, err := h.accessToken(ctx)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	return request, nil
}

// sendJSON posts a JSON payload with no retries.
func (h *host) sendJSON(ctx context.Context, call string, payload any) (*http.Response, error) {
	written, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encoding %s request: %w", call, err)
	}
	request, err := h.newRequest(ctx, http.MethodPost, call, nil, bytes.NewReader(written))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	return h.send(request)
}

// send returns successful responses with an open body; all other statuses are
// errors. The body timeout resets whenever a read returns bytes, allowing long
// transfers while interrupting stalls so callers can retry.
func (h *host) send(request *http.Request) (*http.Response, error) {
	// Canceling the request interrupts an in-progress body read. Transfer
	// cancellation ownership to the body wrapper only after a response arrives.
	ctx, cancel := context.WithCancel(request.Context())
	response, err := h.client.Do(request.WithContext(ctx))
	if err != nil {
		cancel()
		return nil, fmt.Errorf("calling project API: %w", err)
	}
	response.Body = newIdleTimeoutBody(response.Body, h.idleTimeout, cancel)
	if response.StatusCode < 200 || response.StatusCode > 299 {
		defer response.Body.Close()
		return nil, refusalOf(response, strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer "), h.refreshToken)
	}
	return response, nil
}

// idleTimeoutBody cancels the request when no body bytes are read before timeout.
type idleTimeoutBody struct {
	body    io.ReadCloser
	timeout time.Duration
	timer   *time.Timer
	cancel  context.CancelFunc
}

// newIdleTimeoutBody starts the inactivity timer when headers arrive.
func newIdleTimeoutBody(body io.ReadCloser, timeout time.Duration, cancel context.CancelFunc) *idleTimeoutBody {
	return &idleTimeoutBody{body: body, timeout: timeout, timer: time.AfterFunc(timeout, cancel), cancel: cancel}
}

func (s *idleTimeoutBody) Read(buffer []byte) (int, error) {
	read, err := s.body.Read(buffer)
	if read > 0 {
		s.timer.Reset(s.timeout)
	}
	return read, err
}

// Close stops the timer, closes the body and cancels the request.
func (s *idleTimeoutBody) Close() error {
	s.timer.Stop()
	err := s.body.Close()
	s.cancel()
	return err
}

// sendMissable behaves like send, except a 404 response is reported as a
// clean miss (nil response, nil error) instead of an error. Callers that can
// themselves distinguish "nothing here" from a real failure, such as a cache
// pull, use this instead of send.
func (h *host) sendMissable(request *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithCancel(request.Context())
	response, err := h.client.Do(request.WithContext(ctx))
	if err != nil {
		cancel()
		return nil, fmt.Errorf("calling project API: %w", err)
	}
	response.Body = newIdleTimeoutBody(response.Body, h.idleTimeout, cancel)
	if response.StatusCode == http.StatusNotFound {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxRefusalBytes))
		response.Body.Close()
		cancel()
		return nil, nil
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		defer response.Body.Close()
		return nil, refusalOf(response, strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer "), h.refreshToken)
	}
	return response, nil
}

// finish closes a response whose body the caller does not need.
func (h *host) finish(response *http.Response, err error) error {
	if err != nil {
		return err
	}
	// Drain small responses to permit connection reuse, with a bounded read.
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxRefusalBytes))
	response.Body.Close()
	return nil
}

// refusalOf decodes API error codes/messages and marks permanent failures.
// Unexpected response formats, such as proxy errors, retain a bounded raw body.
func refusalOf(response *http.Response, credentials ...string) error {
	// Read enough extra bytes to mask a credential crossing the diagnostic
	// boundary before truncating. The response remains bounded.
	extra := 0
	for _, credential := range credentials {
		extra = max(extra, len(credential))
	}
	body, _ := io.ReadAll(io.LimitReader(response.Body, int64(maxRefusalBytes+extra)))
	diagnostic := string(body)
	for _, credential := range credentials {
		if credential != "" {
			diagnostic = strings.ReplaceAll(diagnostic, credential, "[redacted]")
		}
	}
	if len(diagnostic) > maxRefusalBytes {
		diagnostic = diagnostic[:maxRefusalBytes]
	}
	body = []byte(diagnostic)
	var failure struct {
		Code    string `json:"errorCode"`
		Message string `json:"message"`
	}
	text := strings.TrimSpace(string(body))
	if text == "" {
		// HEAD responses carry no body.
		text = http.StatusText(response.StatusCode)
	}
	refused := fmt.Errorf("project HTTP %d: %s", response.StatusCode, text)
	if json.Unmarshal(body, &failure) == nil && failure.Message != "" {
		refused = fmt.Errorf("project HTTP %d %s: %s", response.StatusCode, failure.Code, failure.Message)
	}
	if !isRetryableStatus(response.StatusCode) {
		refused = fmt.Errorf("%w: %w", refused, worker.ErrPermanentRejection)
	}
	return &refusal{status: response.StatusCode, code: failure.Code, err: refused}
}

// refusal is an unsuccessful API response. Its message keeps the server's
// diagnostic; its status lets commands recognise a missing resource.
type refusal struct {
	status int
	code   string
	err    error
}

func (r *refusal) Error() string { return r.err.Error() }
func (r *refusal) Unwrap() error { return r.err }

// isNotFound reports whether the API answered that the addressed resource does
// not exist. Permission refusals and other failures are not matched.
func isNotFound(err error) bool {
	var refused *refusal
	return errors.As(err, &refused) && refused.status == http.StatusNotFound
}

// errorCode returns the API's stable code of a refusal, if it has one.
func errorCode(err error) string {
	var refused *refusal
	if errors.As(err, &refused) {
		return refused.code
	}
	return ""
}

// isRetryableStatus treats server failures, rate limiting and request timeouts
// as transient. Other refusals stop retries: repeating an expired token,
// oversized body or undeclared key would only consume a slot until job timeout.
func isRetryableStatus(status int) bool {
	switch status {
	case http.StatusRequestTimeout, http.StatusTooManyRequests:
		return true
	}
	return status >= 500
}
