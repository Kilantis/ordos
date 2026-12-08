package access_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
)

// key configures the test project token signer.
var (
	key = []byte("the project's signing key")
	// A fixed issue time makes expiration tests independent of the clock.
	now = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
)

// job returns a complete worker identity.
func job() access.Job {
	return access.Job{
		Execution: "e-8f3a91",
		Run:       "r-114",
		Workflow:  "w-triage",
		Element:   "issue/42",
		Step:      "build",
		Name:      "compile",
	}
}

// signer creates a signer for the test project.
func signer(t *testing.T) *access.Signer {
	t.Helper()
	result, err := access.NewSigner(access.HS256, key)
	if err != nil {
		t.Fatalf("NewSigner: %v", err)
	}
	return result
}

// issued returns a signer and a short-lived job token.
func issued(t *testing.T) (*access.Signer, string) {
	t.Helper()
	signer := signer(t)
	token, err := signer.Issue(job(), now)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	return signer, token
}

func TestToken_RoundTripPreservesIdentity(t *testing.T) {
	// The captured identity must survive signing and parsing unchanged.
	signer, token := issued(t)
	read, err := signer.Parse(token, now)
	if err != nil {
		t.Fatalf("Parse issued token: %v", err)
	}
	want := job()
	if read.Execution != want.Execution || read.Run != want.Run || read.Workflow != want.Workflow || read.Element != want.Element ||
		read.Step != want.Step || read.Name != want.Name {
		t.Fatalf("parsed identity = %+v, want %+v", read, want)
	}

}

func TestToken_ExcludesStorageLocations(t *testing.T) {
	// Jobs can read every claim. Check the complete field set so a newly added
	// storage location cannot bypass a blacklist of sensitive field names.
	_, token := issued(t)
	written := map[string]any{}
	if err := json.Unmarshal(part(t, token, 1), &written); err != nil {
		t.Fatalf("decode claims JSON: %v", err)
	}
	claimNames := make([]string, 0, len(written))
	for name := range written {
		claimNames = append(claimNames, name)
	}
	sort.Strings(claimNames)
	want := []string{"element", "execution", "exp", "job", "run", "step", "workflow"}
	if strings.Join(claimNames, ",") != strings.Join(want, ",") {
		t.Fatalf("claim names = %v, want %v", claimNames, want)
	}
}

func TestToken_RejectsWrongSigningKey(t *testing.T) {
	// Invalid signatures must not return any usable claims.
	signer := signer(t)
	forged := forge(t, `{"alg":"HS256","typ":"JWT"}`, `{"exp":2000000000,"execution":"e-stolen"}`, []byte("another key"))
	read, err := signer.Parse(forged, now)
	if err == nil {
		t.Fatalf("wrong signing key accepted for execution %q", read.Execution)
	}
	if read.Execution != "" {
		t.Fatalf("rejected token returned claims %+v", read)
	}
}

func TestToken_RejectsTamperedClaims(t *testing.T) {
	// A job must not impersonate another attempt by editing claims.
	signer, token := issued(t)
	head, claims, signature := parts(t, token)
	widened := strings.Replace(string(decoded(t, claims)), `"execution":"e-8f3a91"`, `"execution":"e-stolen"`, 1)
	if !strings.Contains(widened, "e-stolen") {
		t.Fatal("fixture did not modify the execution identity")
	}
	tampered := head + "." + base64.RawURLEncoding.EncodeToString([]byte(widened)) + "." + signature
	if _, err := signer.Parse(tampered, now); err == nil {
		t.Fatal("tampered claims accepted")
	}
}

func TestToken_UsesConfiguredAlgorithm(t *testing.T) {
	// An untrusted header must not select the verification algorithm.
	signer := signer(t)
	claims := `{"exp":2000000000,"execution":"e-stolen"}`
	unsigned := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`)) +
		"." + base64.RawURLEncoding.EncodeToString([]byte(claims)) + "."
	if _, err := signer.Parse(unsigned, now); err == nil {
		t.Fatal("unsigned token accepted")
	}
	// A valid signature must not excuse an inconsistent algorithm header.
	mislabelled := forge(t, `{"alg":"HS512","typ":"JWT"}`, claims, key)
	if _, err := signer.Parse(mislabelled, now); err == nil {
		t.Fatal("valid signature accepted with an incorrect algorithm header")
	}
	if !strings.Contains(errorOf(signer.Parse(mislabelled, now)), string(access.HS256)) {
		t.Fatal("error omits the configured signing algorithm")
	}
}

func TestToken_ExpiresAfterFifteenMinutes(t *testing.T) {
	signer, token := issued(t)
	if _, err := signer.Parse(token, now.Add(access.JobTokenLifetime-time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := signer.Parse(token, now.Add(access.JobTokenLifetime)); !errors.Is(err, access.ErrExpired) {
		t.Fatalf("expiration: %v", err)
	}
}

func TestToken_RequiresExpiration(t *testing.T) {
	token := forge(t, `{"alg":"HS256","typ":"JWT"}`, `{"execution":"e-1"}`, key)
	if _, err := signer(t).Parse(token, now); !errors.Is(err, access.ErrExpired) {
		t.Fatalf("missing expiration: %v", err)
	}
}

func TestToken_RequiresExecution(t *testing.T) {
	// Execution state controls access after signing, so its identity is required.
	signer := signer(t)
	if _, err := signer.Issue(access.Job{Run: "r-1", Step: "s", Name: "j"}, now); err == nil {
		t.Fatal("Issue accepted a missing execution")
	}
	forged := forge(t, `{"alg":"HS256","typ":"JWT"}`, `{"run":"r-1","exp":2000000000}`, key)
	if _, err := signer.Parse(forged, now); err == nil {
		t.Fatal("Parse accepted a missing execution")
	}
}

func TestToken_RejectsUnknownFields(t *testing.T) {
	// Both claims and headers must be fully understood by the parser.
	signer := signer(t)
	forged := forge(t, `{"alg":"HS256","typ":"JWT"}`, `{"exp":2000000000,"execution":"e-1","bucket":"artifacts"}`, key)
	if _, err := signer.Parse(forged, now); err == nil {
		t.Fatal("unknown claim accepted")
	}
	head := forge(t, `{"alg":"HS256","typ":"JWT","extra":"1"}`, `{"exp":2000000000,"execution":"e-1"}`, key)
	if _, err := signer.Parse(head, now); err == nil {
		t.Fatal("unknown header field accepted")
	}
}

func TestToken_RejectsTrailingJSON(t *testing.T) {
	signer := signer(t)
	const head = `{"alg":"HS256","typ":"JWT"}`
	const claims = `{"exp":2000000000,"execution":"e-1"}`
	for _, suffix := range []string{"]", "}", "{}"} {
		for _, token := range []string{
			forge(t, head+suffix, claims, key),
			forge(t, head, claims+suffix, key),
		} {
			if _, err := signer.Parse(token, now); err == nil {
				t.Errorf("accepted signed JSON followed by %q", suffix)
			}
		}
	}
}

func TestSigner_OwnsSigningKey(t *testing.T) {
	secret := append([]byte(nil), key...)
	signer, err := access.NewSigner(access.HS256, secret)
	if err != nil {
		t.Fatal(err)
	}
	clear(secret)
	token := forge(t, `{"alg":"HS256","typ":"JWT"}`, fmt.Sprintf(`{"execution":"e-1","exp":%d}`, now.Add(time.Hour).Unix()), key)
	if _, err := signer.Parse(token, now); err != nil {
		t.Fatalf("changing caller's key changed signer: %v", err)
	}
}

func TestToken_RejectsNoncanonicalBase64(t *testing.T) {
	// Nonzero padding bits decode to the same bytes but give one token multiple
	// spellings. Strict decoding avoids ambiguity in logs and token accounting.
	signer, token := issued(t)
	head, claims, signature := parts(t, token)
	for _, other := range sameBytesIn(t, signature) {
		if _, err := signer.Parse(head+"."+claims+"."+other, now); err == nil {
			t.Errorf("noncanonical signature %q accepted as %q", other, signature)
		}
	}
	// Sign the modified claims so rejection tests encoding, not the signature.
	validClaims := `{"exp":2000000000,"execution":"e-12"}`
	if _, err := signer.Parse(forge(t, `{"alg":"HS256","typ":"JWT"}`, validClaims, key), now); err != nil {
		t.Fatalf("canonical fixture refused: %v", err)
	}
	written := base64.RawURLEncoding.EncodeToString([]byte(validClaims))
	for _, other := range sameBytesIn(t, written) {
		forged := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`)) + "." + other
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(forged))
		whole := forged + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
		if _, err := signer.Parse(whole, now); err == nil {
			t.Errorf("noncanonical claims %q accepted as %q", other, written)
		}
	}
}

func TestToken_RejectsDuplicateFields(t *testing.T) {
	// Different JSON readers can disagree on duplicate values; encoding/json
	// accepts the last value unless the parser adds this check.
	signer := signer(t)
	for _, forged := range []struct {
		name   string
		head   string
		claims string
	}{
		{
			"duplicate execution",
			`{"alg":"HS256","typ":"JWT"}`,
			`{"exp":2000000000,"execution":"e-1","execution":"e-stolen"}`,
		},
		{
			"duplicate algorithm with valid final value",
			`{"alg":"none","alg":"HS256","typ":"JWT"}`,
			`{"exp":2000000000,"execution":"e-1"}`,
		},
		{
			"duplicate artifact key",
			`{"alg":"HS256","typ":"JWT"}`,
			`{"exp":2000000000,"execution":"e-1","pull":[{"scope":"element","key":"sources","key":"secrets"}]}`,
		},
	} {
		if _, err := signer.Parse(forge(t, forged.head, forged.claims, key), now); err == nil {
			t.Errorf("%s accepted", forged.name)
		}
	}
}

func TestToken_RejectsMalformedInput(t *testing.T) {
	signer := signer(t)
	for _, wrong := range []string{
		"",
		"not-a-token",
		"only.two",
		"one.two.three.four",
		"!!!." + base64.RawURLEncoding.EncodeToString([]byte(`{"exp":2000000000,"execution":"e"}`)) + ".xx",
		strings.Repeat("a", 128*1024),
	} {
		if _, err := signer.Parse(wrong, now); err == nil {
			t.Errorf("malformed token %q accepted", cut(wrong))
		}
	}
}

func TestToken_RejectsOversizedInputBeforeDecoding(t *testing.T) {
	// The length check must precede decoding and hashing untrusted input.
	signer := signer(t)
	_, err := signer.Parse(strings.Repeat("a", 128*1024), now)
	if err == nil {
		t.Fatal("128 KiB token accepted")
	}
	if !strings.Contains(err.Error(), "limit is") {
		t.Fatalf("error %q omits the size limit", err)
	}
}

func TestToken_IssueAndParseShareSizeLimit(t *testing.T) {
	// Previously Issue could return oversized tokens that Parse rejected on every
	// job request. The largest issuable token must remain parseable.
	signer := signer(t)
	jobWithName := func(count int) access.Job {
		declaration := job()
		declaration.Name = strings.Repeat("x", count)
		return declaration
	}
	canIssue := func(count int) bool {
		_, err := signer.Issue(jobWithName(count), now)
		return err == nil
	}
	const tooMany = 128 * 1024
	_, err := signer.Issue(jobWithName(tooMany), now)
	if err == nil {
		t.Fatalf("Issue accepted an oversized token with a %d-byte name", tooMany)
	}
	if !strings.Contains(err.Error(), "limit is") || !strings.Contains(err.Error(), job().Execution) {
		t.Fatalf("error %q must include the size limit and execution", err)
	}
	if !canIssue(1) {
		t.Fatal("single-character name exceeds the token size limit")
	}
	// Find the largest issuable declaration by binary search.
	low, high := 1, tooMany
	for high-low > 1 {
		middle := (low + high) / 2
		if canIssue(middle) {
			low = middle
		} else {
			high = middle
		}
	}
	token, err := signer.Issue(jobWithName(low), now)
	if err != nil {
		t.Fatalf("Issue largest valid declaration: %v", err)
	}
	if _, err := signer.Parse(token, now); err != nil {
		t.Fatalf("Parse rejected issued token of %d bytes: %v", len(token), err)
	}
}

func TestSigner_ValidatesConfiguration(t *testing.T) {
	// Empty keys allow forgery; unsupported algorithms cannot be verified.
	if _, err := access.NewSigner(access.HS256, nil); err == nil {
		t.Error("NewSigner accepted an empty key")
	}
	if _, err := access.NewSigner("none", key); err == nil {
		t.Error("NewSigner accepted algorithm none")
	}
	if _, err := access.NewSigner("HS512", key); err == nil {
		t.Error("NewSigner accepted unsupported algorithm HS512")
	}

}

func TestSigner_RejectsZeroValue(t *testing.T) {
	// Bypassing NewSigner must not allow empty-key signatures or empty algorithms.
	var uninitialized access.Signer
	forged := forge(t, `{"alg":"","typ":"JWT"}`,
		`{"exp":2000000000,"execution":"e-stolen","pull":[{"scope":"element","key":"secrets"}]}`, nil)
	read, err := uninitialized.Parse(forged, now)
	if err == nil {
		t.Fatalf("zero-value signer accepted forged token: %+v", read)
	}
	if read.Execution != "" {
		t.Fatal("rejected token returned a usable execution identity")
	}
	if _, err := uninitialized.Issue(job(), now); err == nil {
		t.Fatal("zero-value signer issued a token")
	}
}

// forge signs raw JSON headers and claims, including deliberately invalid ones.
// HMAC accepts empty keys, allowing tests of zero-value signer defenses.
func forge(t *testing.T, head, claims string, signingKey []byte) string {
	t.Helper()
	signed := base64.RawURLEncoding.EncodeToString([]byte(head)) + "." +
		base64.RawURLEncoding.EncodeToString([]byte(claims))
	mac := hmac.New(sha256.New, signingKey)
	mac.Write([]byte(signed))
	return signed + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// sameBytesIn returns alternative spellings that permissive base64url decoding
// maps to the same bytes by ignoring nonzero trailing padding bits.
func sameBytesIn(t *testing.T, part string) []string {
	t.Helper()
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	spare := map[int]int{2: 4, 3: 2}[len(part)%4]
	if spare == 0 {
		t.Fatalf("fixture segment of %d characters has no padding bits", len(part))
	}
	at := strings.IndexByte(alphabet, part[len(part)-1])
	if at < 0 {
		t.Fatalf("fixture segment ends with invalid base64url character %q", part[len(part)-1])
	}
	variants := make([]string, 0, 1<<spare-1)
	for other := at &^ (1<<spare - 1); other < at&^(1<<spare-1)+1<<spare; other++ {
		if other != at {
			variants = append(variants, part[:len(part)-1]+string(alphabet[other]))
		}
	}
	return variants
}

// parts returns the three encoded parts of a token.
func parts(t *testing.T, token string) (head, claims, signature string) {
	t.Helper()
	segments := strings.Split(token, ".")
	if len(segments) != 3 {
		t.Fatalf("token has %d segments, want 3", len(segments))
	}
	return segments[0], segments[1], segments[2]
}

// part returns one part of a token, decoded.
func part(t *testing.T, token string, at int) []byte {
	t.Helper()
	segments := strings.Split(token, ".")
	if len(segments) != 3 {
		t.Fatalf("token has %d segments, want 3", len(segments))
	}
	return decoded(t, segments[at])
}

// decoded decodes one base64url token segment.
func decoded(t *testing.T, part string) []byte {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(part)
	if err != nil {
		t.Fatalf("decode token segment: %v", err)
	}
	return raw
}

// errorOf returns a parse error's message, or an empty string on success.
func errorOf(_ access.Job, err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// cut bounds token previews in test failures.
func cut(value string) string {
	if len(value) <= 32 {
		return value
	}
	return value[:32] + "…"
}
