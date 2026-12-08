package contract

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"testing"
)

func TestDiagnostic_PreservesSecretAcrossErrorTruncation(t *testing.T) {
	secret := strings.Repeat("private-credential-", 30)
	raw := fmt.Errorf("%s token=%s: %w", strings.Repeat("x", 200), secret, syscall.ECONNREFUSED)
	for name, err := range map[string]error{
		"launch":       Refused(StartError, raw),
		"stop":         Cut(raw),
		"wrapped stop": fmt.Errorf("stopping attempt: %w", Cut(raw)),
	} {
		t.Run(name, func(t *testing.T) {
			if strings.Contains(err.Error(), secret) {
				t.Fatal("fixture does not cross the displayed message boundary")
			}
			complete := Diagnostic(err)
			if !strings.Contains(complete, secret) {
				t.Fatal("complete credential was lost before masking")
			}
			masked := strings.ReplaceAll(complete, secret, "redacted")
			if strings.Contains(shorten(masked), "private-credential") {
				t.Fatal("credential fragment survived masking")
			}
			if !errors.Is(err, ErrRuntimeDown) {
				t.Fatal("runtime failure classification lost")
			}
		})
	}
	if FailureOf(Cut(Refused(RunError, raw))) != CreateError {
		t.Fatal("diagnostic access exposed a hidden launch stage")
	}
}

func TestDiagnostic_NeverUnwrapsPastMaskedMessage(t *testing.T) {
	raw := errors.New("private-credential")
	masked := MaskError(raw, map[string]string{"TOKEN": raw.Error()})
	if got := Diagnostic(Refused(CreateError, masked)); got != "redacted" {
		t.Fatalf("diagnostic=%q", got)
	}
}
