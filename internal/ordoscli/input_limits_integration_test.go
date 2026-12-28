//go:build integration

package ordoscli

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunBodyRejectsOversizedLocalFileBeforeHTTP(t *testing.T) {
	file := filepath.Join(t.TempDir(), "body")
	if err := os.WriteFile(file, bytes.Repeat([]byte("x"), (64<<10)+1), 0600); err != nil {
		t.Fatal(err)
	}
	err := run(context.Background(), &client{}, []string{"run", "start", "build", "--element", "repo", "--id", "one", "--event", "push", "--body", file}, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "64 KiB") {
		t.Fatalf("expected local size error before unconfigured HTTP client, got %v", err)
	}
}
