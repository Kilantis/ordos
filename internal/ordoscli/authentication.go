package ordoscli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"golang.org/x/crypto/bcrypt"
)

// authorize renews user or service access before issuing a request, including streamed
// uploads. It never retries a partially transmitted body after authentication.
func (c *client) authorize(request *http.Request) error {
	if c.jobToken != nil {
		token, err := c.jobToken(request.Context())
		if err != nil {
			return err
		}
		request.Header.Set(authorizationHeader, bearerScheme+token)
		return nil
	}
	if err := c.resolveProfile(); err != nil {
		return err
	}
	if c.refreshToken != "" {
		c.authMu.Lock()
		defer c.authMu.Unlock()
		if c.accessToken == "" || !time.Now().Add(30*time.Second).Before(c.accessExpires) {
			anonymous := &client{server: c.server, web: c.web, ca: c.ca, ignoreCertificate: c.ignoreCertificate, profileResolved: true}
			var login access.CLILogin
			if err := anonymous.call(request.Context(), "POST", []string{"auth", "cli", "refresh"}, nil, map[string]string{"refreshToken": c.refreshToken}, &login); err != nil {
				return fmt.Errorf("refresh CLI access (if expired, use logout --local then login): %w", err)
			}
			if login.AccessToken == "" || !login.Expires.After(time.Now()) {
				return fmt.Errorf("server returned invalid CLI access")
			}
			c.accessToken = login.AccessToken
			c.accessExpires = login.Expires
		}
		request.Header.Set(authorizationHeader, bearerScheme+c.accessToken)
		return nil
	}

	if c.credentials == "" {
		if c.token != "" {
			request.Header.Set(authorizationHeader, bearerScheme+c.token)
		}
		return nil
	}
	c.authMu.Lock()
	defer c.authMu.Unlock()
	if c.accessToken == "" || !time.Now().Add(30*time.Second).Before(c.accessExpires) {
		file, err := os.Open(c.credentials)
		if err != nil {
			return fmt.Errorf("open service credential file: %w", err)
		}
		var credentials access.ServiceCredentials
		decoder := json.NewDecoder(io.LimitReader(file, 16384))
		decoder.DisallowUnknownFields()
		err = decoder.Decode(&credentials)
		if err == nil && decoder.Decode(new(any)) != io.EOF {
			err = fmt.Errorf("credential file must contain one JSON object")
		}
		file.Close()
		if err != nil {
			return fmt.Errorf("invalid service credential file")
		}
		audience := strings.TrimSuffix(c.server, "/")
		assertion, err := credentials.Assertion(audience, time.Now())
		if err != nil {
			return err
		}
		anonymous := &client{server: c.server, web: c.web, ca: c.ca, ignoreCertificate: c.ignoreCertificate, profileResolved: true}
		var response struct {
			AccessToken string    `json:"accessToken"`
			Expires     time.Time `json:"expires"`
		}
		if err := anonymous.call(request.Context(), http.MethodPost, []string{"auth", "token"}, nil, map[string]string{"assertion": assertion}, &response); err != nil {
			return fmt.Errorf("exchange service credentials: %w", err)
		}
		if response.AccessToken == "" || !response.Expires.After(time.Now()) {
			return fmt.Errorf("server returned an empty or expired access token")
		}
		c.accessToken = response.AccessToken
		c.accessExpires = response.Expires
	}
	request.Header.Set(authorizationHeader, bearerScheme+c.accessToken)
	return nil
}

func hashPassword(_ context.Context, _ *client, out io.Writer, p *parser) error {
	if _, err := p.read(0); err != nil {
		return err
	}
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, 75))
	if err != nil {
		return err
	}
	if len(raw) > 74 {
		return fmt.Errorf("password must contain 12 to 72 bytes")
	}
	password := strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r")
	if len(password) < 12 || len(password) > 72 {
		return fmt.Errorf("password must contain 12 to 72 bytes")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, string(hash))
	return err
}

func serviceAccessToken(ctx context.Context, c *client, out io.Writer, p *parser) error {
	if _, err := p.read(0); err != nil {
		return err
	}
	if err := c.resolveProfile(); err != nil {
		return err
	}
	if c.credentials == "" {
		return &mistyped{err: fmt.Errorf("--credentials or ORDOS_CREDENTIALS is required")}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.server, nil)
	if err != nil {
		return err
	}
	if err := c.authorize(request); err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, c.accessToken)
	return err
}

type identityCommands struct {
	kind   string
	create bool
}

func (i identityCommands) path() []string {
	if i.kind == "user" {
		return []string{"iam", "users"}
	}
	return []string{"iam", "serviceAccounts"}
}
func (i identityCommands) save(ctx context.Context, c *client, out io.Writer, p *parser) error {
	name := p.flags.String("name", "", "display name")
	enabled := p.flags.Bool("enabled", true, "allow the account to authenticate")
	var passwordFile string
	if i.kind == "user" && i.create {
		p.flags.StringVar(&passwordFile, "password-file", "", "read the user password from `FILE`")
	}
	named, err := p.read(1)
	if err != nil {
		return err
	}
	body := map[string]any{}
	p.flags.Visit(func(f *flag.Flag) {
		if f.Name == "name" {
			body["name"] = *name
		}
		if f.Name == "enabled" {
			body["enabled"] = *enabled
		}
	})
	if passwordFile != "" {
		body["password"], err = readPasswordFile(passwordFile)
		if err != nil {
			return err
		}
	}
	if i.kind == "user" && i.create && passwordFile == "" {
		return &mistyped{err: fmt.Errorf("--password-file is required")}
	}
	method := http.MethodPatch
	if i.create {
		method = http.MethodPost
	}
	return c.call(ctx, method, append(i.path(), named[0]), nil, body, nil)
}
func readPasswordFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, 75))
	if err != nil {
		return "", err
	}
	password := strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r")
	if len(password) < 12 || len(password) > 72 {
		return "", fmt.Errorf("password must contain 12 to 72 bytes")
	}
	return password, nil
}

func setUserPassword(ctx context.Context, c *client, out io.Writer, p *parser) error {
	file := p.flags.String("password-file", "", "read the new password from `FILE`")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	if *file == "" {
		return &mistyped{err: fmt.Errorf("--password-file is required")}
	}
	password, err := readPasswordFile(*file)
	if err != nil {
		return err
	}
	return c.call(ctx, http.MethodPost, []string{"iam", "users", named[0] + ":resetPassword"}, nil, map[string]string{"password": password}, nil)
}

func (i identityCommands) list(ctx context.Context, c *client, out io.Writer, p *parser) error {
	name := p.flags.String("name", "", "filter account IDs by `TEXT`")
	after := p.flags.String("after", "", "last identity from previous page")
	limit := p.flags.Int("limit", 50, "maximum identities per page")
	if _, err := p.read(0); err != nil {
		return err
	}
	return callDefinition(ctx, c, out, http.MethodGet, i.path(), url.Values{"name": {*name}, "after": {*after}, "limit": {strconv.Itoa(*limit)}}, nil)
}
func (i identityCommands) delete(ctx context.Context, c *client, out io.Writer, p *parser) error {
	named, err := p.read(1)
	if err != nil {
		return err
	}
	return c.call(ctx, http.MethodDelete, append(i.path(), named[0]), nil, nil, nil)
}

func generateServiceKey(ctx context.Context, c *client, out io.Writer, p *parser) error {
	output := p.flags.String("output", "", "new private credential `FILE`; existing files are refused")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	if *output == "" {
		return &mistyped{err: fmt.Errorf("--output is required")}
	}
	file, err := os.OpenFile(*output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	var result struct {
		Credentials access.ServiceCredentials `json:"credentials"`
	}
	if err = c.call(ctx, http.MethodPost, []string{"iam", "serviceAccounts", named[0], "keys"}, nil, map[string]string{"mode": "generate"}, &result); err != nil {
		file.Close()
		os.Remove(*output)
		return err
	}
	err = json.NewEncoder(file).Encode(result.Credentials)
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	_, err = fmt.Fprintln(out, *output)
	return err
}
func registerServiceKey(ctx context.Context, c *client, out io.Writer, p *parser) error {
	path := p.flags.String("file", "", "public Ed25519 PEM file")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	if *path == "" {
		return &mistyped{err: fmt.Errorf("--file is required")}
	}
	file, err := os.Open(*path)
	if err != nil {
		return err
	}
	raw, err := io.ReadAll(io.LimitReader(file, 4097))
	file.Close()
	if err != nil {
		return err
	}
	if len(raw) > 4096 {
		return fmt.Errorf("public key file exceeds 4096 bytes")
	}
	if _, err := access.ParseServicePublicKey(string(raw)); err != nil {
		return err
	}
	return callDefinition(ctx, c, out, http.MethodPost, []string{"iam", "serviceAccounts", named[0], "keys"}, nil, map[string]string{"mode": "register", "publicKey": string(raw)})
}
func listServiceKeys(ctx context.Context, c *client, out io.Writer, p *parser) error {
	after := p.flags.String("after", "", "last key from previous page")
	limit := p.flags.Int("limit", 50, "maximum keys per page")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	return callDefinition(ctx, c, out, http.MethodGet, []string{"iam", "serviceAccounts", named[0], "keys"}, url.Values{"after": {*after}, "limit": {strconv.Itoa(*limit)}}, nil)
}
func deleteServiceKey(ctx context.Context, c *client, out io.Writer, p *parser) error {
	named, err := p.read(2)
	if err != nil {
		return err
	}
	return c.call(ctx, http.MethodDelete, []string{"iam", "serviceAccounts", named[0], "keys", named[1]}, nil, nil, nil)
}
