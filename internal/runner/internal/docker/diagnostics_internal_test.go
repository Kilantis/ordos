package docker

import (
	"bytes"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/runner/internal/contract"
)

func TestStart_MasksDaemonDiagnosticsBeforeLoggingAndReturning(t *testing.T) {
	runner, daemon := newTestRunner(t)
	var logs bytes.Buffer
	runner.log = slog.New(slog.NewTextHandler(&logs, nil))
	secret := strings.Repeat("credential", 40)
	job := testJob()
	job.Environment["ORDOS_TOKEN"] = secret
	daemon.start = answers(http.StatusBadRequest, errorBody("start refused: "+secret))
	daemon.inspect = answers(http.StatusBadRequest, errorBody("inspection refused: "+secret))
	_, err := runner.Start(t.Context(), job)
	if err == nil || contract.FailureOf(err) != contract.StartError {
		t.Fatalf("start failure = %v", err)
	}
	for name, text := range map[string]string{"error": err.Error(), "logs": logs.String()} {
		if strings.Contains(text, "credential") || !strings.Contains(text, "redacted") {
			t.Fatalf("%s did not mask diagnostic before shortening: %q", name, text)
		}
	}
}
