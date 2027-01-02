package ordoscli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"code.kilantis.com/ordos/internal/api"
)

// userAPI shares the server's version constant to keep route prefixes aligned.
const userAPI = "/api/v" + api.Version

// maxRefusalBytes limits memory used by unexpected error bodies, such as proxy
// pages. The 64 KiB policy leaves room for API validation errors containing many
// field violations; responses above it may be truncated mid-JSON.
const maxRefusalBytes = 64 << 10

// Bearer authentication header and prefix.
const (
	authorizationHeader = "Authorization"
	bearerScheme        = "Bearer "
)

// client calls the user API with an optional bearer credential.
type client struct {
	// server is the API server's base address.
	server          string
	profile         string
	profileResolved bool
	refreshToken    string
	// jobToken makes the client act as the running job whose token it returns.
	jobToken func(context.Context) (string, error)
	// An empty token permits unauthenticated routes such as health.
	token         string
	credentials   string
	authMu        sync.Mutex
	accessToken   string
	accessExpires time.Time
	// ca is a CA file to trust in addition to the system store, resolved from
	// --ca, ORDOS_CA_FILE or a named profile, in that precedence. Empty keeps the
	// system store as the sole source of trust.
	ca                string
	transportResolved bool
	ignoreCertificate bool
	// Track an explicit false so it can override a saved true.
	ignoreCertificateSet bool
	// Tests replace web's transport to inspect requests without opening sockets.
	web *http.Client
}

// declare registers --server globally and on each subcommand so either position works.
func (c *client) declare(fs *flag.FlagSet) {
	if c.jobToken != nil {
		return
	}
	fs.StringVar(&c.profile, "profile", c.profile, "use connection profile `NAME`")
	fs.StringVar(&c.profile, "p", c.profile, "use connection profile `NAME`")
	fs.StringVar(&c.server, "server", c.server, "server `URL` (overrides "+serverEnv+")")
	fs.StringVar(&c.credentials, "credentials", c.credentials, "service credential `FILE` (overrides "+credentialsEnv+")")
	fs.StringVar(&c.ca, "ca", c.ca, "CA `FILE` to trust in addition to the system store (overrides "+caFileEnv+")")
	fs.BoolFunc("ignore-certificate", "disable server certificate verification (overrides profile)", func(value string) error {
		enabled, err := strconv.ParseBool(value)
		if err != nil {
			return err
		}
		c.ignoreCertificate, c.ignoreCertificateSet = enabled, true
		return nil
	})
}

// call sends one request and decodes its response into result when nonnil.
// API failures preserve their code, arguments and details for error display.
func (c *client) call(ctx context.Context, method string, at []string, query url.Values, sent, result any) error {
	return c.callWithHeaders(ctx, method, at, query, sent, result, nil)
}

func (c *client) callWithHeaders(ctx context.Context, method string, at []string, query url.Values, sent, result any, headers http.Header) error {
	address, err := c.address(at, query)
	if err != nil {
		return err
	}
	var body io.Reader
	if sent != nil {
		written, err := json.Marshal(sent)
		if err != nil {
			return fmt.Errorf("encoding %s %s request: %w", method, address, err)
		}
		body = bytes.NewReader(written)
	}
	request, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return fmt.Errorf("composing %s %s: %w", method, address, err)
	}
	for name, values := range headers {
		for _, value := range values {
			request.Header.Add(name, value)
		}
	}
	request.Header.Set("Accept", "application/json")
	if sent != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if err := c.authorize(request); err != nil {
		return err
	}
	if err := c.ensureTransport(); err != nil {
		return err
	}
	response, err := c.web.Do(request)
	if err != nil {
		return fmt.Errorf("calling %s %s: %w", method, address, err)
	}
	defer response.Body.Close()
	if response.StatusCode >= http.StatusMultipleChoices {
		return refusalOf(response)
	}
	if result == nil {
		return nil
	}
	if err := json.NewDecoder(response.Body).Decode(result); err != nil {
		return fmt.Errorf("decoding %s %s response: %w", method, address, err)
	}
	return nil
}

// address escapes each path segment so an identifier cannot introduce another route.
func (c *client) address(at []string, query url.Values) (string, error) {
	if err := c.resolveProfile(); err != nil {
		return "", err
	}
	server, err := url.Parse(c.server)
	if err != nil || (server.Scheme != "http" && server.Scheme != "https") || server.Hostname() == "" || server.User != nil || strings.Contains(c.server, "#") || server.RawQuery != "" || server.ForceQuery {
		return "", fmt.Errorf("invalid server URL in %s or --server", serverEnv)
	}
	written := strings.TrimSuffix(c.server, "/") + userAPI
	for _, segment := range at {
		written += "/" + url.PathEscape(segment)
	}
	if len(query) > 0 {
		written += "?" + query.Encode()
	}
	return written, nil
}

// refusalOf decodes an API failure. Unexpected or empty bodies retain HTTP
// status and bounded diagnostics so a failed call cannot appear successful.
func refusalOf(response *http.Response) error {
	body, err := io.ReadAll(io.LimitReader(response.Body, maxRefusalBytes))
	if err != nil {
		return fmt.Errorf("reading HTTP %s error response: %w", response.Status, err)
	}
	var refused api.Failure
	// Accept unknown codes from newer servers; their messages remain useful.
	if err := json.Unmarshal(body, &refused); err != nil || refused.ErrorCode == "" {
		return fmt.Errorf("invalid API error response (%s): %s", response.Status, cut(string(body)))
	}
	return &refused
}

// showRefusal combines a stable code-based summary with server diagnostics.
// Message wording affects display only, never client control flow.
func showRefusal(err error) string {
	var refused *api.Failure
	if !errors.As(err, &refused) {
		return oneLine(err.Error())
	}
	shown := failureSummary(refused)
	if correct := correctionOf(refused); correct != "" {
		shown += ": " + correct
	}
	// Keep what the command said around the server's answer.
	if before, after, found := strings.Cut(err.Error(), refused.Message); found && refused.Message != "" {
		shown = before + shown + after
	}
	return oneLine(shown)
}

// failureSummary summarizes known codes and preserves unknown codes from newer servers.
func failureSummary(refused *api.Failure) string {
	switch refused.ErrorCode {
	case api.InvalidArgument:
		return "invalid request"
	case api.NotFound:
		return "resource not found"
	case api.MethodNotAllowed:
		return "method not allowed"
	case api.Forbidden:
		return "access denied"
	case api.InsufficientPermission:
		if want := refused.Args["permission"]; want != "" {
			return "missing permission: " + want
		}
		return "insufficient permission"
	case api.Conflict:
		return "operation conflicts with current state"
	case api.RevisionConflict:
		return "changed since it was read"
	case api.AlreadyExists:
		return "already exists"
	case api.PreconditionRequired:
		return "a version is required"
	case api.IndexUnavailable:
		return "search index unavailable"
	case api.RateLimited:
		if wait := waitOf(refused); wait > 0 {
			return fmt.Sprintf("rate limited; retry after %d seconds", wait)
		}
		return "rate limited"
	case api.Internal:
		return "internal server error; check the server log"
	}
	return string(refused.ErrorCode)
}

// correctionOf joins field violations, falling back to the server message.
func correctionOf(refused *api.Failure) string {
	var corrections []string
	for _, detail := range refused.Details {
		if detail.Type != api.OfFieldViolations {
			continue
		}
		for _, violation := range detail.Violations {
			if violation.Field == "" {
				corrections = append(corrections, violation.Description)
				continue
			}
			corrections = append(corrections, "field "+violation.Field+": "+violation.Description)
		}
	}
	if len(corrections) > 0 {
		return strings.Join(corrections, "; ")
	}
	return oneLine(refused.Message)
}

// waitOf returns the server's retry delay in seconds, or zero if absent.
func waitOf(refused *api.Failure) int {
	for _, detail := range refused.Details {
		if detail.Type == api.OfRetryInfo {
			return detail.RetryAfterSeconds
		}
	}
	return 0
}
