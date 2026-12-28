package access

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	ErrLoginBusy         = errors.New("login admission limit reached")
	ErrCredentials       = errors.New("invalid or expired credentials")
	ErrNoIdentity        = errors.New("identity does not exist")
	ErrKeyExists         = errors.New("service key already exists")
	ErrIdentityExists    = errors.New("identity already exists")
	ErrInvalidIdentity   = errors.New("invalid identity")
	ErrLastAdministrator = errors.New("cannot remove the last administrator")
)

type Identity struct {
	ID       string       `json:"id"`
	PublicID string       `json:"publicId,omitempty"`
	Name     string       `json:"name"`
	Enabled  bool         `json:"enabled"`
	Kind     string       `json:"kind"`
	Roles    []Assignment `json:"roles"`
}

type IdentityPatch struct {
	Name    *string `json:"name,omitempty" maxLength:"200"`
	Enabled *bool   `json:"enabled,omitempty"`
}

// reservedPrincipals begin the principals that are not users.
var reservedPrincipals = []string{ServicePrincipalPrefix, FederationPrincipalPrefix, WorkflowPrincipalPrefix}

func CheckIdentityID(id string) error {
	if strings.ContainsAny(id, `/\`) || id == "." || id == ".." || slices.ContainsFunc(reservedPrincipals, func(prefix string) bool { return strings.HasPrefix(id, prefix) }) {
		return fmt.Errorf("%w: id must be a single path segment without a reserved principal prefix", ErrInvalidIdentity)
	}
	if strings.TrimSpace(id) != id || id == "" || len(id) > 200 || !utf8.ValidString(id) || strings.ContainsFunc(id, unicode.IsControl) {
		return fmt.Errorf("%w: id must contain 1 to 200 UTF-8 bytes without control characters or surrounding whitespace", ErrInvalidIdentity)
	}
	return nil
}

// SessionCSRF is recoverable from an authenticated HttpOnly cookie after a page
// reload, without exposing the cookie itself to browser scripts.
func SessionCSRF(token string) string {
	sum := sha256.Sum256([]byte("ordos-session-csrf:" + token))
	return tokenEncoding.EncodeToString(sum[:])
}

type Session struct {
	ID      string    `json:"id"`
	Account string    `json:"account"`
	Created time.Time `json:"created"`
	Expires time.Time `json:"expires"`
}

type Login struct {
	Session Session `json:"session"`
	Token   string  `json:"-"`
	CSRF    string  `json:"csrf,omitempty"`
}

type ServiceKey struct {
	ID        string `json:"id"`
	PublicKey string `json:"publicKey"`
}

func EncodeServicePublicKey(key ed25519.PublicKey) (string, error) {
	if len(key) != ed25519.PublicKeySize {
		return "", fmt.Errorf("publicKey must use Ed25519")
	}
	encoded, err := x509.MarshalPKIXPublicKey(key)
	if err != nil {
		return "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: encoded})), nil
}

// ServiceCredentials is a private credential file. The server stores only its public key.
type ServiceCredentials struct {
	PublicID   string `json:"publicId,omitempty"`
	JWKSURL    string `json:"jwksURL,omitempty"`
	Account    string `json:"account"`
	KeyID      string `json:"keyID"`
	PrivateKey string `json:"privateKey"`
}

func GenerateServiceCredentials(account, keyID string) (ServiceCredentials, string, error) {
	if account == "" || keyID == "" {
		return ServiceCredentials{}, "", fmt.Errorf("account and key ID are required")
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return ServiceCredentials{}, "", err
	}
	privateDER, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		return ServiceCredentials{}, "", err
	}
	publicPEM, err := EncodeServicePublicKey(public)
	if err != nil {
		return ServiceCredentials{}, "", err
	}
	return ServiceCredentials{Account: account, KeyID: keyID, PrivateKey: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateDER}))}, publicPEM, nil
}

func ParseServicePublicKey(encoded string) (ed25519.PublicKey, error) {
	block, rest := pem.Decode([]byte(encoded))
	if block == nil || block.Type != "PUBLIC KEY" || len(rest) != 0 {
		return nil, fmt.Errorf("publicKey must be one Ed25519 PUBLIC KEY PEM block")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("invalid public key")
	}
	key, ok := parsed.(ed25519.PublicKey)
	if !ok {
		return nil, fmt.Errorf("publicKey must use Ed25519")
	}
	return key, nil
}

type ServiceAssertion struct {
	Subject   string `json:"sub"`
	Audience  string `json:"aud"`
	IssuedAt  int64  `json:"iat"`
	ExpiresAt int64  `json:"exp"`
	ID        string `json:"jti"`
}

type serviceHeader struct {
	Algorithm string `json:"alg"`
	Type      string `json:"typ"`
	KeyID     string `json:"kid"`
}

// Assertion proves possession for one token exchange and expires after one minute.
func (c ServiceCredentials) Assertion(audience string, now time.Time) (string, error) {
	if c.Account == "" || c.KeyID == "" || audience == "" {
		return "", fmt.Errorf("account, key ID and audience are required")
	}
	block, rest := pem.Decode([]byte(c.PrivateKey))
	if block == nil || block.Type != "PRIVATE KEY" || len(rest) != 0 {
		return "", fmt.Errorf("invalid service private key PEM")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return "", fmt.Errorf("invalid service private key")
	}
	key, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return "", fmt.Errorf("service private key must use Ed25519")
	}
	id := make([]byte, 32)
	rand.Read(id)
	head, _ := json.Marshal(serviceHeader{"EdDSA", "JWT", c.KeyID})
	body, _ := json.Marshal(ServiceAssertion{c.Account, audience, now.Unix(), now.Add(time.Minute).Unix(), tokenEncoding.EncodeToString(id)})
	signed := tokenEncoding.EncodeToString(head) + "." + tokenEncoding.EncodeToString(body)
	return signed + "." + tokenEncoding.EncodeToString(ed25519.Sign(key, []byte(signed))), nil
}

// ReadServiceAssertion extracts a bounded, strictly decoded key selector. The
// returned claims are untrusted until VerifyServiceAssertion succeeds.
func ReadServiceAssertion(token string) (ServiceAssertion, string, error) {
	if len(token) > 8192 {
		return ServiceAssertion{}, "", ErrCredentials
	}
	head, body, _, ok := cut(token)
	var header serviceHeader
	var claims ServiceAssertion
	if !ok || decode(head, &header) != nil || decode(body, &claims) != nil || header.Algorithm != "EdDSA" || header.Type != "JWT" || header.KeyID == "" {
		return ServiceAssertion{}, "", ErrCredentials
	}
	return claims, header.KeyID, nil
}

func VerifyServiceAssertion(token, audience string, key ed25519.PublicKey, now time.Time) (ServiceAssertion, error) {
	if len(key) != ed25519.PublicKeySize {
		return ServiceAssertion{}, ErrCredentials
	}
	claims, _, err := ReadServiceAssertion(token)
	if err != nil {
		return ServiceAssertion{}, err
	}
	head, body, signature, _ := cut(token)
	sig, err := tokenEncoding.DecodeString(signature)
	if err != nil || !ed25519.Verify(key, []byte(head+"."+body), sig) {
		return ServiceAssertion{}, ErrCredentials
	}
	if claims.Subject == "" || claims.ID == "" || len(claims.ID) > 128 || claims.Audience != audience || claims.ExpiresAt <= now.Unix() || claims.IssuedAt > now.Add(30*time.Second).Unix() || claims.IssuedAt < now.Add(-2*time.Minute).Unix() || claims.ExpiresAt > claims.IssuedAt+120 || claims.ExpiresAt <= claims.IssuedAt {
		return ServiceAssertion{}, ErrCredentials
	}
	return claims, nil
}
