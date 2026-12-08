//go:build integration

package main

import (
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

func TestCachePortRoundTrip(t *testing.T) {
	s := definitionServer(t)
	port := &cachePort{server: s}
	job := resourceAttempt(t, s, "cache-roundtrip", objects.Access{Read: objects.ReadAccess{Cache: true}, Write: objects.WriteAccess{Cache: true}}, nil, false)
	if err := port.OpenCache(t.Context(), job, true); err != nil {
		t.Fatalf("write authorization: %v", err)
	}
	if err := port.Put(t.Context(), "lockfile-hash", strings.NewReader("archive bytes"), 13, true); err != nil {
		t.Fatal(err)
	}
	if err := port.OpenCache(t.Context(), job, false); err != nil {
		t.Fatalf("read authorization: %v", err)
	}
	content, size, found, err := port.Get(t.Context(), "lockfile-hash")
	if err != nil || !found {
		t.Fatalf("get: found=%v err=%v", found, err)
	}
	defer content.Close()
	data, err := io.ReadAll(content)
	if err != nil || string(data) != "archive bytes" || size != 13 {
		t.Fatalf("roundtrip = %q size %d err %v", data, size, err)
	}
}

func TestCachePortAllowMissing(t *testing.T) {
	s := definitionServer(t)
	port := &cachePort{server: s}
	job := resourceAttempt(t, s, "cache-allow-missing", objects.Access{Write: objects.WriteAccess{Cache: true}}, nil, false)
	if err := port.OpenCache(t.Context(), job, true); err != nil {
		t.Fatalf("write authorization: %v", err)
	}
	if err := port.Put(t.Context(), "new-key", strings.NewReader("archive bytes"), 13, false); !errors.Is(err, blobstore.ErrNotFound) {
		t.Fatalf("push without allowMissing: %v", err)
	}
	if err := port.Put(t.Context(), "new-key", strings.NewReader("archive bytes"), 13, true); err != nil {
		t.Fatalf("push with allowMissing: %v", err)
	}
	if err := port.Put(t.Context(), "new-key", strings.NewReader("replaced"), 8, false); err != nil {
		t.Fatalf("push to an existing key without allowMissing: %v", err)
	}
}

func TestCachePortMiss(t *testing.T) {
	s := definitionServer(t)
	port := &cachePort{server: s}
	content, size, found, err := port.Get(t.Context(), "never-pushed")
	if err != nil || found || content != nil || size != 0 {
		t.Fatalf("miss = content=%v size=%d found=%v err=%v", content, size, found, err)
	}
}

func TestCachePortPermissions(t *testing.T) {
	s := definitionServer(t)
	port := &cachePort{server: s}
	readOnly := resourceAttempt(t, s, "cache-read-only", objects.Access{Read: objects.ReadAccess{Cache: true}}, nil, false)
	writeOnly := resourceAttempt(t, s, "cache-write-only", objects.Access{Write: objects.WriteAccess{Cache: true}}, nil, false)
	neither := resourceAttempt(t, s, "cache-neither", objects.Access{}, nil, false)

	if err := port.OpenCache(t.Context(), readOnly, false); err != nil {
		t.Fatalf("read-only job denied a read: %v", err)
	}
	if err := port.OpenCache(t.Context(), readOnly, true); err == nil {
		t.Fatal("read-only job allowed a write")
	}
	if err := port.OpenCache(t.Context(), writeOnly, true); err != nil {
		t.Fatalf("write-only job denied a write: %v", err)
	}
	if err := port.OpenCache(t.Context(), writeOnly, false); err == nil {
		t.Fatal("write-only job allowed a read")
	}
	if err := port.OpenCache(t.Context(), neither, false); err == nil {
		t.Fatal("ungranted job allowed a read")
	}
	if err := port.OpenCache(t.Context(), neither, true); err == nil {
		t.Fatal("ungranted job allowed a write")
	}
}

func TestCachePort_TerminalJobIsRefused(t *testing.T) {
	s := definitionServer(t)
	port := &cachePort{server: s}
	job := resourceAttempt(t, s, "cache-terminal", objects.Access{Read: objects.ReadAccess{Cache: true}, Write: objects.WriteAccess{Cache: true}}, nil, false)
	ended := workflow.JobRunSucceeded
	endedAt := time.Now().UTC()
	if err := s.workflows.UpdateJobRun(t.Context(), job.Execution, workflow.JobRunRunning, workflow.JobRunUpdate{State: &ended, StateSince: &endedAt, EndedAt: &endedAt}); err != nil {
		t.Fatal(err)
	}
	if err := port.OpenCache(t.Context(), job, false); err == nil {
		t.Fatal("terminal job retained cache read")
	}
	var failure *api.Failure
	if err := port.OpenCache(t.Context(), job, true); !errors.As(err, &failure) || failure.ErrorCode != api.Forbidden {
		t.Fatalf("terminal job write = %v", err)
	}
}

func TestConcurrentCacheWrites(t *testing.T) {
	s := definitionServer(t)
	first := strings.Repeat("a", 1<<16)
	second := strings.Repeat("b", 1<<16)
	done := make(chan error, 2)
	go func() {
		done <- s.cache.Put(t.Context(), "racing-key", strings.NewReader(first), int64(len(first)), true)
	}()
	go func() {
		done <- s.cache.Put(t.Context(), "racing-key", strings.NewReader(second), int64(len(second)), true)
	}()
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	content, size, found, err := s.cache.Get(t.Context(), "racing-key")
	if err != nil || !found {
		t.Fatalf("found=%v err=%v", found, err)
	}
	defer content.Close()
	data, err := io.ReadAll(content)
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(data)) != size || (string(data) != first && string(data) != second) {
		t.Fatalf("mixed or partial write: got %d bytes", len(data))
	}
}
