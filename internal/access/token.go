package access

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

// Algorithm selects how a signer creates and verifies signatures. It comes
// from trusted configuration, never from the token being verified, to prevent
// a token from choosing a weaker algorithm.
type Algorithm string

// HS256 is HMAC-SHA256, the supported token algorithm. The same project issues
// and verifies job tokens, so symmetric signing is sufficient.
const HS256 Algorithm = "HS256"

// Job identifies a worker attempt. Resource permissions are resolved from its
// captured definition and current lifecycle on the server.
type Job struct {
	// Execution uniquely identifies the job attempt.
	Execution string `json:"execution"`
	// Run is the run the job belongs to.
	Run string `json:"run"`
	// Workflow identifies the run's workflow. It is resolved server-side from
	// the run's own workflow reference, never accepted as client input, so an
	// outgoing workload identity token can assert it as immutable fact.
	Workflow string `json:"workflow"`
	// Element identifies the run's work as a type and identifier. It is opaque here.
	Element string `json:"element"`
	// Step is the step the job belongs to.
	Step string `json:"step"`
	// Name identifies the job within Step; neither field identifies a job alone.
	Name string `json:"job"`
	// TrialRoles identifies a temporary principal in the audit. The standard
	// API resolves grants independently from the stored attempt and run.
	TrialRoles bool `json:"trialRoles,omitempty"`
}

// Signer issues and verifies job tokens using the project's key and algorithm.
// It is safe for concurrent use.
type Signer struct {
	mu        sync.RWMutex
	algorithm Algorithm
	secret    []byte
	activeID  string
	keys      map[string][]byte
}

// NewSigner creates a signer with its own copy of the signing key.
func NewSigner(algorithm Algorithm, secret []byte) (*Signer, error) {
	signer := &Signer{algorithm: algorithm, secret: bytes.Clone(secret)}
	if err := signer.usable(); err != nil {
		return nil, err
	}
	return signer, nil
}

// usable validates signers constructed without NewSigner as well. The zero
// value must never sign or accept tokens with an empty key and algorithm.
func (s *Signer) usable() error {
	if s.algorithm != HS256 {
		return fmt.Errorf("unsupported signing algorithm %q; want %s", cutForRefusal(string(s.algorithm)), HS256)
	}
	if len(s.secret) == 0 {
		return fmt.Errorf("token signing key is required")
	}
	return nil
}

// JobTokenLifetime bounds access credentials independently of command duration.
const JobTokenLifetime = 15 * time.Minute

// WorkloadTokenLifetime bounds an outgoing workload identity token, issued
// fresh per request and never renewed like a job's access token.
const WorkloadTokenLifetime = 5 * time.Minute

// NewKeyring signs with activeID and verifies tokens from any retained key.
func NewKeyring(algorithm Algorithm, activeID string, keys map[string][]byte) (*Signer, error) {
	if activeID == "" {
		return nil, fmt.Errorf("active signing key ID is required")
	}
	signer, err := NewSigner(algorithm, keys[activeID])
	if err != nil {
		return nil, err
	}
	signer.activeID = activeID
	signer.keys = make(map[string][]byte, len(keys))
	for id, key := range keys {
		if id == "" || len(key) == 0 {
			return nil, fmt.Errorf("signing keys require an ID and a nonempty secret")
		}
		signer.keys[id] = bytes.Clone(key)
	}
	return signer, nil
}

// Issue signs a short-lived execution token. The runtime limit does not extend
// credential lifetime; workers renew credentials independently of their commands.
func (s *Signer) Issue(job Job, at time.Time) (string, error) {
	if err := checkJob(job); err != nil {
		return "", err
	}
	token, err := s.signToken(typeJWT, claims{Job: job, Expiry: at.Add(JobTokenLifetime).Unix()})
	if err != nil {
		return "", fmt.Errorf("issuing token for execution %q: %w", cutForRefusal(job.Execution), err)
	}
	return token, nil
}

// Parse validates the signature, claims and mandatory expiration.
func (s *Signer) Parse(presented string, at time.Time) (Job, error) {
	var written claims
	if err := s.verifyToken(presented, typeJWT, &written); err != nil {
		return Job{}, err
	}
	if err := checkJob(written.Job); err != nil {
		return Job{}, err
	}
	if written.Expiry <= 0 || !at.Before(time.Unix(written.Expiry, 0)) {
		return Job{}, fmt.Errorf("job token expired or missing expiration: %w", ErrExpired)
	}
	return written.Job, nil
}

func (s *Signer) signToken(typeName string, payload any) (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if err := s.usable(); err != nil {
		return "", err
	}
	head, err := json.Marshal(header{Algorithm: s.algorithm, Type: typeName, KeyID: s.activeID})
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	signed := tokenEncoding.EncodeToString(head) + "." + tokenEncoding.EncodeToString(body)
	token := signed + "." + tokenEncoding.EncodeToString(s.sign(signed))
	if len(token) > maxTokenBytes {
		return "", fmt.Errorf("token limit is %d bytes, got %d bytes", maxTokenBytes, len(token))
	}
	return token, nil
}

func (s *Signer) verifyToken(presented, typeName string, into any) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if err := s.usable(); err != nil {
		return err
	}
	if presented == "" || len(presented) > maxTokenBytes {
		return fmt.Errorf("token required; size limit is %d bytes", maxTokenBytes)
	}
	head, body, signature, found := cut(presented)
	if !found {
		return fmt.Errorf("token must have header, claims and signature segments")
	}
	var declared header
	if err := decode(head, &declared); err != nil {
		return fmt.Errorf("invalid token header")
	}
	if declared.Algorithm != s.algorithm || declared.Type != typeName {
		return fmt.Errorf("token requires algorithm %s and type %s", s.algorithm, typeName)
	}
	sent, err := tokenEncoding.DecodeString(signature)
	if err != nil {
		return fmt.Errorf("invalid token signature encoding")
	}
	verifies := func(key []byte) bool {
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(head + "." + body))
		return sameBytes(mac.Sum(nil), sent)
	}
	valid := false
	switch {
	case len(s.keys) != 0 && declared.KeyID == "":
		// Tokens issued before enabling a keyring have no kid. Retaining their
		// old key permits them only until their original expiration.
		for _, key := range s.keys {
			valid = verifies(key) || valid
		}
	case len(s.keys) != 0:
		key := s.keys[declared.KeyID]
		if len(key) == 0 {
			return fmt.Errorf("unknown signing key")
		}
		valid = verifies(key)
	case declared.KeyID != "":
		return fmt.Errorf("unknown signing key")
	default:
		valid = verifies(s.secret)
	}
	if !valid {
		return fmt.Errorf("invalid token signature")
	}
	if err := decode(body, into); err != nil {
		return fmt.Errorf("invalid token claims")
	}
	return nil
}

// sign signs the encoded header and claims joined by a dot.
func (s *Signer) sign(signed string) []byte {
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(signed))
	return mac.Sum(nil)
}

// sameBytes compares signatures without revealing the matching prefix through
// comparison time.
func sameBytes(want, got []byte) bool { return hmac.Equal(want, got) }

// tokenEncoding requires unpadded base64url with zero trailing padding bits.
// Strict decoding prevents multiple spellings of the same decoded signature,
// which could otherwise confuse token accounting and log comparisons.
var tokenEncoding = base64.RawURLEncoding.Strict()

// typeJWT is the required token type in the header.
const typeJWT = "JWT"

// maxTokenBytes bounds decoding and hashing work on untrusted requests.
// Issue and Parse enforce the same limit.
const maxTokenBytes = 64 * 1024

// header must match the signer's configured algorithm and token type.
type header struct {
	Algorithm Algorithm `json:"alg"`
	Type      string    `json:"typ"`
	KeyID     string    `json:"kid,omitempty"`
}

// claims combines job grants with exp, the only registered JWT claim used here.
type claims struct {
	Job
	// Expiry is the required Unix expiration time in seconds.
	Expiry int64 `json:"exp"`
}

// cut splits a token into its three encoded parts, and reports whether it had
// exactly three.
func cut(presented string) (head, body, signature string, found bool) {
	head, rest, found := strings.Cut(presented, ".")
	if !found {
		return "", "", "", false
	}
	body, signature, found = strings.Cut(rest, ".")
	if !found || strings.Contains(signature, ".") {
		return "", "", "", false
	}
	return head, body, signature, true
}

// decode decodes one token part and rejects unknown or duplicate JSON fields.
// Accepting partially understood claims would make their authorization meaning
// ambiguous between readers.
func decode(part string, into any) error {
	raw, err := tokenEncoding.DecodeString(part)
	if err != nil {
		return fmt.Errorf("invalid base64url token segment %q", cutForRefusal(part))
	}
	reader := json.NewDecoder(bytes.NewReader(raw))
	reader.DisallowUnknownFields()
	if err := reader.Decode(into); err != nil {
		return fmt.Errorf("invalid token JSON %q: %w", cutForRefusal(string(raw)), err)
	}
	if err := reader.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("unexpected data after token JSON object %q", cutForRefusal(string(raw)))
	}
	if err := checkDuplicateFields(raw); err != nil {
		return fmt.Errorf("invalid token JSON %q: %w", cutForRefusal(string(raw)), err)
	}
	return nil
}

// checkDuplicateFields rejects duplicate fields, which encoding/json otherwise
// accepts using the last value. Different readers could interpret those claims
// differently. Call it after typed decoding, which validates the JSON shape
// and constrains the depth of the recursive walk.
func checkDuplicateFields(raw []byte) error {
	return scanJSONFields(json.NewDecoder(bytes.NewReader(raw)))
}

// scanJSONFields reads one JSON value and rejects duplicate fields in its objects.
func scanJSONFields(reader *json.Decoder) error {
	token, err := reader.Token()
	if err != nil {
		return err
	}
	opening, isDelimiter := token.(json.Delim)
	if !isDelimiter {
		return nil
	}
	seenFields := map[string]struct{}{}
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
			if _, duplicate := seenFields[name]; duplicate {
				return fmt.Errorf("duplicate JSON field %s", name)
			}
			seenFields[name] = struct{}{}
		}
		if err := scanJSONFields(reader); err != nil {
			return err
		}
	}
	_, err = reader.Token()
	return err
}

func checkJob(job Job) error {
	if job.Execution == "" {
		return fmt.Errorf("field execution: identifier is required")
	}
	return nil
}
