package main

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/runner"
)

func TestDiagnosticPreview_BoundsLongUnicodeValue(t *testing.T) {
	value := strings.Repeat("a", 199) + strings.Repeat("é", 300)
	got := quote(value)
	if !utf8.ValidString(got) || len(got) > 240 || !strings.Contains(got, "bytes more") || strings.Contains(got, "é") {
		t.Fatalf("invalid diagnostic preview: %q", got)
	}
}

type shortenedRuntimeError struct{ full string }

func (e *shortenedRuntimeError) Error() string      { return e.full[:250] }
func (e *shortenedRuntimeError) Diagnostic() string { return e.full }

func TestRuntimeDiagnostic_MasksBeforeTruncation(t *testing.T) {
	const secret = "private-token-value"
	cause := &shortenedRuntimeError{full: strings.Repeat(".", 243) + secret + " suffix"}
	l := &launcher{watching: map[string]attemptWatch{"attempt": {token: secret}}}
	err := l.maskRuntimeError("attempt", cause)
	if strings.Contains(err.Error(), "private") || len(err.Error()) > 250 || !errors.Is(err, cause) {
		t.Fatalf("unsafe diagnostic or lost classification: %v", err)
	}
	if runner.Diagnostic(err) != err.Error() {
		t.Fatal("unwrapping recovered an unmasked diagnostic")
	}
}

func TestRuntimeDiagnostic_MasksOverlappingValues(t *testing.T) {
	for _, tc := range []struct{ message, token, refresh, want string }{
		{"pull: deploy-key credential-tail refused", "deploy-key credential", "credential-tail", "pull: [REDACTED] refused"},
		{"ababa", "aba", "", "[REDACTED]"},
		{"token token", "token", "", "[REDACTED] [REDACTED]"},
	} {
		l := &launcher{watching: map[string]attemptWatch{"attempt": {token: tc.token, refreshToken: tc.refresh}}}
		if got := l.maskRuntimeDiagnostic("attempt", tc.message); got != tc.want {
			t.Errorf("masked %q, want %q", got, tc.want)
		}
	}
}
