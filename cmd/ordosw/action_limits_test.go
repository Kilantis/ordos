//go:build integration

package main

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/execution/protocol"
)

func TestAction_RejectsOversizedFileAndEncodedEnvelopeBeforeSending(t *testing.T) {
	to, server := serving(t, func(call) *http.Response { return jsonResponse(http.StatusOK, `{}`) })
	path := filepath.Join(t.TempDir(), "body")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	// A sparse file exercises bounded reading without allocating its full size.
	if err := file.Truncate(1 << 30); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"deploy", "--body", path},
		{"deploy", "--body-json", strings.Repeat("x", protocol.MaxActionBytes)},
		{"deploy", "--body-json", strings.Repeat("\"", protocol.MaxActionBytes/2)},
	} {
		var diagnostic bytes.Buffer
		if status := sendAction(t.Context(), to, args, &diagnostic); status != failureExitCode || !strings.Contains(diagnostic.String(), "exceeds") {
			t.Fatalf("status=%d diagnostic=%s", status, &diagnostic)
		}
	}
	if len(server.calls()) != 0 {
		t.Fatal("oversized action reached server")
	}
}
