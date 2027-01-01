//go:build integration

package main

import (
	"io"
	"log/slog"
	"reflect"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/configuration"
	"code.kilantis.com/ordos/internal/lifecycle"
	"code.kilantis.com/ordos/internal/workflow"
)

func TestRuntimeSettings_ApplyPersistAndPreserveAttempt(t *testing.T) {
	dir, config := startupFixture(t)
	s, err := open(t.Context(), dir, config, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if s != nil {
			s.close()
		}
	}()
	before, err := s.launcher.workerSettings(t.Context(), "already-started")
	if err != nil {
		t.Fatal(err)
	}
	capacity, artifactLimit, logsLimit := 7, int64(2), int64(3)
	flushInterval := workflow.Duration(5 * time.Second)
	retryDelay := workflow.Duration(2 * time.Minute)
	patch := configuration.Patch{LogFlushInterval: &flushInterval, MaxConcurrentJobs: &capacity, ArtifactMaxMiB: &artifactLimit, LogMaxRunMiB: &logsLimit, MaxRetryDelay: &retryDelay}
	updated, err := s.runtimeSettings.Patch(t.Context(), patch)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(s.operational(), updated) || s.artifactLimit() != 2<<20 || s.logLimit() != 3<<20 {
		t.Fatal("hot settings were not applied")
	}
	zero := 0
	if _, err := s.runtimeSettings.Patch(t.Context(), configuration.Patch{MaxConcurrentJobs: &zero}); err == nil {
		t.Fatal("invalid edit accepted")
	}
	s.close()
	s = nil
	s, err = open(t.Context(), dir, config, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(s.operational(), updated) {
		t.Fatalf("settings lost after restart: %+v", s.operational())
	}
	retained, err := s.launcher.workerSettings(t.Context(), "already-started")
	if err != nil || !reflect.DeepEqual(retained, before) {
		t.Fatalf("existing attempt changed: %+v %v", retained, err)
	}
	next, err := s.launcher.workerSettings(t.Context(), "new-attempt")
	if err != nil || next.MaxRetryDelay != 2*time.Minute || next.LogFlushInterval != 5*time.Second {
		t.Fatalf("new attempt has stale worker settings: %+v %v", next, err)
	}
}

func TestReplacingRulesStopsTheCurrentSweep(t *testing.T) {
	dir, config := startupFixture(t)
	s, err := open(t.Context(), dir, config, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	sweep, cancel, settings := s.runtimeSettings.beginSweep(t.Context())
	defer cancel()
	if len(settings.Lifecycle.Rules) == 0 {
		t.Fatal("missing default rules")
	}
	if _, err := s.runtimeSettings.Patch(t.Context(), configuration.Patch{Lifecycle: &configuration.LifecyclePatch{Rules: &lifecycle.Rules{}}}); err != nil {
		t.Fatal(err)
	}
	if sweep.Err() == nil {
		t.Fatal("old rules still active")
	}
	saved, err := s.runtimeSettings.store.Get(t.Context())
	if err != nil || len(saved.Lifecycle.Rules) != 0 {
		t.Fatalf("empty list after reload: %+v, %v", saved.Lifecycle.Rules, err)
	}
}
