package protocol

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// MaxKeyRunes allows a descriptive name plus a 64-character SHA-256 digest,
// while leaving room for storage prefixes within their 1024-byte key limit.
// Accepted keys are ASCII, so their rune and byte counts are equal. The exact
// 120-character threshold is an application naming policy.
const MaxKeyRunes = 120

// CheckKey validates resource name stems. Object keys use
// objects.Key instead and may contain slashes. Check length before errors
// that quote the name so diagnostics stay bounded.
func CheckKey(key string) error {
	characters := utf8.RuneCountInString(key)
	switch {
	case key == "":
		return fmt.Errorf("resource name must not be empty")
	case characters > MaxKeyRunes:
		return fmt.Errorf("resource name exceeds %d characters, got %d",
			MaxKeyRunes, characters)
	case key == "." || key == "..":
		return fmt.Errorf("resource name must not be a directory reference, got %q", key)
	case strings.ContainsAny(key, `/\`):
		return fmt.Errorf("resource name must be a single name without path separators, got %q", key)
	}
	for _, character := range key {
		if character < ' ' || character == 0x7f {
			return fmt.Errorf("resource name contains a control character: %q", key)
		}
		if (character >= 'a' && character <= 'z') || (character >= '0' && character <= '9') || character == '-' {
			continue
		}
		return fmt.Errorf("resource name must contain only lowercase letters, digits and hyphens, got %q", key)
	}
	if strings.HasPrefix(key, "-") || strings.HasSuffix(key, "-") || strings.Contains(key, "--") {
		return fmt.Errorf("resource name hyphens must separate letters or digits, got %q", key)
	}
	return nil
}
