// Package oidcclient authenticates browsers against a configured OpenID provider.
package oidcclient

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const Callback = "/api/v1/auth/oidc/callback"
const Lifetime = 5 * time.Minute

type Config struct {
	Issuer, ClientID, Secret, CAFile string
	Users                            map[string]string
}

type transaction struct {
	state, nonce, verifier, next string
	expires                      time.Time
}

type Client struct {
	config    Config
	http      *http.Client
	discovery sync.Mutex
	logoutURL string
	oauth     oauth2.Config
	verifier  *oidc.IDTokenVerifier
	mu        sync.Mutex
	pending   map[string]transaction
}

func HTTPS(address string) bool {
	u, err := url.Parse(address)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && !strings.ContainsAny(address, "?#")
}

func New(config *Config, origin string) (*Client, error) {
	if config == nil {
		return nil, nil
	}
	if !HTTPS(config.Issuer) || !HTTPS(origin) || config.ClientID == "" || config.Secret == "" || len(config.Users) == 0 {
		return nil, errors.New("incomplete or invalid OIDC configuration")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if config.CAFile != "" {
		pem, err := os.ReadFile(config.CAFile)
		if err != nil {
			return nil, err
		}
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(pem) {
			return nil, errors.New("invalid OIDC CA bundle")
		}
		tr.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	}
	return &Client{
		config: *config,
		http: &http.Client{
			Timeout:       10 * time.Second,
			Transport:     boundedTransport{tr},
			CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("OIDC redirect refused") },
		},
		oauth: oauth2.Config{
			ClientID:     config.ClientID,
			ClientSecret: config.Secret,
			RedirectURL:  origin + Callback,
			Scopes:       []string{oidc.ScopeOpenID},
		},
		pending: make(map[string]transaction),
	}, nil
}

type boundedTransport struct{ http.RoundTripper }

func (t boundedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" {
		return nil, errors.New("OIDC requires HTTPS")
	}
	res, err := t.RoundTripper.RoundTrip(req)
	if err == nil {
		res.Body = struct {
			io.Reader
			io.Closer
		}{io.LimitReader(res.Body, 1<<20), res.Body}
	}
	return res, err
}

// Discovery is lazy so an unavailable issuer cannot block local login at startup.
func (c *Client) discover(ctx context.Context) error {
	c.discovery.Lock()
	defer c.discovery.Unlock()
	if c.verifier != nil {
		return nil
	}
	ctx = oidc.ClientContext(ctx, c.http)
	p, err := oidc.NewProvider(ctx, c.config.Issuer)
	if err != nil {
		return err
	}
	endpoint := p.Endpoint()
	if !HTTPS(endpoint.AuthURL) || !HTTPS(endpoint.TokenURL) {
		return errors.New("invalid OIDC endpoints")
	}
	endpoint.AuthStyle = oauth2.AuthStyleInHeader
	c.oauth.Endpoint = endpoint
	var metadata struct {
		EndSession string `json:"end_session_endpoint"`
	}
	if p.Claims(&metadata) == nil && HTTPS(metadata.EndSession) {
		q := url.Values{
			"client_id":                {c.config.ClientID},
			"post_logout_redirect_uri": {strings.TrimSuffix(c.oauth.RedirectURL, Callback) + "/sign-in"},
		}
		c.logoutURL = metadata.EndSession + "?" + q.Encode()
	}
	c.verifier = p.VerifierContext(ctx, &oidc.Config{ClientID: c.config.ClientID})
	return nil
}

func (c *Client) Begin(ctx context.Context, next string, reauthenticate bool, now time.Time) (string, string, error) {
	if err := c.discover(ctx); err != nil {
		return "", "", err
	}
	if _, err := url.ParseRequestURI(next); err != nil || next != "/cli-login" && !strings.HasPrefix(next, "/cli-login?") {
		next = "/"
	}
	tx := transaction{
		state: rand.Text(), nonce: rand.Text(), verifier: oauth2.GenerateVerifier(),
		next: next, expires: now.Add(Lifetime),
	}
	cookie := rand.Text()
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, v := range c.pending {
		if !now.Before(v.expires) {
			delete(c.pending, key)
		}
	}
	if len(c.pending) >= 4096 {
		return "", "", errors.New("too many pending logins")
	}
	c.pending[cookie] = tx
	options := []oauth2.AuthCodeOption{oidc.Nonce(tx.nonce), oauth2.S256ChallengeOption(tx.verifier)}
	if reauthenticate {
		options = append(options, oauth2.SetAuthURLParam("prompt", "login"))
	}
	return c.oauth.AuthCodeURL(tx.state, options...), cookie, nil
}

var errInvalid = errors.New("invalid OIDC login")

// Complete consumes the transaction before exchanging the code. The cookie
// and state are independent so the redirect alone cannot transfer a login.
func (c *Client) Complete(ctx context.Context, cookie, state, code, issuer string, now time.Time) (string, string, error) {
	c.mu.Lock()
	tx, ok := c.pending[cookie]
	if ok && tx.state == state {
		delete(c.pending, cookie)
	}
	c.mu.Unlock()
	if !ok || tx.state != state || !now.Before(tx.expires) || code == "" || issuer != "" && issuer != c.config.Issuer {
		return "", "", errInvalid
	}
	ctx = oidc.ClientContext(ctx, c.http)
	token, err := c.oauth.Exchange(ctx, code, oauth2.VerifierOption(tx.verifier))
	if err != nil {
		return "", "", errInvalid
	}
	raw, _ := token.Extra("id_token").(string)
	id, err := c.verifier.Verify(ctx, raw)
	if err != nil || id.Issuer != c.config.Issuer || id.Nonce != tx.nonce || id.Subject == "" || id.IssuedAt.IsZero() || id.IssuedAt.After(now.Add(time.Minute)) {
		return "", "", errInvalid
	}
	var claims struct {
		AuthorizedParty string `json:"azp"`
	}
	if id.Claims(&claims) != nil || (len(id.Audience) > 1 || claims.AuthorizedParty != "") && claims.AuthorizedParty != c.config.ClientID {
		return "", "", errInvalid
	}
	user := c.config.Users[id.Subject]
	if user == "" {
		return "", "", errInvalid
	}
	return user, tx.next, nil
}

// LogoutURL returns the optional RP-initiated logout destination. Failure to
// discover the provider must never prevent revocation of a local session.
func (c *Client) LogoutURL(ctx context.Context) string {
	if c.discover(ctx) != nil {
		return ""
	}
	return c.logoutURL
}
