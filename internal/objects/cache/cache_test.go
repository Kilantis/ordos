//go:build integration

package cache_test

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/blobstore/storetest"
	"code.kilantis.com/ordos/internal/objects/cache"
)

func newCache(t *testing.T) *cache.Cache {
	t.Helper()
	return cache.New(storetest.Open(t).Files())
}

// blobKey is where the store keeps a cache entry.
func blobKey(key string) string {
	return fmt.Sprintf("cache/%x", sha256.Sum256([]byte(key)))
}

// firstByBlobKey returns the n entries that cleanup removes first among entries
// of the same age.
func firstByBlobKey(n int, keys ...string) []string {
	slices.SortFunc(keys, func(a, b string) int { return strings.Compare(blobKey(a), blobKey(b)) })
	return keys[:n]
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

// Some S3 services refuse an object whose key is also the parent of another, so
// a key and its extension must not be nested in the bucket.
func TestCache_KeepsNestedKeysFlat(t *testing.T) {
	files := storetest.Open(t).Files()
	c := cache.New(files)
	for _, key := range []string{"go", "go/mod"} {
		if err := c.Put(t.Context(), key, strings.NewReader(key), int64(len(key)), true); err != nil {
			t.Fatal(err)
		}
	}
	for _, key := range []string{"go", "go/mod"} {
		content, _, found, err := c.Get(t.Context(), key)
		if err != nil || !found {
			t.Fatalf("%s: found=%v err=%v", key, found, err)
		}
		data, err := io.ReadAll(content)
		content.Close()
		if err != nil || string(data) != key {
			t.Errorf("%s: content %q, %v", key, data, err)
		}
	}
	stored, err := files.List(t.Context(), "cache")
	if err != nil || len(stored) != 2 {
		t.Fatalf("stored keys = %v, %v", stored, err)
	}
	for _, key := range stored {
		if strings.Count(key, "/") != 1 {
			t.Errorf("cache entry is nested: %s", key)
		}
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
	var older []string
	for i := 0; i < 24; i++ {
		age := time.Hour
		if i%3 == 0 {
			age = 2 * time.Hour
			older = append(older, fmt.Sprintf("entry-%02d", i))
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
			removed: firstByBlobKey(2, "old", "small", "mid", "large"), cap: 20,
		},
		{
			name:    "equal dates among newer entries",
			entries: mixed,
			removed: firstByBlobKey(5, older...),
			cap:     190,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bucket := storetest.Start(t)
			c := cache.New(bucket.Open(t).Files())
			now := time.Now().Truncate(time.Hour)
			for _, entry := range tc.entries {
				if err := c.Put(t.Context(), entry.key, strings.NewReader("0123456789"), 10, true); err != nil {
					t.Fatal(err)
				}
				bucket.SetModified(t, blobKey(entry.key), now.Add(-entry.age))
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
