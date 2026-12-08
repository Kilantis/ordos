package contract

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestMaskError_PreservesCauseAndMasksBeforeTruncation(t *testing.T) {
	cause := errors.New("runtime rejected request")
	secret := strings.Repeat("private", 60)
	err := fmt.Errorf("%s: credential=%s short=private: %w", strings.Repeat("x", 200), secret, cause)
	masked := MaskError(err, map[string]string{"LONG": secret, "SHORT": "private", "EMPTY": ""})
	if !errors.Is(masked, cause) {
		t.Fatal("masking lost error classification")
	}
	if strings.Contains(masked.Error(), "private") || strings.Count(masked.Error(), "redacted") != 2 {
		t.Fatalf("diagnostic was not masked: %q", masked.Error())
	}
	refused := Refused(StartError, masked)
	if strings.Contains(refused.Error(), "private") || FailureOf(refused) != StartError || !errors.Is(refused, cause) {
		t.Fatalf("bounded diagnostic lost masking or classification: %v", refused)
	}
}

func TestMaskError_OverlappingValues(t *testing.T) {
	for _, test := range []struct {
		message string
		values  map[string]string
		want    string
	}{
		{"pull: deploy-key credential-tail refused", map[string]string{"PREFIX": "deploy-key credential", "TOKEN": "credential-tail"}, "pull: redacted refused"},
		{"ababa", map[string]string{"TOKEN": "aba"}, "redacted"},
		{"token token", map[string]string{"TOKEN": "token"}, "redacted redacted"},
	} {
		cause := errors.New(test.message)
		masked := MaskError(cause, test.values)
		if masked.Error() != test.want || !errors.Is(masked, cause) {
			t.Errorf("masked=%q, want %q; cause preserved=%v", masked.Error(), test.want, errors.Is(masked, cause))
		}
	}
}
