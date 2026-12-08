//go:build integration

package corpus

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type diagnosticEmbedder struct {
	Embedder
	err error
}

func (m diagnosticEmbedder) Embed(context.Context, string, bool) ([]float32, error) {
	return []float32{1}, m.err
}

func TestInferenceHealthRecoversAndIgnoresRejectedRequests(t *testing.T) {
	engine := &Engine{ready: true, options: EngineOptions{Log: slog.Default()}}
	if _, err := engine.embed(t.Context(), diagnosticEmbedder{err: errors.New("native failure")}, "query", true); err == nil || engine.Status().Ready {
		t.Fatal("inference failure did not degrade health")
	}
	if engine.Status().Error != "embedding inference unavailable" {
		t.Fatal("health exposed native error")
	}
	_, _ = engine.embed(t.Context(), diagnosticEmbedder{}, "query", true)
	if !engine.Status().Ready {
		t.Fatal("successful inference did not restore health")
	}
	_, _ = engine.embed(t.Context(), diagnosticEmbedder{err: ErrModelInput}, "query", true)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _ = engine.embed(ctx, diagnosticEmbedder{err: context.Canceled}, "query", true)
	if !engine.Status().Ready {
		t.Fatal("invalid or cancelled requests degraded health")
	}
}

func TestIndexDiskUsageDoesNotFollowSymlinks(t *testing.T) {
	root := t.TempDir()
	edge := filepath.Join(root, "edge")
	models := filepath.Join(t.TempDir(), "models")
	for _, path := range []string{edge, models} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(edge, "point"), []byte("point"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(models, "model"), make([]byte, 8192), 0600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, make([]byte, 1024*1024), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(edge, "external")); err != nil {
		t.Fatal(err)
	}
	engine := &Engine{options: EngineOptions{Path: root, ModelDirectory: models}}
	usage := engine.DiskUsage(t.Context())
	if usage.Error != "" || usage.IndexBytes <= 0 || usage.ModelBytes <= 0 || usage.IndexBytes >= 1024*1024 {
		t.Fatalf("unexpected disk usage: %+v", usage)
	}
	if again := engine.DiskUsage(t.Context()); again != usage {
		t.Fatal("fresh measurement was not reused")
	}
}

func TestCancelledDiskMeasurementDoesNotReplaceCachedUsage(t *testing.T) {
	old := DiskUsage{IndexBytes: 4096, MeasuredAt: time.Now().Add(-time.Minute)}
	engine := &Engine{disk: old, options: EngineOptions{Path: t.TempDir()}}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_ = engine.DiskUsage(ctx)
	if engine.disk != old {
		t.Fatal("cancelled request replaced the shared measurement")
	}
}
