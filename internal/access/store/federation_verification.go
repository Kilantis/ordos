package store

import (
	"code.kilantis.com/ordos/internal/access"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/go-jose/go-jose/v4"
	"io"
	"math"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"time"
)

const (
	federationFetchTimeout  = 5 * time.Second
	federationFetchCapBytes = 64 << 10
	federationCacheHardTTL  = 10 * time.Minute
	federationMinRefresh    = 5 * time.Second
)

type federationKeySet struct {
	issuer, discoveryURL, caBundle string
	mu                             sync.Mutex
	keys                           map[string]jose.JSONWebKey
	fetchedAt                      time.Time
	lastRefresh                    time.Time
}

func (s *Store) invalidateFederationCache(id string) {
	s.federationCache.Delete(id)
}

func (s *Store) federationEntry(id string) *federationKeySet {
	entry, _ := s.federationCache.LoadOrStore(id, &federationKeySet{})
	return entry.(*federationKeySet)
}

// keyFor caches verified keys and throttles refreshes for unknown key IDs.
func (s *Store) keyFor(ctx context.Context, f access.Federation, kid string) (jose.JSONWebKey, error) {
	entry := s.federationEntry(f.ID)
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.issuer != f.Issuer || entry.discoveryURL != f.DiscoveryURL || entry.caBundle != f.CABundle {
		entry.issuer, entry.discoveryURL, entry.caBundle = f.Issuer, f.DiscoveryURL, f.CABundle
		entry.keys = nil
		entry.fetchedAt, entry.lastRefresh = time.Time{}, time.Time{}
	}

	if key, ok := entry.keys[kid]; ok && time.Since(entry.fetchedAt) < federationCacheHardTTL {
		return key, nil
	}
	if time.Since(entry.lastRefresh) < federationMinRefresh {
		return jose.JSONWebKey{}, access.ErrCredentials
	}
	entry.lastRefresh = time.Now()
	keys, err := fetchFederationKeys(ctx, f)
	if err != nil {
		return jose.JSONWebKey{}, access.ErrCredentials
	}
	entry.keys = keys
	entry.fetchedAt = time.Now()
	key, ok := entry.keys[kid]
	if !ok {
		return jose.JSONWebKey{}, access.ErrCredentials
	}
	return key, nil
}

type discoveryDocument struct {
	Issuer  string `json:"issuer"`
	JWKSURI string `json:"jwks_uri"`
}

func fetchFederationKeys(ctx context.Context, f access.Federation) (map[string]jose.JSONWebKey, error) {
	client, err := boundedFederationClient(f.CABundle)
	if err != nil {
		return nil, err
	}
	defer client.CloseIdleConnections()
	discoveryURL := f.DiscoveryURL
	if discoveryURL == "" {
		discoveryURL = strings.TrimSuffix(f.Issuer, "/") + "/.well-known/openid-configuration"
	}
	var doc discoveryDocument
	if err := fetchBoundedJSON(ctx, client, discoveryURL, &doc); err != nil {
		return nil, err
	}
	if doc.Issuer != f.Issuer {
		return nil, fmt.Errorf("discovery issuer does not match configured issuer")
	}
	if doc.JWKSURI == "" {
		return nil, fmt.Errorf("federation discovery document has no jwks_uri")
	}
	var jwks jose.JSONWebKeySet
	if err := fetchBoundedJSON(ctx, client, doc.JWKSURI, &jwks); err != nil {
		return nil, err
	}
	out := make(map[string]jose.JSONWebKey, len(jwks.Keys))
	for _, key := range jwks.Keys {
		if !key.Valid() || !key.IsPublic() {
			continue
		}
		if key.KeyID == "" {
			continue
		}
		if _, dup := out[key.KeyID]; dup {
			return nil, fmt.Errorf("federation JWKS has a duplicate kid %q", key.KeyID)
		}
		if err := checkJWKStrength(key); err != nil {
			continue
		}
		out[key.KeyID] = key
	}
	return out, nil
}

// checkJWKStrength rejects weak RSA keys and unsupported EC curves.
func checkJWKStrength(key jose.JSONWebKey) error {
	switch k := key.Key.(type) {
	case *rsa.PublicKey:
		if k.N.BitLen() < 2048 {
			return fmt.Errorf("RSA key %s below minimum modulus size", key.KeyID)
		}
	case *ecdsa.PublicKey:
		if k.Curve != elliptic.P256() {
			return fmt.Errorf("EC key %s must use curve P-256 for ES256", key.KeyID)
		}
	default:
		// Ed25519 and any other key type go-jose accepted as a valid public
		// key are trusted as-is; the signature-algorithm allowlist below is
		// the actual gate on what can be used to verify a token.
	}
	return nil
}

func boundedFederationClient(caBundle string) (*http.Client, error) {
	tlsConfig := &tls.Config{}
	if caBundle != "" {
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM([]byte(caBundle)) {
			return nil, fmt.Errorf("federation CA bundle contains no usable certificate")
		}
		tlsConfig.RootCAs = pool
	}
	return &http.Client{
		Timeout:       federationFetchTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport:     &http.Transport{TLSClientConfig: tlsConfig},
	}, nil
}

func fetchBoundedJSON(ctx context.Context, client *http.Client, address string, into any) error {
	if address == "" {
		return fmt.Errorf("federation URL is required")
	}
	if err := access.CheckDiscoveryURL(address); err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("federation fetch %s: HTTP %d", address, response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, federationFetchCapBytes+1))
	if err != nil {
		return err
	}
	if len(body) > federationFetchCapBytes {
		return fmt.Errorf("federation fetch %s: response exceeds %d bytes", address, federationFetchCapBytes)
	}
	return json.Unmarshal(body, into)
}

// External tokens use asymmetric signatures only.
var federationAllowedAlgorithms = []jose.SignatureAlgorithm{jose.RS256, jose.ES256, jose.EdDSA}

// clockSkew bounds exp/iat/nbf validation.
const clockSkew = 60 * time.Second

// maxClaimsBytes and maxClaimsDepth bound untrusted external claim decoding.
const (
	maxClaimsBytes = 16 << 10
	maxClaimsDepth = 32
)

// Identify verifies the external token and resolves all matching role assignments.
func (s *Store) Identify(ctx context.Context, presented, origin string) (access.Caller, error) {
	if presented == "" || len(presented) > 64<<10 {
		return access.Caller{}, access.ErrCredentials
	}
	parsed, err := jose.ParseSigned(presented, federationAllowedAlgorithms)
	if err != nil || len(parsed.Signatures) != 1 {
		return access.Caller{}, access.ErrCredentials
	}
	kid := parsed.Signatures[0].Header.KeyID
	if kid == "" {
		return access.Caller{}, access.ErrCredentials
	}
	var unverifiedClaims map[string]any
	if err := decodeBoundedClaims(parsed.UnsafePayloadWithoutVerification(), &unverifiedClaims); err != nil {
		return access.Caller{}, access.ErrCredentials
	}
	issuer, _ := unverifiedClaims["iss"].(string)
	if issuer == "" {
		return access.Caller{}, access.ErrCredentials
	}
	var federation access.Federation
	err = s.database.Read(ctx, func(tx *sql.Tx) error {
		row := tx.QueryRowContext(ctx, "SELECT id,name,issuer,discovery_url,audiences,ca_bundle,attribute_mapping,enabled,created,updated FROM "+s.federations+" WHERE issuer=?", issuer)
		var scanErr error
		federation, scanErr = scanFederation(row)
		return scanErr
	})
	if errors.Is(err, sql.ErrNoRows) {
		return access.Caller{}, access.ErrCredentials
	}
	if err != nil {
		return access.Caller{}, err
	}
	if !federation.Enabled {
		return access.Caller{}, access.ErrCredentials
	}

	key, err := s.keyFor(ctx, federation, kid)
	if err != nil {
		return access.Caller{}, access.ErrCredentials
	}
	if key.Use != "" && key.Use != "sig" || key.Algorithm != "" && key.Algorithm != parsed.Signatures[0].Header.Algorithm {
		return access.Caller{}, access.ErrCredentials
	}
	payload, err := parsed.Verify(key)
	if err != nil {
		return access.Caller{}, access.ErrCredentials
	}

	var claims map[string]any
	if err := decodeBoundedClaims(payload, &claims); err != nil {
		return access.Caller{}, access.ErrCredentials
	}

	if err := checkRegisteredClaims(claims, federation); err != nil {
		return access.Caller{}, access.ErrCredentials
	}

	attributes, err := access.ResolveAttributes(federation.Attributes, claims)
	if err != nil {
		return access.Caller{}, access.ErrCredentials
	}
	subject, err := access.RenderTemplate("subject", federation.Subject.Value, claims)
	if err != nil {
		return access.Caller{}, access.ErrCredentials
	}
	// A binding may require the identity itself; no mapped attribute can be
	// named "subject", so this never overwrites one.
	attributes[access.SubjectAttribute] = subject

	var roles []access.Assignment
	var grants []access.Grant
	err = s.database.Read(ctx, func(tx *sql.Tx) error {
		// Discovery and signature verification happen outside the transaction.
		// Apply grants only if the federation is still the one we verified.
		current, err := s.getFederationTx(ctx, tx, federation.ID)
		if errors.Is(err, access.ErrNoFederation) {
			return access.ErrCredentials
		}
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(current, federation) {
			return access.ErrCredentials
		}
		// Look up only the principals rendered by this token. The subject
		// is always present, even when there are no mapped attributes.
		principals := make([]any, 0, len(attributes))
		for attribute, value := range attributes {
			principals = append(principals, access.EncodeFederationPrincipal(federation.ID, attribute, value))
		}
		where := "principal IN (?" + strings.Repeat(",?", len(principals)-1) + ")"
		bindings, err := s.bindingsTx(ctx, tx, where, principals...)
		if err != nil {
			return err
		}
		for _, binding := range bindings {
			roles = append(roles, binding.Roles...)
		}
		if len(roles) == 0 {
			return access.ErrCredentials
		}
		roles = access.SortAssignments(roles)
		grants, err = s.resolveGrantsTx(ctx, tx, roles)
		return err
	})
	if err != nil {
		return access.Caller{}, err
	}

	return access.Caller{
		ID:     access.CallerPrincipal(federation.ID, subject),
		Roles:  roles,
		Grants: grants,
		Proof:  access.ByWorkloadFederation,
	}, nil
}

func checkRegisteredClaims(claims map[string]any, federation access.Federation) error {
	issuer, _ := claims["iss"].(string)
	if issuer != federation.Issuer {
		return access.ErrCredentials
	}
	if !audienceIntersects(claims["aud"], federation.Audiences) {
		return access.ErrCredentials
	}
	now := time.Now()
	exp, ok := numericClaim(claims["exp"])
	if !ok {
		return access.ErrCredentials
	}
	if now.After(exp.Add(clockSkew)) {
		return access.ErrCredentials
	}
	for _, name := range []string{"iat", "nbf"} {
		if value, present := claims[name]; present {
			at, valid := numericClaim(value)
			if !valid || at.After(now.Add(clockSkew)) {
				return access.ErrCredentials
			}
		}
	}
	return nil
}

func numericClaim(value any) (time.Time, bool) {
	number, ok := value.(json.Number)
	if !ok {
		return time.Time{}, false
	}
	n, err := number.Float64()
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n >= math.MaxInt64 || n < math.MinInt64 {
		return time.Time{}, false
	}
	seconds, fraction := math.Modf(n)
	return time.Unix(int64(seconds), int64(fraction*1e9)).UTC(), true
}

func audienceIntersects(claim any, configured []string) bool {
	var got []string
	switch v := claim.(type) {
	case string:
		got = []string{v}
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				got = append(got, s)
			}
		}
	default:
		return false
	}
	for _, g := range got {
		for _, c := range configured {
			if subtle.ConstantTimeCompare([]byte(g), []byte(c)) == 1 {
				return true
			}
		}
	}
	return false
}

// decodeBoundedClaims preserves numbers and rejects duplicate keys and excessive nesting.
func decodeBoundedClaims(payload []byte, into *map[string]any) error {
	if len(payload) > maxClaimsBytes {
		return fmt.Errorf("claims exceed %d bytes", maxClaimsBytes)
	}
	if err := checkDuplicateJSONFields(payload); err != nil {
		return err
	}
	var out map[string]any
	decoder := json.NewDecoder(strings.NewReader(string(payload)))
	decoder.UseNumber()
	if err := decoder.Decode(&out); err != nil {
		return err
	}
	if out == nil {
		return fmt.Errorf("claims must be a JSON object")
	}
	if _, err := decoder.Token(); err != io.EOF {
		return fmt.Errorf("unexpected data after claims")
	}
	*into = out
	return nil
}

// checkDuplicateJSONFields also bounds nesting before decoding claim values.
func checkDuplicateJSONFields(raw []byte) error {
	return scanJSONFieldsBounded(json.NewDecoder(strings.NewReader(string(raw))), 0)
}

func scanJSONFieldsBounded(reader *json.Decoder, depth int) error {
	if depth > maxClaimsDepth {
		return fmt.Errorf("claims exceed maximum nesting depth")
	}
	token, err := reader.Token()
	if err != nil {
		return err
	}
	opening, isDelimiter := token.(json.Delim)
	if !isDelimiter {
		return nil
	}
	seen := map[string]struct{}{}
	for reader.More() {
		if opening == '{' {
			key, err := reader.Token()
			if err != nil {
				return err
			}
			name, isName := key.(string)
			if !isName {
				return fmt.Errorf("expected JSON field name, got %v", key)
			}
			if _, dup := seen[name]; dup {
				return fmt.Errorf("duplicate JSON field %s", name)
			}
			seen[name] = struct{}{}
		}
		if err := scanJSONFieldsBounded(reader, depth+1); err != nil {
			return err
		}
	}
	_, err = reader.Token()
	return err
}
