//go:build integration

package main

import (
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/configuration"
	"code.kilantis.com/ordos/internal/workflow"
)

// TestObjectCleanupAppliesConfiguredCacheThresholds proves that a patched,
// non-default cacheMaxAge setting reaches the periodic maintenance sweep: the
// same archive survives a sweep under the default threshold and is evicted
// once the setting is lowered.
func TestObjectCleanupAppliesConfiguredCacheThresholds(t *testing.T) {
	dir, config := startupFixture(t)
	s, err := open(t.Context(), dir, config, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()

	if err := s.cache.Put(t.Context(), "archive-one", strings.NewReader("archive content"), 15, true); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)

	// The default cacheMaxAge (14 days) leaves a freshly written archive alone.
	s.objectCleanupOnce(t.Context())
	content, _, found, err := s.cache.Get(t.Context(), "archive-one")
	if err != nil || !found {
		t.Fatalf("archive evicted under default settings: found=%v err=%v", found, err)
	}

	if err := content.Close(); err != nil {
		t.Fatal(err)
	}
	tiny := workflow.Duration(time.Millisecond)
	if _, err := s.runtimeSettings.Patch(t.Context(), configuration.Patch{CacheMaxAge: &tiny}); err != nil {
		t.Fatal(err)
	}

	// A configured cacheMaxAge shorter than the archive's age now evicts it.
	s.objectCleanupOnce(t.Context())
	if _, _, found, err := s.cache.Get(t.Context(), "archive-one"); err != nil || found {
		t.Fatalf("archive survived after lowering cacheMaxAge: found=%v err=%v", found, err)
	}
}
