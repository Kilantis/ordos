package hooks

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
)

func authenticateRequest(proof Proof, headers map[string]string, body []byte, roles []string) error {
	if proof.Type == ProofIdentity {
		for _, role := range roles {
			if slices.Contains(proof.Roles, role) {
				return nil
			}
		}
		return fmt.Errorf("no allowed identity role")
	}
	return authenticate(proof, headers, body)
}

// authenticate authenticates the original request bytes. Errors provide diagnostic
// detail for the server; senders must receive only a generic authentication error.
func authenticate(proof Proof, headers map[string]string, body []byte) error {
	switch proof.Type {
	case ProofNone:
		return nil
	case ProofToken:
		// Avoid content-dependent comparison time that could reveal the token.
		if subtle.ConstantTimeCompare([]byte(headers[strings.ToLower(proof.Header)]), []byte(proof.Secret)) != 1 {
			return fmt.Errorf("header %s does not match the configured token", proof.Header)
		}
		return nil
	case ProofHMAC:
		// A configured prefix is part of the signature format, not optional
		// decoration. Reject a different format before decoding the digest.
		signature := headers[strings.ToLower(proof.Header)]
		if !strings.HasPrefix(signature, proof.Prefix) {
			return fmt.Errorf("header %s does not begin with %s", proof.Header, quote(proof.Prefix))
		}
		provided, err := hex.DecodeString(strings.TrimPrefix(signature, proof.Prefix))
		if err != nil {
			return fmt.Errorf("header %s contains an invalid hexadecimal digest", proof.Header)
		}
		// The supported signature format is hex-encoded HMAC-SHA256 of the
		// entire raw body; parsing or re-encoding JSON would change its bytes.
		digest := hmac.New(sha256.New, []byte(proof.Secret))
		digest.Write(body)
		if !hmac.Equal(provided, digest.Sum(nil)) {
			return fmt.Errorf("header %s does not match the body's HMAC-SHA256 digest", proof.Header)
		}
		return nil
	}
	// Reject unknown methods even if configuration validation was bypassed.
	return fmt.Errorf("unsupported authentication type %s", quote(string(proof.Type)))
}

// credentials are removed regardless of the configured proof header. Hook calls
// and expressions must not expose credentials a sender included for another service.
var credentials = []string{"authorization", "proxy-authorization", "cookie", "set-cookie"}

// retainedHeaders retains the first value per lowercase header name, excluding
// credentials. Expressions use a single string value for each header.
func retainedHeaders(headers map[string][]string, proof Proof) map[string]string {
	excluded := slices.Clone(credentials)
	if proof.Header != "" {
		excluded = append(excluded, strings.ToLower(proof.Header))
	}
	filtered := make(map[string]string, len(headers))
	for name, values := range headers {
		name = strings.ToLower(name)
		if len(values) == 0 || slices.Contains(excluded, name) {
			continue
		}
		filtered[name] = values[0]
	}
	return filtered
}

// authenticationHeaders normalizes names and retains first values for authentication.
// Unlike retainedHeaders, it includes credentials and must not be persisted.
func authenticationHeaders(headers map[string][]string) map[string]string {
	normalized := make(map[string]string, len(headers))
	for name, values := range headers {
		if len(values) == 0 {
			continue
		}
		normalized[strings.ToLower(name)] = values[0]
	}
	return normalized
}
