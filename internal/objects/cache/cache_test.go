//go:build integration

package cache_test

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/objects/cache"
)

func newCache(t *testing.T) *cache.Cache {
	t.Helper()
	store, err := blobstore.OnDisk(blobstore.Disk{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return cache.New(store.Files())
}

func TestCacheRoundTrip(t *testing.T) {
	c := newCache(t)
	if err := c.Put(t.Context(), "lockfile-hash", strings.NewReader("archive content"), 15, true); err != nil {
		t.Fatal(err)
	}
	content, size, found, err := c.Get(t.Context(), "lockfile-hash")
	if err != nil || !found {
		t.Fatalf("found=%v err=%v", found, err)
	}
	defer content.Close()
	data, err := io.ReadAll(content)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "archive content" || size != 15 {
		t.Fatalf("got %q size %d", data, size)
	}
}

func TestCacheAllowMissing(t *testing.T) {
	c := newCache(t)
	if err := c.Put(t.Context(), "lockfile-hash", strings.NewReader("x"), 1, false); !errors.Is(err, blobstore.ErrNotFound) {
		t.Fatalf("push without allowMissing: %v", err)
	}
	if err := c.Put(t.Context(), "lockfile-hash", strings.NewReader("x"), 1, true); err != nil {
		t.Fatalf("push with allowMissing: %v", err)
	}
	if err := c.Put(t.Context(), "lockfile-hash", strings.NewReader("y"), 1, false); err != nil {
		t.Fatalf("push to an existing key without allowMissing: %v", err)
	}
}

func TestCacheMiss(t *testing.T) {
	c := newCache(t)
	content, size, found, err := c.Get(t.Context(), "never-pushed")
	if err != nil || found || content != nil || size != 0 {
		t.Fatalf("content=%v size=%d found=%v err=%v", content, size, found, err)
	}
}

func TestCache_RejectsInvalidKeys(t *testing.T) {
	c := newCache(t)
	for _, key := range []string{"", "Has-Upper", "has space", "has/../traversal", "trailing/"} {
		if err := c.Put(t.Context(), key, strings.NewReader("x"), 1, true); err == nil {
			t.Errorf("accepted invalid key %q on push", key)
		}
		if _, _, _, err := c.Get(t.Context(), key); err == nil {
			t.Errorf("accepted invalid key %q on pull", key)
		}
	}
}

func TestCleanupValidation(t *testing.T) {
	c := newCache(t)
	for _, tc := range []struct {
		name        string
		size, limit int
	}{{"negative size", -1, 10}, {"limit too low", 10, 0}, {"limit too high", 10, 1001}} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := c.CollectUnused(t.Context(), int64(tc.size), 0, tc.limit); err == nil {
				t.Fatal("accepted invalid parameters")
			}
		})
	}
}

func TestCleanupAcrossPages(t *testing.T) {
	c := newCache(t)
	for _, key := range []string{"a", "b", "c"} {
		if err := c.Put(t.Context(), key, strings.NewReader("1234"), 4, true); err != nil {
			t.Fatal(err)
		}
	}
	removed, err := c.CollectUnused(t.Context(), 4, time.Hour, 1)
	if err != nil || removed != 2 {
		t.Fatalf("size cleanup: removed=%d err=%v", removed, err)
	}
	removed, err = c.CollectUnused(t.Context(), 4, 0, 1)
	if err != nil || removed != 1 {
		t.Fatalf("age cleanup: removed=%d err=%v", removed, err)
	}
}

func TestCacheCleanupBySize(t *testing.T) {
	type entry struct {
		key string
		age time.Duration
	}
	var mixed []entry
	for i := 0; i < 24; i++ {
		age := time.Hour
		if i%3 == 0 {
			age = 2 * time.Hour
		}
		mixed = append(mixed, entry{fmt.Sprintf("entry-%02d", i), age})
	}
	for _, tc := range []struct {
		name    string
		entries []entry
		removed []string
		cap     int64
	}{
		{
			name: "distinct dates",
			entries: []entry{
				{"old", 4 * time.Hour}, {"small", 3 * time.Hour},
				{"mid", 2 * time.Hour}, {"large", time.Hour},
			},
			removed: []string{"old", "small"}, cap: 20,
		},
		{
			name: "equal dates",
			entries: []entry{
				{"old", time.Hour}, {"small", time.Hour},
				{"mid", time.Hour}, {"large", time.Hour},
			},
			removed: []string{"large", "mid"}, cap: 20,
		},
		{
			name:    "equal dates among newer entries",
			entries: mixed,
			removed: []string{"entry-00", "entry-03", "entry-06", "entry-09", "entry-12"},
			cap:     190,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			store, err := blobstore.OnDisk(blobstore.Disk{Path: dir})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.Close() })
			c := cache.New(store.Files())
			now := time.Now().Truncate(time.Hour)
			for _, entry := range tc.entries {
				if err := c.Put(t.Context(), entry.key, strings.NewReader("0123456789"), 10, true); err != nil {
					t.Fatal(err)
				}
				// The disk store names files by the SHA-256 of their full key.
				digest := sha256.Sum256([]byte("cache/" + entry.key))
				path := filepath.Join(dir, "files", fmt.Sprintf("%x", digest))
				modified := now.Add(-entry.age)
				if err := os.Chtimes(path, modified, modified); err != nil {
					t.Fatal(err)
				}
			}
			removed, err := c.CollectUnused(t.Context(), tc.cap, 24*time.Hour, 3)
			if err != nil || removed != len(tc.removed) {
				t.Fatalf("removed=%d err=%v, want %d removals", removed, err, len(tc.removed))
			}
			var total int64
			for _, entry := range tc.entries {
				content, size, found, err := c.Get(t.Context(), entry.key)
				if err != nil {
					t.Fatal(err)
				}
				if content != nil {
					content.Close()
				}
				wantFound := !slices.Contains(tc.removed, entry.key)
				if found != wantFound {
					t.Errorf("key %q: found=%v, want %v", entry.key, found, wantFound)
				}
				if found {
					total += size
				}
			}
			if total != tc.cap {
				t.Errorf("remaining size=%d, want %d", total, tc.cap)
			}
		})
	}
}
