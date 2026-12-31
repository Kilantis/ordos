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
	masked := MaskError(err, []string{secret, "private", ""})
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
		values  []string
		want    string
	}{
		{"pull: deploy-key credential-tail refused", []string{"deploy-key credential", "credential-tail"}, "pull: redacted refused"},
		{"ababa", []string{"aba"}, "redacted"},
		{"token token", []string{"token"}, "redacted redacted"},
	} {
		cause := errors.New(test.message)
		masked := MaskError(cause, test.values)
		if masked.Error() != test.want || !errors.Is(masked, cause) {
			t.Errorf("masked=%q, want %q; cause preserved=%v", masked.Error(), test.want, errors.Is(masked, cause))
		}
	}
}

func TestMaskErrorConflictingNamesAndBoundedErrors(t *testing.T) {
	job := Job{Environment: map[string]string{"registry:example": "env-secret"}, Registries: []Registry{{Host: "example", Password: "first-secret"}, {Host: "example", Password: "second-secret"}}}
	for _, value := range []string{"env-secret", "first-secret", "second-secret"} {
		err := Cut(errors.New(strings.Repeat("x", 246) + value))
		if got := MaskError(err, job.Confidential()).Error(); !strings.HasSuffix(got, "redacted") {
			t.Errorf("unmasked ending %q", got[246:])
		}
	}
}
