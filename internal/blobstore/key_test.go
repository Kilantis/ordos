package blobstore_test

import (
	"fmt"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/blobstore"
)

// Validation must not normalize valid keys into different storage addresses.
func TestKey_PreservesValidKeys(t *testing.T) {
	for _, key := range []string{
		"element/tea/report",
		"run/kettle/output",
		"logs/338brovtjthg/at-0/steep/attempt-1",
		"element/tea-a3f2/build-cache",
		"tea",
		"0",
	} {
		t.Run(key, func(t *testing.T) {
			got, err := blobstore.Key(key)
			if err != nil {
				t.Fatalf("Key(%q): %v", key, err)
			}
			if got != key {
				t.Errorf("Key(%q) = %q, want unchanged key", key, got)
			}
		})
	}
}

// Invalid keys fail before reaching backend-dependent object-name rules.
func TestKey_RejectsInvalidKeys(t *testing.T) {
	for _, tc := range []struct{ name, key, message string }{
		{"empty", "", "key is empty"},
		{"parent traversal", "../../secrets", `invalid byte "."`},
		{"nested parent traversal", "element/../../secrets", `invalid byte "."`},
		{"parent directory", "..", `invalid byte "."`},
		{"current directory", ".", `invalid byte "."`},
		{"dot component", "element/./tea", `invalid byte "."`},
		{"filename extension", "run/kettle/output.log", `invalid byte "."`},
		{"empty component", "element//tea", "empty component"},
		{"leading slash", "/element/tea", "empty component"},
		{"trailing slash", "element/tea/", "empty component"},
		{"nul", "element/tea\x00/report", `invalid byte "\x00"`},
		{"space", "element/tea/one two", `invalid byte " "`},
		{"underscore", "element/tea_leaves/report", `invalid byte "_"`},
		{"non-ASCII", "element/thé/report", "invalid byte"},
		{"invalid UTF-8", "element/tea/\xff", "invalid byte"},
		{"newline", "element/tea/one\ntwo", "invalid byte"},
		{"uppercase", "element/Tea/report", `invalid byte "T"`},
		{"oversized key", strings.TrimSuffix(strings.Repeat("a"+strings.Repeat("b", 249)+"/", 5), "/"), "length 1254 exceeds 1024 bytes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := blobstore.Key(tc.key)
			if err == nil {
				t.Fatalf("Key(%q) = %q, want validation error", tc.key, got)
			}
			if !strings.Contains(err.Error(), "storage keys require") {
				t.Errorf("Key(%q): %v; missing key-format rule", tc.key, err)
			}
			// Identify the offending byte, component, or length as well as the rule.
			if !strings.Contains(err.Error(), tc.message) {
				t.Errorf("Key(%q): %v; want %q", tc.key, err, tc.message)
			}
		})
	}
}

// Check both ends and adjacent bytes of every allowed range. Slash, just below
// '0', is a separator and cannot reach component validation.
func TestKey_CharacterRangeBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, character string
		valid           bool
	}{
		{"first lowercase", "a", true},
		{"last lowercase", "z", true},
		{"below lowercase", "`", false},
		{"above lowercase", "{", false},
		{"first digit", "0", true},
		{"last digit", "9", true},
		{"above digits", ":", false},
		{"hyphen", "-", true},
		{"below hyphen", ",", false},
		{"above hyphen", ".", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := "element/tea" + tc.character + "leaves"
			got, err := blobstore.Key(key)
			if tc.valid {
				if err != nil {
					t.Fatalf("Key(%q): %v", key, err)
				}
				if got != key {
					t.Errorf("Key(%q) = %q, want unchanged key", key, got)
				}
				return
			}
			if err == nil {
				t.Fatalf("Key(%q) = %q, want validation error", key, got)
			}
			if message := fmt.Sprintf("invalid byte %q", tc.character); !strings.Contains(err.Error(), message) {
				t.Errorf("error = %q, want %q", err, message)
			}
		})
	}
}

// The byte limit applies to the whole key, not individual components.
func TestKey_LengthBoundaries(t *testing.T) {
	if _, err := blobstore.Key(strings.Repeat("a", 1024)); err != nil {
		t.Errorf("1024-byte key: %v", err)
	}
	if got, err := blobstore.Key(strings.Repeat("a", 1025)); err == nil {
		t.Errorf("1025-byte key returned %d bytes, want validation error", len(got))
	}
	component := "element/" + strings.Repeat("a", 255)
	if _, err := blobstore.Key(component); err != nil {
		t.Errorf("255-byte component: %v", err)
	}
	if _, err := blobstore.Key(component + "a"); err != nil {
		t.Errorf("256-byte component: %v", err)
	}
}

// Oversized input must not produce equally large errors or log entries.
func TestKey_BoundsOversizedKeyError(t *testing.T) {
	key := strings.Repeat("a", 1<<20)
	_, err := blobstore.Key(key)
	if err == nil {
		t.Fatalf("%d-byte key accepted, want validation error", len(key))
	}
	if len(err.Error()) > 256 {
		t.Errorf("error length = %d for %d-byte key, want at most 256", len(err.Error()), len(key))
	}
	if !strings.Contains(err.Error(), "length 1048576") {
		t.Errorf("error = %q, want original key length", err)
	}
	// Keep enough of the prefix to identify which composed key failed.
	if !strings.Contains(err.Error(), strings.Repeat("a", 64)) {
		t.Errorf("error = %q, want 64-byte key prefix", err)
	}
}

// An ellipsis must indicate actual truncation, including at the exact limit.
func TestKey_MarksOnlyTruncatedPreviews(t *testing.T) {
	for _, tc := range []struct {
		name, key string
		truncated bool
	}{
		{"at preview limit", strings.Repeat("a", 63) + "_", false},
		{"above preview limit", strings.Repeat("a", 64) + "_", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := blobstore.Key(tc.key)
			if err == nil {
				t.Fatalf("Key(%q) = %q, want underscore rejected", tc.key, got)
			}
			if strings.Contains(err.Error(), "…") != tc.truncated {
				t.Errorf("error = %q, want ellipsis = %v", err, tc.truncated)
			}
			if strings.Contains(err.Error(), tc.key) != !tc.truncated {
				t.Errorf("error = %q, want complete key = %v", err, !tc.truncated)
			}
		})
	}
}

// Quoting invalid bytes expands their representation, even for short keys.
func TestKey_BoundsAllValidationErrors(t *testing.T) {
	for _, tc := range []struct{ name, key string }{
		{"nul key", strings.Repeat("\x00", 1024)},
		{"nul component", strings.Repeat("\x00", 255)},
		{"two nul components", strings.Repeat("\x00", 511) + "/" + strings.Repeat("\x00", 512)},
		{"oversized component", "element/" + strings.Repeat("a", 1024)},
		{"oversized key", strings.Repeat("a", 1<<20)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := blobstore.Key(tc.key)
			if err == nil {
				t.Fatal("invalid key accepted, want validation error")
			}
			// Allow quoting expansion and repeated previews, but bound output
			// independently of input length.
			if len(err.Error()) > 1024 {
				t.Errorf("error length = %d for %d-byte key, want at most 1024", len(err.Error()), len(tc.key))
			}
		})
	}
}

// Distinguish a missing key from an empty component inside a supplied key.
func TestKey_ReportsMissingKey(t *testing.T) {
	_, err := blobstore.Key("")
	if err == nil {
		t.Fatal("empty key accepted, want validation error")
	}
	const want = "storage keys require nonempty components of lowercase letters, digits and hyphens: key is empty"
	if err.Error() != want {
		t.Errorf("error = %q, want %q", err, want)
	}
}
