//go:build integration

package main

import (
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/runner"
)

func TestLauncherStop_ReturnsMaskedDiagnosticBeforeContainerRemoval(t *testing.T) {
	l, database := recoveryLauncher(t)
	captureTestAttemptSecrets(t, l, database, "attempt", map[string]string{"registry": "private-registry-password"})
	cancelled := false
	l.watching = map[string]attemptWatch{"attempt": {token: "access-secret", refreshToken: "refresh-secret", stop: func() { cancelled = true }}}
	removed := false
	l.runner = observedRuntime{
		containers: []runner.Container{{ExecutionID: "attempt", Handle: "pod", Diagnostic: "ImagePullBackOff: private-registry-password access-secret refresh-secret"}},
		remove: func() error {
			if !cancelled {
				t.Error("pod deleted before startup wait was cancelled")
			}
			removed = true
			return nil
		},
	}
	diagnostic, err := l.Stop(t.Context(), "attempt", time.Second)
	if err != nil || !removed || !strings.Contains(diagnostic, "ImagePullBackOff") || strings.Contains(diagnostic, "private-registry-password") || strings.Contains(diagnostic, "secret") {
		t.Fatalf("stop diagnostic=%q removed=%t error=%v", diagnostic, removed, err)
	}
}
