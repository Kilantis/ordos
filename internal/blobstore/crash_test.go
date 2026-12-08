//go:build integration

package blobstore_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/blobstore"
)

// storeDirectoryEnv selects the subprocess store directory.
const storeDirectoryEnv = "ORDOS_CRASH_TEST_STORE_DIRECTORY"

// Subprocess controls select the operation and optional restrictive umask.
const (
	operationEnv = "ORDOS_CRASH_TEST_OPERATION"
	umaskEnv     = "ORDOS_CRASH_TEST_RESTRICT_UMASK"
)

// crashTestKey is the object checked after the subprocess exits.
const crashTestKey = "element/tea/report"

// operationMarker marks the start of the operation, excluding slower process startup
// from the kill-delay sweep.
const operationMarker = "about-to-write"

// testCrashDelays samples kill delays across an operation's measured duration, then checks
// each reopened store. Write and delete intentionally permit different crash residues.
func testCrashDelays(t *testing.T, operation string, verify func(*testing.T, *blobstore.Files, time.Duration)) {
	t.Helper()
	if os.Getenv(storeDirectoryEnv) != "" {
		t.Skip("crash-test subprocess")
	}
	operationTime := measureOperation(t, operation)
	// Sixty samples from zero to beyond the measured duration balance coverage
	// against subprocess cost. Timing samples do not guarantee every interleaving.
	const rounds = 60
	for sample := range rounds {
		killDelay := time.Duration(float64(operationTime) * 1.4 * float64(sample) / float64(rounds))
		temporary := t.TempDir()
		folder := filepath.Join(temporary, "store")
		if err := os.Mkdir(folder, 0o755); err != nil {
			t.Fatalf("making %s: %v", folder, err)
		}
		interruptOperation(t, folder, operation, killDelay)
		verifyReopenedStore(t, folder, killDelay, verify)
	}
}

// verifyReopenedStore checks the store after a crash and closes it on every test return.
func verifyReopenedStore(t *testing.T, folder string, killDelay time.Duration, verify func(*testing.T, *blobstore.Files, time.Duration)) {
	t.Helper()
	store, err := blobstore.OnDisk(blobstore.Disk{Path: folder})
	if err != nil {
		t.Fatalf("opening store %s after interruption at %v: %v", folder, killDelay, err)
	}
	defer func() {
		if err := store.Close(); err != nil {
			t.Errorf("closing the store: %v", err)
		}
	}()
	verify(t, store.Files(), killDelay)
}

// verifyListedObjects requires every index entry to have a readable object after a write.
func verifyListedObjects(t *testing.T, files *blobstore.Files, killDelay time.Duration) {
	t.Helper()
	for _, key := range listCrashTestKeys(t, files, killDelay) {
		reader, _, err := files.Read(t.Context(), key)
		if err != nil {
			t.Fatalf("after interruption at %v, listed key %s is unreadable: %v",
				killDelay, key, err)
		}
		reader.Close()
	}
}

// verifySurvivingObjectIsListed requires surviving data to remain indexed after deletion.
func verifySurvivingObjectIsListed(t *testing.T, files *blobstore.Files, killDelay time.Duration) {
	t.Helper()
	listed := listCrashTestKeys(t, files, killDelay)
	reader, size, err := files.Read(t.Context(), crashTestKey)
	if errors.Is(err, blobstore.ErrNotFound) {
		return
	}
	if err != nil {
		t.Fatalf("reading %s after interruption at %v: %v", crashTestKey, killDelay, err)
	}
	reader.Close()
	if !slices.Contains(listed, crashTestKey) {
		t.Fatalf("deletion interrupted at %v left %s readable (%d bytes) but absent from index %v",
			killDelay, crashTestKey, size, listed)
	}
}

// listCrashTestKeys lists keys in the subprocess test's namespace.
func listCrashTestKeys(t *testing.T, files *blobstore.Files, killDelay time.Duration) []string {
	t.Helper()
	keys, err := files.List(t.Context(), "element/tea")
	if err != nil {
		t.Fatalf("listing keys after interruption at %v: %v", killDelay, err)
	}
	return keys
}

// measureOperation estimates operation duration on this machine to calibrate kill delays.
func measureOperation(t *testing.T, operation string) time.Duration {
	t.Helper()
	folder := t.TempDir()
	store, err := blobstore.OnDisk(blobstore.Disk{Path: folder})
	if err != nil {
		t.Fatalf("opening the store in %s: %v", folder, err)
	}
	defer store.Close()
	const samples = 20
	for sample := range samples {
		key := fmt.Sprintf("%s-%d", crashTestKey, sample)
		if err := store.Files().Write(t.Context(), key, strings.NewReader("one"), 3); err != nil {
			t.Fatalf("writing %s: %v", key, err)
		}
	}
	startedAt := time.Now()
	for sample := range samples {
		key := fmt.Sprintf("%s-%d", crashTestKey, sample)
		var err error
		if operation == "delete" {
			err = store.Files().Delete(t.Context(), key)
		} else {
			err = store.Files().Write(t.Context(), key, strings.NewReader("one"), 3)
		}
		if err != nil {
			t.Fatalf("%s %s: %v", operation, key, err)
		}
	}
	duration := time.Since(startedAt) / samples
	if duration <= 0 {
		t.Fatalf("average %s duration = %v, want a positive duration", operation, duration)
	}
	return duration
}

// Umask affects the whole process, so use a subprocess to verify explicit chmod
// preserves the store's owner permissions under a restrictive mask.
func TestDurability_ExplicitModesOverrideUmask(t *testing.T) {
	temporary := t.TempDir()
	folder := filepath.Join(temporary, "store")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatalf("making %s: %v", folder, err)
	}
	running := exec.Command(os.Args[0], "-test.run=^TestDurability_Subprocess$")
	running.Env = append(os.Environ(), storeDirectoryEnv+"="+folder, operationEnv+"=write", umaskEnv+"=yes")
	if out, err := running.CombinedOutput(); err != nil {
		t.Fatalf("writing with a restrictive umask: %v, %s", err, out)
	}

	store, err := blobstore.OnDisk(blobstore.Disk{Path: folder})
	if err != nil {
		t.Fatalf("opening the store in %s: %v", folder, err)
	}
	defer store.Close()
	objectFiles, _ := inventoryStoreFiles(t, folder)
	if len(objectFiles) != 1 {
		t.Fatalf("object files = %v, want one", objectFiles)
	}
	for _, test := range []struct {
		name string
		path string
		want fs.FileMode
	}{
		{"object file", filepath.Join(folder, objectFiles[0]), 0o600},
		{"object directory", filepath.Join(folder, "files"), 0o700},
		{"key index", filepath.Join(folder, "listing.db"), 0o600},
	} {
		info, err := os.Stat(test.path)
		if err != nil {
			t.Fatalf("reading %s: %v", test.name, err)
		}
		if got := info.Mode().Perm(); got != test.want {
			t.Errorf("%s permissions = %v, want %v despite umask",
				test.name, got, test.want)
		}
	}
}

// interruptOperation starts the subprocess, waits for its operation marker, then kills and
// reaps it after the requested delay. Process startup is excluded from the delay.
func interruptOperation(t *testing.T, folder, operation string, killDelay time.Duration) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	running := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDurability_Subprocess$")
	running.Env = append(os.Environ(), storeDirectoryEnv+"="+folder, operationEnv+"="+operation)
	output, err := running.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := running.Start(); err != nil {
		t.Fatalf("starting crash-test subprocess: %v", err)
	}
	defer func() {
		running.Process.Kill()
		running.Wait()
	}()
	marker, err := bufio.NewReader(output).ReadString('\n')
	if err != nil || strings.TrimSpace(marker) != operationMarker {
		t.Fatalf("subprocess start marker: %q, %v", marker, err)
	}
	time.Sleep(killDelay)
}

// TestDurability_Subprocess runs one operation in the test binary only when its
// control environment is set. The parent may kill it at any point after the marker.
func TestDurability_Subprocess(t *testing.T) {
	folder := os.Getenv(storeDirectoryEnv)
	if folder == "" {
		t.Skip("crash-test subprocess requires a store directory")
	}
	if os.Getenv(umaskEnv) != "" {
		syscall.Umask(0o277)
	}
	store, err := blobstore.OnDisk(blobstore.Disk{Path: folder})
	if err != nil {
		os.Exit(2)
	}
	ctx := context.Background()
	if os.Getenv(operationEnv) == "delete" {
		if err := store.Files().Write(ctx, crashTestKey, strings.NewReader("one"), 3); err != nil {
			os.Exit(3)
		}
	}
	if _, err := fmt.Fprintln(os.Stdout, operationMarker); err != nil {
		os.Exit(4)
	}
	if os.Getenv(operationEnv) == "delete" {
		if err := store.Files().Delete(ctx, crashTestKey); err != nil {
			os.Exit(5)
		}
	} else if err := store.Files().Write(ctx, crashTestKey, strings.NewReader("one"), 3); err != nil {
		os.Exit(3)
	}
	store.Close()
	os.Exit(0)
}
