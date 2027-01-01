// Package entrykey defines the key syntax shared by access grants and corpus queries.
package entrykey

import "strings"

const (
	MaxBytes = 200
	// MaxPrefixes keeps a single query within SQLite's expression and argument limits.
	MaxPrefixes = 256
)

// Slug reports lowercase letters and digits with single hyphens between them.
func Slug(value string) bool {
	if value == "" || strings.HasPrefix(value, "-") || strings.HasSuffix(value, "-") || strings.Contains(value, "--") {
		return false
	}
	return !strings.ContainsFunc(value, func(c rune) bool {
		return !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-')
	})
}

// Valid reports whether key is a path of slugs.
func Valid(key string) bool {
	if len(key) > MaxBytes {
		return false
	}
	for part := range strings.SplitSeq(key, "/") {
		if !Slug(part) {
			return false
		}
	}
	return true
}

// Prefix accepts incomplete final segments if a valid key can still follow.
func Prefix(prefix string) bool {
	if prefix == "" || strings.HasSuffix(prefix, "/") || strings.HasSuffix(prefix, "-") {
		prefix += "a"
	}
	return Valid(prefix)
}
