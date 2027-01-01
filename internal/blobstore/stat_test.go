//go:build integration

package blobstore_test

import (
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/blobstore/storetest"
)

func TestStat(t *testing.T) {
	files := storetest.Open(t).Files()

	if _, _, err := files.Stat(t.Context(), "missing"); err == nil {
		t.Fatal("stat of a missing key succeeded")
	}

	before := time.Now().Add(-time.Minute)
	if err := files.Write(t.Context(), "key", strings.NewReader("hello"), 5); err != nil {
		t.Fatal(err)
	}
	after := time.Now().Add(time.Minute)

	size, modified, err := files.Stat(t.Context(), "key")
	if err != nil {
		t.Fatal(err)
	}
	if size != 5 {
		t.Fatalf("size = %d, want 5", size)
	}
	if modified.Before(before) || modified.After(after) {
		t.Fatalf("modified = %s, want between %s and %s", modified, before, after)
	}

	// Overwriting must advance the modification time. The bucket test
	// double reports LastModified with one-second resolution, so the
	// gap must clear a whole second, not just be nonzero.
	time.Sleep(1200 * time.Millisecond)
	if err := files.Write(t.Context(), "key", strings.NewReader("hello2"), 6); err != nil {
		t.Fatal(err)
	}
	_, updated, err := files.Stat(t.Context(), "key")
	if err != nil {
		t.Fatal(err)
	}
	if !updated.After(modified) {
		t.Fatalf("overwrite did not advance modified time: %s -> %s", modified, updated)
	}
}

func TestStatPage(t *testing.T) {
	files := storetest.Open(t).Files()
	for _, key := range []string{"cache/a", "cache/b", "cache/c"} {
		if err := files.Write(t.Context(), key, strings.NewReader(key), int64(len(key))); err != nil {
			t.Fatal(err)
		}
	}
	entries, next, err := files.StatPage(t.Context(), "cache", "", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Key != "cache/a" || entries[1].Key != "cache/b" || next != "cache/b" {
		t.Fatalf("first page = %+v, next %q", entries, next)
	}
	for _, entry := range entries {
		if entry.Size != int64(len(entry.Key)) {
			t.Fatalf("entry %+v has wrong size", entry)
		}
		if entry.Modified.IsZero() {
			t.Fatalf("entry %+v has zero modified time", entry)
		}
	}
	rest, next, err := files.StatPage(t.Context(), "cache", next, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(rest) != 1 || rest[0].Key != "cache/c" || next != "" {
		t.Fatalf("second page = %+v, next %q", rest, next)
	}
}
