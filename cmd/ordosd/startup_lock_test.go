//go:build integration

package main

import (
	"path/filepath"
	"testing"
)

func TestStartupLockRejectsConcurrentPreparationAndReleases(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "server.db")
	release, err := lockStartup(path)
	if err != nil {
		t.Fatal(err)
	}
	if unexpected, err := lockStartup(path); err == nil {
		unexpected()
		release()
		t.Fatal("concurrent preparation acquired the lock")
	}
	release()
	next, err := lockStartup(path)
	if err != nil {
		t.Fatal(err)
	}
	next()
}
