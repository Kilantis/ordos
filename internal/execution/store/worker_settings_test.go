//go:build integration

package store_test

import (
	"path/filepath"
	"testing"
	"time"

	executionstore "code.kilantis.com/ordos/internal/execution/store"
)

func TestWorkerSettings_RetainedAcrossRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordos.db")
	first, err := executionstore.New(openTestDatabase(t, path), "")
	if err != nil {
		t.Fatal(err)
	}
	original := executionstore.WorkerSettings{LogFlushInterval: 3 * time.Second, MaxRetryDelay: time.Minute, CleanupTimeout: 30 * time.Second}
	if _, err := first.CaptureWorkerSettings(t.Context(), "attempt", original); err != nil {
		t.Fatal(err)
	}
	reopened, err := executionstore.New(openTestDatabase(t, path), "")
	if err != nil {
		t.Fatal(err)
	}
	next := executionstore.WorkerSettings{LogFlushInterval: 5 * time.Second, MaxRetryDelay: 2 * time.Minute, CleanupTimeout: time.Minute}
	got, err := reopened.CaptureWorkerSettings(t.Context(), "attempt", next)
	if err != nil || got != original {
		t.Fatalf("running attempt changed: %+v %v", got, err)
	}
	got, err = reopened.CaptureWorkerSettings(t.Context(), "retry", next)
	if err != nil || got != next {
		t.Fatalf("new attempt has stale settings: %+v %v", got, err)
	}
}
